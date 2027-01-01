package sgp22

import (
	"fmt"
	"slices"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/bertlv/primitive"
	"github.com/damonto/euicc-go/sgp22"
)

// DeviceCapabilities maps supported features to their highest supported version.
type DeviceCapabilities struct {
	FormFactor sgp22.FormFactor
	CATClasses []bool
	Releases   map[sgp22.Capability][3]byte
	NAI        *[3]byte
}

func (caps DeviceCapabilities) MarshalBERTLV() (*bertlv.TLV, error) {
	if _, ok := caps.Releases[sgp22.CRL]; ok {
		return nil, fmt.Errorf("unknown device capability %d", sgp22.CRL)
	}
	if caps.FormFactor > sgp22.FormFactorFixed || len(caps.CATClasses) > 39 {
		return nil, fmt.Errorf("invalid terminal capabilities")
	}
	classes, err := bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(12), primitive.MarshalNamedBits(caps.CATClasses))
	if err != nil {
		return nil, err
	}
	base := sgp22.DeviceCapabilities{Releases: caps.Releases, NAI: caps.NAI}
	encoded, err := base.MarshalBERTLV()
	if err != nil {
		return nil, err
	}
	// Terminal fields follow the release fields and precede the optional NAI.
	encoded.Children = slices.Insert(encoded.Children, len(caps.Releases),
		bertlv.NewValue(bertlv.ContextSpecific.Primitive(11), []byte{3, 1, 0}),
		classes,
		bertlv.NewValue(bertlv.ContextSpecific.Primitive(13), []byte{byte(caps.FormFactor)}),
	)
	return encoded, nil
}
