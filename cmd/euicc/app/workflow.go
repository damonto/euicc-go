package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v2 "github.com/damonto/euicc-go/sgp22/v2"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

type Notification struct {
	Sequence  int64  `json:"sequence"`
	Operation string `json:"operation"`
	Address   string `json:"address"`
	ICCID     string `json:"iccid,omitempty"`
}

type InstallResult struct {
	RPM                 []lpa.RPMResult `json:"-"`
	Installed           bool            `json:"installed"`
	NotificationPending bool            `json:"notification_pending"`
	ISDPAID             string          `json:"isdp_aid,omitempty"`
}

// ProviderMessage formats provider-controlled text for display during consent.
func ProviderMessage(m *sgp22.LocalisedTextMessage) string {
	if m == nil {
		return ""
	}
	return fmt.Sprintf("Provider message (%q): %q", m.LanguageTag, m.Message)
}

// RPMCommandLabel describes the target profile and its policy for consent.
func RPMCommandLabel(cmd lpa.RPMCommand) string {
	label := cmd.Action
	if cmd.ICCID != "" {
		label += " " + cmd.ICCID
	}
	if cmd.ProfileOwnerOID != "" {
		label += " for profile owner " + cmd.ProfileOwnerOID
	}
	if cmd.Action == "list" {
		if cmd.RequestedTags == nil {
			label += " [default profile fields]"
		} else {
			label += " [requested: " + rpmFieldNames(cmd.RequestedTags) + "]"
		}
	}
	for _, change := range cmd.MetadataUpdates {
		name := rpmFieldName(change.Tag)
		switch string(change.Tag) {
		case "\x91", "\x92", "\x9b":
			label += fmt.Sprintf(" [set %s to %q]", name, change.Text)
		default:
			label += " [replace " + name + "]"
		}
	}
	if len(cmd.DeletedTags) > 0 {
		label += " [remove " + rpmFieldNames(cmd.DeletedTags) + "]"
	}
	if cmd.ContinueOnFailure {
		label += " [continue on failure]"
	}
	if cmd.ProfileName != "" {
		label += fmt.Sprintf(" (%q)", cmd.ProfileName)
	}
	if cmd.Policy.DisablingNotAllowed {
		label += " [disabling restricted]"
	}
	if cmd.Policy.DeletionNotAllowed {
		label += " [deletion restricted]"
	}
	if cmd.Policy.UpdateControl {
		label += " [policy updates restricted]"
	}
	return label
}

// RPMResultLines describes every result the card returned, including partial execution.
func RPMResultLines(results []lpa.RPMResult) []string {
	var lines []string
	for i, result := range results {
		lines = append(lines, fmt.Sprintf("RPM package %d: %d of %d command results", i+1, len(result.Outcomes), len(result.Commands)))
		for _, outcome := range result.Outcomes {
			target := outcome.Action
			if outcome.ICCID != "" {
				target += " " + outcome.ICCID
			}
			lines = append(lines, fmt.Sprintf("  %s: card result %d", target, outcome.Code))
			for _, profile := range outcome.Profiles {
				lines = append(lines, "    Profile "+profile.ICCID.String())
			}
		}
	}
	return lines
}

func ParseDeviceInfo(identifier string, version lpa.Version) (lpa.DeviceInfo, error) {
	if len(identifier) == 8 {
		if _, err := sgp22.NewTAC(identifier); err != nil {
			return lpa.DeviceInfo{}, err
		}
		return lpa.DeviceInfo{TAC: identifier}, nil
	}
	var err error
	if version == lpa.V2 {
		_, err = sgp22v2.NewIMEI(identifier)
	} else {
		_, err = sgp22v3.NewIMEI(identifier)
	}
	if err != nil {
		return lpa.DeviceInfo{}, errors.New("enter an 8-digit TAC or 15-digit IMEI")
	}
	return lpa.DeviceInfo{IMEI: identifier}, nil
}

func (s *cardSession) Delete(iccid string) error {
	id, err := sgp22.NewICCID(iccid)
	if err != nil {
		return err
	}
	p, err := s.client.ProfileDetails(id)
	if err != nil {
		return err
	}
	if !p.HasField(sgp22.TagProfileState) || p.ProfileState != sgp22.ProfileDisabled {
		return errors.New("only a disabled profile can be deleted")
	}
	return s.client.DeleteProfile(id)
}

var notificationOperations = [...]string{"install", "enable", "disable", "delete", "rpm-enable", "rpm-disable", "rpm-delete", "rpm-result"}

func (s *cardSession) Notifications() ([]Notification, error) {
	entries, err := s.client.ListNotification()
	if err != nil {
		return nil, err
	}
	out := make([]Notification, 0, len(entries))
	for _, n := range entries {
		if int(n.ProfileManagementOperation) >= len(notificationOperations) {
			return nil, fmt.Errorf("unknown notification operation %d", n.ProfileManagementOperation)
		}
		out = append(out, Notification{Sequence: int64(n.SequenceNumber), Operation: notificationOperations[n.ProfileManagementOperation], Address: n.Address, ICCID: n.ICCID.String()})
	}
	return out, nil
}

func (s *cardSession) SendNotifications(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	client := *s.client
	client.HTTP = client.HTTP.WithContext(ctx)
	return client.SendNotifications()
}

