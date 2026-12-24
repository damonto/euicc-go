package sgp22

import (
	"bytes"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
)

func TestConfiguredDataV3(t *testing.T) {
	key := bytes.Repeat([]byte{0xab}, 20)
	c := bertlv.ContextSpecific
	u := bertlv.Universal
	response := bertlv.NewChildren(c.Constructed(60),
		bertlv.NewValue(c.Primitive(0), []byte("dp.example")),
		bertlv.NewValue(c.Primitive(1), []byte("root.example")),
		bertlv.NewChildren(c.Constructed(2), bertlv.NewValue(u.Primitive(12), []byte("root2.example"))),
		bertlv.NewValue(c.Primitive(3), key),
		bertlv.NewChildren(c.Constructed(4), bertlv.NewChildren(u.Constructed(16), bertlv.NewValue(c.Primitive(0), key), bertlv.NewValue(c.Primitive(1), []byte("CI")))))
	var v EuiccConfiguredAddressesResponse
	if err := v.UnmarshalBERTLV(response); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(v.AllowedCIPKID, key) || len(v.AdditionalRootSMDSAddresses) != 1 || v.AdditionalRootSMDSAddresses[0] != "root2.example" || len(v.CIList) != 1 || v.CIList[0].Name != "CI" || !bytes.Equal(v.CIList[0].KeyID, key) {
		t.Fatalf("configured data: %+v", v)
	}
	command, err := (&SetDefaultDPAddressRequest{DefaultDPAddress: v.DefaultSMDPAddress, AllowedCIPKID: key}).MarshalBERTLV()
	if err != nil || !bytes.Equal(command.First(c.Primitive(1)).Value, key) {
		t.Fatalf("command %+v error %v", command, err)
	}
	response.Children = append(response.Children, bertlv.NewValue(c.Primitive(3), key))
	if err := v.UnmarshalBERTLV(response); err == nil {
		t.Fatal("accepted duplicate allowed CI")
	}
}
