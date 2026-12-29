package app

import (
	"context"
	"fmt"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// Session owns a single logical channel. Its caller serializes all methods,
// including Close, so a state change cannot interleave with a refresh.
type Session interface {
	EID() (string, error)
	FreeStorageBytes() (uint64, error)
	CardInfo() (CardInfo, error)
	SetDefaultDPAddress(string, []byte) error
	MemoryReset(sgp22.EuiccMemoryResetRequest) error
	Profiles() ([]Profile, error)
	Profile(iccid string) (Profile, error)
	Switch(ctx context.Context, iccid string, enable bool) (*byte, error)
	Rename(iccid, nickname string) error
	Delete(iccid string) error
	Notifications() ([]Notification, error)
	Transfer(context.Context, string, lpa.TransferOptions) (string, error)
	PollProfile(context.Context, string, lpa.RPMOptions) ([]lpa.RPMResult, error)
	RunRPM(context.Context, string, lpa.RPMOptions) ([]lpa.RPMResult, error)
	Recover(context.Context, string, *lpa.DownloadOptions, lpa.RPMOptions) (InstallResult, error)
	SendNotifications(context.Context) error
	Download(context.Context, string, *lpa.DownloadOptions, lpa.RPMOptions) (InstallResult, error)
	DiscoverEvents(context.Context, string, lpa.DeviceInfo) ([]sgp22.EventEntry, error)
	ProcessEvent(context.Context, sgp22.EventEntry, *lpa.DownloadOptions, lpa.RPMOptions) ([]sgp22.EventEntry, InstallResult, error)
	Close() error
}

type Profile struct {
	Port              *byte            `json:"esim_port,omitempty"`
	RPMPollingAddress string           `json:"rpm_polling_address,omitempty"`
	TransferSupported bool             `json:"transfer_supported,omitempty"`
	ICCID             string           `json:"iccid"`
	Name              string           `json:"name"`
	Nickname          string           `json:"nickname"`
	Provider          string           `json:"provider"`
	State             string           `json:"state"`
	Class             string           `json:"class"`
	ISDPAID           string           `json:"isdp_aid"`
	Metadata          *ProfileMetadata `json:"metadata,omitempty"`
}

type cardSession struct {
	client *lpa.Client
	target Target
}

func (s *cardSession) Close() error { return s.client.Close() }

func (s *cardSession) SetDefaultDPAddress(host string, ci []byte) error {
	return s.client.SetDefaultDPAddress(host, ci)
}

func (s *cardSession) MemoryReset(opts sgp22.EuiccMemoryResetRequest) error {
	return s.client.MemoryReset(opts)
}

func (s *cardSession) EID() (string, error) {
	eid, err := s.client.EID()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%X", eid), nil
}

func profileInfo(p *sgp22.ProfileInfo) Profile {
	return Profile{
		Port: p.V3.EnabledOnESIMPort, TransferSupported: p.V3.DeviceChangeConfiguration != nil, ICCID: p.ICCID.String(), Name: p.ProfileName, Nickname: p.ProfileNickname,
		Provider: p.ServiceProviderName, State: p.ProfileState.String(),
		Class: p.ProfileClass.String(), ISDPAID: p.ISDPAID.String(),
	}
}

func (s *cardSession) Profiles() ([]Profile, error) {
	// Reader previews also use this query. Leave icon bytes and extended metadata
	// on the card until the user asks for an individual profile.
	result, err := sgp22.InvokeAPDU(s.client.APDU, &sgp22v3.ProfileInfoListRequest{Tags: []bertlv.Tag{
		sgp22.TagICCID, sgp22.TagISDPAID, sgp22.TagProfileState, sgp22.TagNickname,
		sgp22.TagProfileName, sgp22.TagServiceProviderName, sgp22.TagProfileClass, sgp22v3.TagEnabledOnESIMPort,
	}})
	if err != nil {
		return nil, err
	}
	profiles := make([]Profile, 0, len(result.ProfileList))
	for _, p := range result.ProfileList {
		profiles = append(profiles, profileInfo(&p.ProfileInfo))
	}
	return profiles, nil
}

func (s *cardSession) Profile(iccid string) (Profile, error) {
	id, err := sgp22.NewICCID(iccid)
	if err != nil {
		return Profile{}, err
	}
	p, err := s.client.ProfileDetails(id)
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

func (s *cardSession) Rename(iccid, nickname string) error {
	id, err := sgp22.NewICCID(iccid)
	if err != nil {
		return err
	}
	return s.client.SetNickname(id, nickname)
}

// FreeStorageBytes reads the nonvolatile memory available for stored profiles.
func (s *cardSession) FreeStorageBytes() (uint64, error) {
	info, err := s.client.EUICCInfo2()
	if err != nil {
		return 0, err
	}
	return info.Resources.FreeNonVolatileBytes, nil
}