func (s *cardSession) deviceInfo(device lpa.DeviceInfo) lpa.DeviceInfo {
	if s.target.MEP != iso7816.SEP {
		device.Capabilities.V3.FormFactor = 1 // SGP.22 §2.12 restricts MEP to non-removable eUICCs.
	}
	return device
}

func (s *cardSession) terminalOptions(opts *lpa.DownloadOptions) (*lpa.DownloadOptions, error) {
	if opts == nil || opts.Confirm == nil {
		return nil, errors.New("installation requires a consent callback")
	}
	options := *opts
	options.Device = s.deviceInfo(opts.Device)
	return &options, nil
}

func installOutcome(receipt *sgp22.LoadBoundProfilePackageResponse, err error) InstallResult {
	out := InstallResult{NotificationPending: errors.Is(err, lpa.ErrNotificationPending)}
	// The LPA can also return a receipt for a mismatched transaction. Only
	// trust a successful card decision after the transaction checks passed.
	if receipt != nil && (err == nil || out.NotificationPending || errors.Is(err, lpa.ErrRecoveryCleanup) || errors.Is(err, lpa.ErrFollowupRPM)) && receipt.Valid() == nil {
		out.Installed = true
		out.ISDPAID = receipt.ISDPAID().String()
	}
	return out
}

func managementOutcome(result *lpa.ManagementEventResult, err error) InstallResult {
	if result == nil {
		return InstallResult{}
	}
	outcome := installOutcome(result.Installation, err)
	outcome.RPM = result.RPM
	return outcome
}

func (s *cardSession) Download(ctx context.Context, code string, opts *lpa.DownloadOptions, rpm lpa.RPMOptions) (InstallResult, error) {
	var ac *lpa.ActivationCode
	if code != "" {
		ac = new(lpa.ActivationCode)
		if err := ac.UnmarshalText([]byte(code)); err != nil {
			return InstallResult{}, errors.New("invalid activation code")
		}
	}
	options, err := s.terminalOptions(opts)
	if err != nil {
		return InstallResult{}, err
	}
	rpm.TargetPort = s.target.Port
	result, err := s.client.DownloadProfileWithRPM(ctx, ac, options, rpm)
	return managementOutcome(result, err), err
}

func (s *cardSession) PollProfile(ctx context.Context, iccid string, opts lpa.RPMOptions) ([]lpa.RPMResult, error) {
	id, err := sgp22.NewICCID(iccid)
	if err != nil {
		return nil, err
	}
	opts.Device = s.deviceInfo(opts.Device)
	opts.TargetPort = s.target.Port
	return s.client.PollProfile(ctx, id, opts)
}

func (s *cardSession) RunRPM(ctx context.Context, code string, opts lpa.RPMOptions) ([]lpa.RPMResult, error) {
	var ac *lpa.ActivationCode
	if code != "" {
		ac = new(lpa.ActivationCode)
		if err := ac.UnmarshalText([]byte(code)); err != nil {
			return nil, err
		}
	}
	opts.Device = s.deviceInfo(opts.Device)
	opts.TargetPort = s.target.Port
	return s.client.RunRPM(ctx, ac, opts)
}

func (s *cardSession) Transfer(ctx context.Context, id string, opts lpa.TransferOptions) (string, error) {
	store, err := OpenRecoveryFiles()
	if err != nil {
		return "", err
	}
	opts.Device = s.deviceInfo(opts.Device)
	opts.Store = store
	opts.Handoff = store
	iccid, err := sgp22.NewICCID(id)
	if err != nil {
		return "", err
	}
	code, err := s.client.TransferProfile(ctx, iccid, opts)
	if err != nil {
		return "", err
	}
	text, err := code.MarshalText()
	return string(text), err
}

func eventList(raw []*sgp22.EventEntry) []sgp22.EventEntry {
	if raw == nil {
		return nil
	}
	entries := make([]sgp22.EventEntry, 0, len(raw))
	for _, entry := range raw {
		if entry != nil {
			entries = append(entries, *entry)
		}
	}
	return entries
}

func (s *cardSession) DiscoverEvents(ctx context.Context, host string, device lpa.DeviceInfo) ([]sgp22.EventEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if host == "" {
		addresses, err := s.client.EUICCConfiguredAddresses()
		if err != nil {
			return nil, err
		}
		host = addresses.RootSMDSAddress
		if host == "" {
			return nil, errors.New("no root SM-DS configured on the card; specify a discovery hostname")
		}
	}
	entries, err := s.client.Discovery(ctx, &url.URL{Scheme: "https", Host: host}, s.deviceInfo(device), "")
	return eventList(entries), err
}

func (s *cardSession) ProcessEvent(ctx context.Context, event sgp22.EventEntry, opts *lpa.DownloadOptions, rpm lpa.RPMOptions) ([]sgp22.EventEntry, InstallResult, error) {
	options, err := s.terminalOptions(opts)
	if err != nil {
		return nil, InstallResult{}, err
	}
	if s.target.Version == lpa.V2 {
		entries, receipt, err := s.client.ProcessEvent(ctx, event, options)
		return eventList(entries), installOutcome(receipt, err), err
	}
	rpm.TargetPort = s.target.Port
	result, err := s.client.ProcessManagementEvent(ctx, event, options, rpm)
	if result == nil {
		return nil, InstallResult{}, err
	}
	return eventList(result.Events), managementOutcome(result, err), err
}
