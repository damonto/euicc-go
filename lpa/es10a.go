package lpa

import (
	"errors"

	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// EUICCConfiguredAddresses contains the configuration returned by ES10a.GetEuiccConfiguredData.
type EUICCConfiguredAddresses = sgp22v3.EuiccConfiguredAddressesResponse

func (c *Client) EUICCConfiguredAddresses() (*EUICCConfiguredAddresses, error) {
	return sgp22.InvokeAPDU(c.APDU, new(sgp22v3.EuiccConfiguredAddressesRequest))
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
