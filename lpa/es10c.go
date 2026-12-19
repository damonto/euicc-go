package lpa

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"github.com/damonto/euicc-go/bertlv"
	sgp22 "github.com/damonto/euicc-go/v2"
)

// ListProfile returns a list of profiles that match the search criteria.
// If the search criteria is empty, all profiles are returned.
// The tags specify which additional data objects should be returned for each profile.
//
// Search Criteria:
// - [sgp22.ICCID]: The ICCID of the profile.
// - [sgp22.ISDPAID]: The ISD-P AID of the profile.
// - [sgp22.ProfileClass]: The profile class of the profile.
//
// See https://aka.pw/sgp22/v2.5#page=199 (Section 5.7.15, ES10c.GetProfilesInfo)
func (c *Client) ListProfile(searchCriteria any, tags []bertlv.Tag) ([]*sgp22.ProfileInfo, error) {
	var criterion *bertlv.TLV
	var err error
	switch v := searchCriteria.(type) {
	case nil:
	case sgp22.ProfileClass:
		criterion, err = bertlv.MarshalValue(sgp22.TagProfileClass, v)
	default:
		criterion, err = profileIdentifierTLV(v)
	}
	if err != nil {
		return nil, fmt.Errorf("marshal profile search criterion: %w", err)
	}
	return c.listProfiles(criterion, tags)
}

func (c *Client) listProfiles(criterion *bertlv.TLV, tags []bertlv.Tag) ([]*sgp22.ProfileInfo, error) {
	request := sgp22.ProfileInfoListRequest{SearchCriteria: criterion}
	request.Tags = slices.Concat([]bertlv.Tag{
		sgp22.TagICCID,
		sgp22.TagISDPAID,
		sgp22.TagProfileState,
		sgp22.TagNickname,
		sgp22.TagServiceProviderName,
		sgp22.TagProfileName,
		sgp22.TagProfileIconType,
		sgp22.TagProfileIcon,
		sgp22.TagProfileClass,
		sgp22.TagProfileOwner,
	}, tags)
	response, err := sgp22.InvokeAPDU(c.APDU, &request)
	if err != nil {
		return nil, err
	}
	return response.ProfileList, nil
}

// EnableProfile enables a profile.
// The profile is identified by the ICCID or ISD-P AID.
//
// ProfileInfo Identifier:
// - [sgp22.ICCID]: The ICCID of the profile.
// - [sgp22.ISDPAID]: The ISD-P AID of the profile.
//
// See https://aka.pw/sgp22/v2.5#page=201 (Section 5.7.16, ES10c.EnableProfile)
func (c *Client) EnableProfile(identifier any, refresh bool) error {
	return c.setProfile(sgp22.EnableProfile, identifier, refresh)
}

// DisableProfile disables a profile.
// The profile is identified by the ICCID or ISD-P AID.
//
// ProfileInfo Identifier:
// - [sgp22.ICCID]: The ICCID of the profile.
// - [sgp22.ISDPAID]: The ISD-P AID of the profile.
//
// See https://aka.pw/sgp22/v2.5#page=204 (Section 5.7.17, ES10c.DisableProfile)
func (c *Client) DisableProfile(identifier any, refresh bool) error {
	return c.setProfile(sgp22.DisableProfile, identifier, refresh)
}

// DeleteProfile sends ES10c.DeleteProfile for the specified ICCID or ISD-P AID.
func (c *Client) DeleteProfile(identifier any) error {
	return c.setProfile(sgp22.DeleteProfile, identifier, false)
}

// ProfileDetails requests all SGP.22 v2.5 profile-list fields for one ICCID.
func (c *Client) ProfileDetails(iccid sgp22.ICCID) (*sgp22.ProfileInfo, error) {
	return c.selectedProfile(iccid, sgp22.TagNotificationConfigurationInfo, sgp22.TagProfilePolicyRules, sgp22.TagSMDPProprietaryData, sgp22.TagServiceSpecificData)
}

func (c *Client) selectedProfile(identifier any, tags ...bertlv.Tag) (*sgp22.ProfileInfo, error) {
	criterion, err := profileIdentifierTLV(identifier)
	if err != nil {
		return nil, err
	}
	profiles, err := c.listProfiles(criterion, tags)
	if err != nil {
		return nil, err
	}
	if len(profiles) == 0 {
		return nil, sgp22.ErrICCIDNotFound
	}
	if len(profiles) != 1 || len(profiles[0].ICCID) != 10 {
		return nil, errors.New("expected one identifiable profile")
	}
	p := profiles[0]
	var actual []byte = p.ICCID
	if criterion.Tag.Equal(sgp22.TagISDPAID) {
		actual = p.ISDPAID
	}
	if len(actual) == 0 || !bytes.Equal(actual, criterion.Value) {
		return nil, errors.New("profile identifier mismatch")
	}
	return p, nil
}

func profileIdentifierTLV(identifier any) (*bertlv.TLV, error) {
	switch id := identifier.(type) {
	case sgp22.ICCID:
		if len(id) != 10 {
			return nil, errors.New("expected a ten-byte ICCID")
		}
		return bertlv.NewValue(sgp22.TagICCID, id), nil
	case sgp22.ISDPAID:
		if len(id) == 0 || len(id) > 16 {
			return nil, errors.New("ISD-P AID must contain 1 to 16 bytes")
		}
		return bertlv.NewValue(sgp22.TagISDPAID, id), nil
	default:
		return nil, errors.New("expected an ICCID or ISD-P AID")
	}
}

func (c *Client) setProfile(operation sgp22.ProfileOperation, identifier any, refresh bool) error {
	id, err := profileIdentifierTLV(identifier)
	if err != nil {
		return err
	}
	_, err = sgp22.InvokeAPDU(c.APDU, &sgp22.ProfileOperationRequest{
		Operation:  operation,
		Identifier: id,
		Refresh:    refresh,
	})
	return err
}

// MemoryReset applies only the selected reset operations. The UI obtains consent
// and enforces device test mode before requesting deletion of test profiles.
func (c *Client) MemoryReset(options sgp22.EuiccMemoryResetRequest) error {
	if !options.DeleteOperationalProfiles && !options.DeleteFieldLoadedTestProfiles && !options.ResetDefaultSMDPAddress {
		return errors.New("select at least one reset operation")
	}
	_, err := sgp22.InvokeAPDU(c.APDU, &options)
	return err
}

// EID returns the EID of the eUICC.
// The EID is a unique identifier of the eUICC.
//
// See https://aka.pw/sgp22/v2.5#page=209 (Section 5.7.20, ES10c.GetEID)
func (c *Client) EID() ([]byte, error) {
	response, err := sgp22.InvokeAPDU(c.APDU, new(sgp22.GetEuiccDataRequest))
	if err != nil {
		return nil, err
	}
	return response.EID, nil
}

// SetNickname sets the nickname of the profile.
//
// See https://aka.pw/sgp22/v2.5#page=209 (Section 5.7.21, ES10c.SetNickname)
func (c *Client) SetNickname(iccid sgp22.ICCID, nickname string) error {
	_, err := sgp22.InvokeAPDU(c.APDU, &sgp22.SetNicknameRequest{
		ICCID:    iccid,
		Nickname: []byte(nickname),
	})
	return err
}
