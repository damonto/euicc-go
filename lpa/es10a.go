package lpa

import (
	"errors"

	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// EUICCConfiguredAddresses reads the card's configured addresses and CI restrictions.
func (c *Client) EUICCConfiguredAddresses() (*sgp22.ConfiguredAddresses, error) {
	response, err := sgp22.InvokeAPDU(c.APDU, new(sgp22v3.EuiccConfiguredAddressesRequest))
	if err != nil {
		return nil, err
	}
	return &response.ConfiguredAddresses, nil
}

// SetDefaultDPAddress sets or clears the default SM-DP+ and its allowed CI.
func (c *Client) SetDefaultDPAddress(address string, allowedCI []byte) error {
	if address != "" && !validFQDN(address) {
		return errors.New("invalid default SM-DP+ address")
	}
	_, err := sgp22.InvokeAPDU(c.APDU, &sgp22v3.SetDefaultDPAddressRequest{
		DefaultDPAddress: address,
		AllowedCIPKID:    allowedCI,
	})
	return err
}
