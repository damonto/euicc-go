package sgp22

import (
	"bytes"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
)

func TestListNotificationRequestEncodesFilterBits(t *testing.T) {
	request, err := (&ListNotificationRequest{
		Filter: map[NotificationEvent]bool{
			NotificationEventInstall:   true,
			NotificationEventDelete:    true,
			NotificationEventRPMResult: true,
		},
	}).MarshalBERTLV()

	if err != nil {
		t.Fatalf("MarshalBERTLV() error = %v", err)
	}
	encoded, err := request.Bytes()
	if err != nil {
		t.Fatalf("request.Bytes() error = %v", err)
	}
	if want := []byte{0xbf, 0x28, 0x04, 0x81, 0x02, 0x00, 0x91}; !bytes.Equal(encoded, want) {
		t.Errorf("request.Bytes() = % X, want % X", encoded, want)
	}
}

func TestNotificationEventRejectsInvalidBitCount(t *testing.T) {
	var event NotificationEvent

	for _, input := range [][]byte{{0x04, 0x00}, {0x04, 0xc0}, {0x07, 0, 0x80}} {
		if err := event.UnmarshalBinary(input); err == nil {
			t.Errorf("NotificationEvent.UnmarshalBinary(% X) error = nil", input)
		}
	}
}

func TestAuthenticateServerRequestContextParameters(t *testing.T) {
	for _, tt := range []struct {
		name       string
		id         IMEI
		matchingID []byte
		want       []byte
	}{
		{
			name: "TAC only",
			id:   IMEI{1, 2, 3, 4},
			want: []byte{0xa0, 21, 0xa1, 19, 0x80, 4, 1, 2, 3, 4, 0xa1, 11, 0x8b, 3, 3, 1, 0, 0x8c, 1, 0, 0x8d, 1, 0},
		},
		{
			name:       "matching ID and full IMEI",
			id:         IMEI{1, 2, 3, 4, 5, 6, 7, 8},
			matchingID: []byte("A"),
			want:       []byte{0xa0, 34, 0x80, 1, 'A', 0xa1, 29, 0x80, 4, 1, 2, 3, 4, 0xa1, 11, 0x8b, 3, 3, 1, 0, 0x8c, 1, 0, 0x8d, 1, 0, 0x82, 8, 1, 2, 3, 4, 5, 6, 7, 8},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := AuthenticateServerRequest{IMEI: tt.id, MatchingID: tt.matchingID}
			raw, err := req.MarshalBERTLV()
			if err != nil {
				t.Fatal(err)
			}
			got, err := raw.First(bertlv.ContextSpecific.Constructed(0)).Bytes()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, tt.want) {
				t.Fatalf("context parameters = %x, want %x", got, tt.want)
			}
		})
	}
}

func TestListNotificationRequestRejectsUnknownEvent(t *testing.T) {
	r := ListNotificationRequest{Filter: map[NotificationEvent]bool{8: true}}
	if _, err := r.MarshalBERTLV(); err == nil {
		t.Fatal("accepted unknown v3 event 8")
	}
}
