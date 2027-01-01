package sgp22

import (
	"fmt"

	"github.com/damonto/euicc-go/bertlv"
)

// Capability identifies a supported DeviceCapabilities release field (§4.2).
type Capability uint8

const (
	GSM Capability = iota
	UTRAN
	CDMA1X
	HRPD
	EHRPD
	LTE
	Contactless
	CRL
	NREPC
	NR5GC
	LTE5GC
)

// DeviceCapabilities maps supported features to their highest supported version.
type DeviceCapabilities struct {
	Releases map[Capability][3]byte
	NAI      *[3]byte
	V3       TerminalCapabilities
}

type FormFactor byte

const (
	FormFactorRemovable FormFactor = iota
	FormFactorFixed
)

// TerminalCapabilities contains the terminal fields of v3 DeviceCapabilities.
type TerminalCapabilities struct {
	FormFactor FormFactor
	CATClasses []bool
}

func (caps DeviceCapabilities) MarshalBERTLV() (*bertlv.TLV, error) {
	t := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(1))
	for k := range caps.Releases {
		if k > LTE5GC {
			return nil, fmt.Errorf("unknown device capability %d", k)
		}
	}
	for k := GSM; k <= LTE5GC; k++ {
		if v, ok := caps.Releases[k]; ok {
			t.Children = append(t.Children, bertlv.NewValue(bertlv.ContextSpecific.Primitive(uint64(k)), v[:]))
		}
	}
	if caps.NAI != nil {
		t.Children = append(t.Children, bertlv.NewChildren(bertlv.ContextSpecific.Constructed(14), bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), caps.NAI[:])))
	}
	return t, nil
}
