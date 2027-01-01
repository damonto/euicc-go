package sgp22

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

func TestSignedEventVector(t *testing.T) {
	// SmdsSigned2(transaction 01, event type RPM, ID A, address esim.example).
	data, err := hex.DecodeString("301d800101a018a11630140c01410c0c6573696d2e6578616d706c65020102")
	if err != nil {
		t.Fatal(err)
	}
	var signed bertlv.TLV
	if err = signed.UnmarshalBinary(data); err != nil {
		t.Fatal(err)
	}
	events, err := DecodeEventList(&signed)
	if err != nil || len(events) != 1 || events[0].Address != "esim.example" || events[0].EventID != "A" || events[0].EventType != sgp22.EventRPM {
		t.Fatalf("events = %+v, err = %v", events, err)
	}
}

func TestSignedDERForwarding(t *testing.T) {
	// BER long-form length for a one-byte transaction ID cannot be forwarded
	// by a DER encoder without changing the signed bytes.
	data := []byte{0x30, 4, 0x80, 0x81, 1, 1}
	input, err := json.Marshal(map[string][]byte{"smdpSigned3": data})
	if err != nil {
		t.Fatal(err)
	}
	var result sgp22.AuthenticateClientResponse
	if err := json.Unmarshal(input, &result); err == nil {
		t.Fatal("accepted noncanonical signed payload")
	}
}

func TestV3LPAWireCapabilities(t *testing.T) {
	caps := bertlv.NewValue(bertlv.ContextSpecific.Primitive(5), []byte{2, 0xc4})
	req := AuthenticateServerRequest{IMEI: IMEI{1, 2, 3, 4}, LPARSPCapability: caps, DeviceTestMode: true}
	wire, err := req.MarshalBERTLV()
	if err != nil {
		t.Fatal(err)
	}
	device := wire.Select(bertlv.ContextSpecific.Constructed(0), bertlv.ContextSpecific.Constructed(1))
	data, err := device.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	want, _ := hex.DecodeString("a119800401020304a10b8b030301008c01008d01008400850202c4")
	if !bytes.Equal(data, want) {
		t.Fatalf("DeviceInfo %x, want %x", data, want)
	}
}

func TestV3RSPOperationEncoding(t *testing.T) {
	for _, test := range []struct {
		name      string
		operation RSPOperation
		want      []byte
	}{
		{"default", 0, nil},
		{"download", OperationDownload, nil},
		{"RPM", OperationRPM, []byte{6, 0x40}},
		{"download and RPM", OperationDownload | OperationRPM, []byte{6, 0xc0}},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := AuthenticateServerRequest{IMEI: IMEI{1, 2, 3, 4}, Operation: test.operation}
			wire, err := request.MarshalBERTLV()
			if err != nil {
				t.Fatal(err)
			}
			field := wire.Select(bertlv.ContextSpecific.Constructed(0), bertlv.ContextSpecific.Primitive(2))
			if test.want == nil {
				if field != nil {
					t.Fatalf("unexpected operation field %x", field.Value)
				}
			} else if field == nil || !bytes.Equal(field.Value, test.want) {
				t.Fatalf("operation field %v, want %x", field, test.want)
			}
		})
	}
}

func TestSignedEventProfileSelection(t *testing.T) {
	id, err := sgp22.NewICCID("8944476500001224158")
	if err != nil {
		t.Fatal(err)
	}
	other, err := sgp22.NewICCID("89444765000012241580")
	if err != nil {
		t.Fatal(err)
	}
	for _, salt := range []string{"", "01234567"} {
		hash := sha256.Sum256([]byte("8944476500001224158F" + salt))
		octets := bertlv.Universal.Primitive(4)
		fields := []*bertlv.TLV{bertlv.NewChildren(bertlv.Universal.Constructed(16), bertlv.NewValue(octets, hash[:]))}
		if salt != "" {
			fields = append(fields, bertlv.NewValue(octets, []byte(salt)))
		}
		fields = append(fields, bertlv.NewValue(bertlv.ContextSpecific.Primitive(17), []byte("Operator")), bertlv.NewChildren(sgp22.TagProfileOwner, bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), []byte{0x42, 0xf6, 0x18})))
		var e sgp22.EventEntry
		if err := decodeEventFields(&e, fields); err != nil {
			t.Fatal(err)
		}
		if !e.MatchesICCID(id) || e.MatchesICCID(other) || e.ServiceProviderName != "Operator" || e.OperatorID.MCC() != "246" {
			t.Fatalf("event %+v", e)
		}
	}
	var e sgp22.EventEntry
	if !e.MatchesICCID(other) {
		t.Fatal("unrestricted event did not match")
	}
	if err := decodeEventFields(&e, []*bertlv.TLV{bertlv.NewValue(bertlv.Universal.Primitive(4), []byte("01234567"))}); err == nil {
		t.Fatal("salt without hashed ICCIDs accepted")
	}
}
