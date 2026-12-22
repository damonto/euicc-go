package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/damonto/euicc-go/lpa"
	sgp22 "github.com/damonto/euicc-go/v2"
)

const DefaultDiscoveryServer = "lpa.ds.gsma.com"

type Notification struct {
	Sequence  int64  `json:"sequence"`
	Operation string `json:"operation"`
	Address   string `json:"address"`
	ICCID     string `json:"iccid,omitempty"`
}

type InstallResult struct {
	Installed           bool   `json:"installed"`
	NotificationPending bool   `json:"notification_pending"`
	ISDPAID             string `json:"isdp_aid,omitempty"`
}

func ParseDeviceInfo(identifier string) (lpa.DeviceInfo, error) {
	if len(identifier) == 8 {
		if _, err := sgp22.NewTAC(identifier); err != nil {
			return lpa.DeviceInfo{}, err
		}
		return lpa.DeviceInfo{TAC: identifier}, nil
	}
	if _, err := sgp22.NewIMEI(identifier); err != nil {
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

var notificationOperations = [...]string{"install", "enable", "disable", "delete"}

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

// A standard terminal can collect ordinary installation consent. Postpone when
// the card requires a trusted device prompt.
func terminalOptions(opts *lpa.DownloadOptions) (*lpa.DownloadOptions, error) {
	if opts == nil || opts.Confirm == nil {
		return nil, errors.New("installation requires a consent callback")
	}
	copy := *opts
	copy.Confirm = func(ctx context.Context, p *sgp22.ProfileInfo, strong bool) error {
		if strong {
			return fmt.Errorf("this profile requires a trusted device prompt: %w", lpa.ErrPostponed)
		}
		return opts.Confirm(ctx, p, false)
	}
	return &copy, nil
}

func installOutcome(receipt *sgp22.LoadBoundProfilePackageResponse, err error) InstallResult {
	out := InstallResult{NotificationPending: errors.Is(err, lpa.ErrNotificationPending)}
	// The LPA can also return a receipt for a mismatched transaction. Only
	// trust a successful card decision after the transaction checks passed.
	if receipt != nil && (err == nil || out.NotificationPending) && receipt.Valid() == nil {
		out.Installed = true
		out.ISDPAID = receipt.ISDPAID().String()
	}
	return out
}

func (s *cardSession) Download(ctx context.Context, code string, opts *lpa.DownloadOptions) (InstallResult, error) {
	var ac lpa.ActivationCode
	if err := ac.UnmarshalText([]byte(code)); err != nil {
		return InstallResult{}, errors.New("invalid activation code")
	}
	options, err := terminalOptions(opts)
	if err != nil {
		return InstallResult{}, err
	}
	receipt, err := s.client.DownloadProfile(ctx, &ac, options)
	return installOutcome(receipt, err), err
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
	entries, err := s.client.Discovery(ctx, &url.URL{Scheme: "https", Host: host}, device, "")
	return eventList(entries), err
}

func (s *cardSession) ProcessEvent(ctx context.Context, event sgp22.EventEntry, opts *lpa.DownloadOptions) ([]sgp22.EventEntry, InstallResult, error) {
	options, err := terminalOptions(opts)
	if err != nil {
		return nil, InstallResult{}, err
	}
	entries, receipt, err := s.client.ProcessEvent(ctx, event, options)
	return eventList(entries), installOutcome(receipt, err), err
}
