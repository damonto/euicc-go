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

// ProviderMessage formats provider-controlled text for display during consent.
func ProviderMessage(m *sgp22.LocalisedTextMessage) string {
	if m == nil {
		return ""
	}
	return fmt.Sprintf("Provider message (%q): %q", m.LanguageTag, m.Message)
}

// RPMCommandLabel describes the target profile and its policy for consent.
func RPMCommandLabel(cmd lpa.RPMCommand) string {
	label := string(cmd.Action)
	if cmd.ICCID != "" {
		label += " " + cmd.ICCID
	}
	if cmd.ProfileOwnerOID != "" {
		label += " for profile owner " + cmd.ProfileOwnerOID
	}
	if cmd.Action == lpa.RPMList {
		if cmd.RequestedTags == nil {
			label += " [default profile fields]"
		} else {
			label += " [requested: " + rpmFieldNames(cmd.RequestedTags) + "]"
		}
	}
	for _, change := range cmd.MetadataUpdates {
		name := rpmFieldName(change.Tag)
		if change.Text != nil {
			label += fmt.Sprintf(" [set %s to %q]", name, *change.Text)
		} else {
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
			target := string(outcome.Action)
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

func (s *cardSession) Delete(ctx context.Context, iccid string) error {
	id, err := sgp22.NewICCID(iccid)
	if err != nil {
		return err
	}
	p, err := s.client.ProfileDetails(ctx, id)
	if err != nil {
		return err
	}
	if !p.HasField(sgp22.TagProfileState) || p.ProfileState != sgp22.ProfileDisabled {
		return errors.New("only a disabled profile can be deleted")
	}
	return s.client.DeleteProfile(ctx, id)
}

var notificationOperations = [...]string{"install", "enable", "disable", "delete", "rpm-enable", "rpm-disable", "rpm-delete", "rpm-result"}

func (s *cardSession) Notifications(ctx context.Context) ([]Notification, error) {
	entries, err := s.client.ListNotification(ctx)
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
	return s.client.SendNotifications(ctx)
}

func (s *cardSession) deviceInfo(device lpa.DeviceInfo) lpa.DeviceInfo {
	if s.target.MEP != iso7816.SEP {
		device.Capabilities.V3.FormFactor = sgp22.FormFactorFixed // SGP.22 §2.12 restricts MEP to non-removable eUICCs.
	}
	return device
}

func (s *cardSession) terminalOptions(opts *lpa.DownloadOptions) (*lpa.DownloadOptions, error) {
	if opts == nil || opts.Confirm == nil {
		return nil, errors.New("installation requires a consent callback")
	}
	options := *opts
	options.Device = s.deviceInfo(opts.Device)
	if opts.RPM != nil {
		rpm := *opts.RPM
		rpm.TargetPort = s.target.Port
		options.RPM = &rpm
	}
	return &options, nil
}

func (s *cardSession) Download(ctx context.Context, code *lpa.ActivationCode, opts *lpa.DownloadOptions) (*lpa.ProfileResult, error) {
	options, err := s.terminalOptions(opts)
	if err != nil {
		return nil, err
	}
	return s.client.DownloadProfile(ctx, code, options)
}

func (s *cardSession) PollProfile(ctx context.Context, iccid string, device lpa.DeviceInfo, opts lpa.RPMOptions) ([]lpa.RPMResult, error) {
	id, err := sgp22.NewICCID(iccid)
	if err != nil {
		return nil, err
	}
	opts.TargetPort = s.target.Port
	return s.client.PollProfile(ctx, id, s.deviceInfo(device), opts)
}

func (s *cardSession) RunRPM(ctx context.Context, code *lpa.ActivationCode, device lpa.DeviceInfo, opts lpa.RPMOptions) ([]lpa.RPMResult, error) {
	opts.TargetPort = s.target.Port
	return s.client.RunRPM(ctx, code, s.deviceInfo(device), opts)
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

func (s *cardSession) DiscoverEvents(ctx context.Context, host string, device lpa.DeviceInfo) ([]sgp22.EventEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if host == "" {
		addresses, err := s.client.EUICCConfiguredAddresses(ctx)
		if err != nil {
			return nil, err
		}
		host = addresses.RootSMDSAddress
		if host == "" {
			return nil, errors.New("no root SM-DS configured on the card; specify a discovery hostname")
		}
	}
	return s.client.Discovery(ctx, &url.URL{Scheme: "https", Host: host}, s.deviceInfo(device), "")
}

func (s *cardSession) ProcessEvent(ctx context.Context, event sgp22.EventEntry, opts *lpa.DownloadOptions) (*lpa.ProfileResult, error) {
	options, err := s.terminalOptions(opts)
	if err != nil {
		return nil, err
	}
	return s.client.ProcessEvent(ctx, event, options)
}
