package app

import (
	"context"
	"fmt"

	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

// Session owns a single logical channel. Its caller serializes all methods,
// including Close, so a state change cannot interleave with a refresh.
type Session interface {
	EID(context.Context) (string, error)
	FreeStorageBytes(context.Context) (uint64, error)
	CardInfo(context.Context) (CardInfo, error)
	SetDefaultDPAddress(context.Context, string, []byte) error
	MemoryReset(context.Context, sgp22.EuiccMemoryResetRequest) error
	Profiles(context.Context) ([]Profile, error)
	Profile(ctx context.Context, iccid string) (Profile, error)
	Switch(ctx context.Context, iccid string, enable bool) (*byte, error)
	Rename(ctx context.Context, iccid, nickname string) error
	Delete(ctx context.Context, iccid string) error
	Notifications(context.Context) ([]Notification, error)
	Transfer(context.Context, string, lpa.TransferOptions) (string, error)
	PollProfile(context.Context, string, lpa.DeviceInfo, lpa.RPMOptions) ([]lpa.RPMResult, error)
	RunRPM(context.Context, *lpa.ActivationCode, lpa.DeviceInfo, lpa.RPMOptions) ([]lpa.RPMResult, error)
	Recover(context.Context, string, *lpa.DownloadOptions) (*lpa.ProfileResult, error)
	SendNotifications(context.Context) error
	Download(context.Context, *lpa.ActivationCode, *lpa.DownloadOptions) (*lpa.ProfileResult, error)
	DiscoverEvents(context.Context, string, lpa.DeviceInfo) ([]sgp22.EventEntry, error)
	ProcessEvent(context.Context, sgp22.EventEntry, *lpa.DownloadOptions) (*lpa.ProfileResult, error)
	Close() error
}

type Profile struct {
	Port              *byte              `json:"esim_port,omitempty"`
	RPMPollingAddress string             `json:"rpm_polling_address,omitempty"`
	TransferSupported bool               `json:"transfer_supported,omitempty"`
	ICCID             string             `json:"iccid"`
	Name              string             `json:"name"`
	Nickname          string             `json:"nickname"`
	Provider          string             `json:"provider"`
	State             sgp22.ProfileState `json:"state"`
	Class             string             `json:"class"`
	ISDPAID           string             `json:"isdp_aid"`
	Metadata          *ProfileMetadata   `json:"metadata,omitempty"`
}

type cardSession struct {
	client *lpa.Client
	target Target
}

func (s *cardSession) Close() error { return s.client.Close() }

func (s *cardSession) SetDefaultDPAddress(ctx context.Context, host string, ci []byte) error {
	return s.client.SetDefaultDPAddress(ctx, host, ci)
}

func (s *cardSession) MemoryReset(ctx context.Context, opts sgp22.EuiccMemoryResetRequest) error {
	return s.client.MemoryReset(ctx, opts)
}

func (s *cardSession) EID(ctx context.Context) (string, error) {
	eid, err := s.client.EID(ctx)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%X", eid), nil
}

func profileInfo(p *sgp22.ProfileInfo) Profile {
	return Profile{
		ICCID:             p.ICCID.String(),
		Name:              p.ProfileName,
		Nickname:          p.ProfileNickname,
		Provider:          p.ServiceProviderName,
		State:             p.ProfileState,
		Class:             p.ProfileClass.String(),
		ISDPAID:           p.ISDPAID.String(),
		Port:              p.V3.EnabledOnESIMPort,
		TransferSupported: p.V3.DeviceChangeConfiguration != nil,
	}
}

func (s *cardSession) Profiles(ctx context.Context) ([]Profile, error) {
	result, err := s.client.ListProfile(ctx, nil, nil)
	if err != nil {
		return nil, err
	}
	profiles := make([]Profile, 0, len(result))
	for _, p := range result {
		profiles = append(profiles, profileInfo(p))
	}
	return profiles, nil
}

func (s *cardSession) Profile(ctx context.Context, iccid string) (Profile, error) {
	id, err := sgp22.NewICCID(iccid)
	if err != nil {
		return Profile{}, err
	}
	p, err := s.client.ProfileDetails(ctx, id)
	if err != nil {
		return Profile{}, err
	}
	detail := profileInfo(p)
	if p.V3.RPMConfiguration != nil {
		detail.RPMPollingAddress = p.V3.RPMConfiguration.PollingAddress
	}
	detail.Metadata = profileMetadata(p)
	return detail, nil
}

func (s *cardSession) Switch(ctx context.Context, iccid string, enable bool) (*byte, error) {
	id, err := sgp22.NewICCID(iccid)
	if err != nil {
		return nil, err
	}
	opts := lpa.SwitchOptions{Mode: s.target.MEP, TargetPort: s.target.Port, Refresh: s.target.MEP != iso7816.MEPA2}
	if opts.Mode == iso7816.MEPB && opts.TargetPort != nil {
		opts.CommandPort = *opts.TargetPort
	}
	return s.client.SwitchProfile(ctx, enable, id, opts)
}

func (s *cardSession) Rename(ctx context.Context, iccid, nickname string) error {
	id, err := sgp22.NewICCID(iccid)
	if err != nil {
		return err
	}
	return s.client.SetNickname(ctx, id, nickname)
}

// FreeStorageBytes reads the nonvolatile memory available for stored profiles.
func (s *cardSession) FreeStorageBytes(ctx context.Context) (uint64, error) {
	info, err := s.client.EUICCInfo2(ctx)
	if err != nil {
		return 0, err
	}
	return info.Resources.FreeNonVolatileBytes, nil
}
