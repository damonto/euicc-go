package sgp22

import (
	"crypto/x509"
	"errors"
	"fmt"

	"github.com/damonto/euicc-go/bertlv"
)

type DPProprietaryData struct {
	OID string
	// Additional fields in wire order, each including its tag and length.
	AdditionalFields [][]byte
}

type VendorExtension struct {
	OID string
	// Data is the encoded ASN.1 value selected by OID, including its tag and length.
	Data []byte
}

func unmarshalOID(field *bertlv.TLV) (string, error) {
	var oid x509.OID
	if err := field.UnmarshalValue(&oid); err != nil {
		return "", err
	}
	return oid.String(), nil
}

func (d *DPProprietaryData) UnmarshalBERTLV(field *bertlv.TLV) error {
	if field == nil || !field.Tag.Equal(TagSMDPProprietaryData) {
		return ErrUnexpectedTag
	}
	if len(field.Children) == 0 || field.Children[0] == nil || !field.Children[0].Tag.Equal(bertlv.ContextSpecific.Primitive(0)) {
		return errors.New("missing dpOid")
	}
	oid, err := unmarshalOID(field.Children[0])
	if err != nil {
		return err
	}
	data := DPProprietaryData{OID: oid}
	for _, child := range field.Children[1:] {
		raw, err := child.Bytes()
		if err != nil {
			return err
		}
		data.AdditionalFields = append(data.AdditionalFields, raw)
	}
	*d = data
	return nil
}

func (v *VendorExtension) UnmarshalBERTLV(entry *bertlv.TLV) error {
	if entry == nil || !entry.Tag.Equal(bertlv.Universal.Constructed(16)) {
		return ErrUnexpectedTag
	}
	oid, err := unmarshalOID(entry.First(bertlv.ContextSpecific.Primitive(0)))
	if err != nil {
		return err
	}
	payload := entry.First(bertlv.ContextSpecific.Constructed(1))
	if payload == nil || len(payload.Children) != 1 || payload.Children[0] == nil {
		return fmt.Errorf("missing vendor data for %s", oid)
	}
	raw, err := payload.Children[0].Bytes()
	if err != nil {
		return err
	}
	*v = VendorExtension{OID: oid, Data: raw}
	return nil
}

func unmarshalVendorExtensions(field *bertlv.TLV) ([]VendorExtension, error) {
	if field == nil {
		return nil, nil
	}
	entries := make([]VendorExtension, len(field.Children))
	for i, entry := range field.Children {
		if err := entries[i].UnmarshalBERTLV(entry); err != nil {
			return nil, err
		}
	}
	return entries, nil
}
