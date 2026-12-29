package lpa

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	rsphttp "github.com/damonto/euicc-go/http"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

type queueFixture struct {
	sgp22.Transmitter
	sent, removed []sgp22.SequenceNumber
}

func queuedNotification(host string, seq byte) *bertlv.TLV {
	metadata := children(constructed(47), value(primitive(0), []byte{seq}), value(primitive(1), []byte{6, 0x40}), value(bertlv.Universal.Primitive(12), []byte(host)))
	return children(sequence, metadata, signature(), children(sequence), children(sequence))
}
func (q *queueFixture) Transmit(request bertlv.Marshaler, response bertlv.Unmarshaler) error {
	switch req := request.(type) {
	case *sgp22v3.RetrieveNotificationsListRequest:
		list := children(constructed(0), queuedNotification("b.example", 4), queuedNotification("a.example", 3), queuedNotification("a.example", 1), queuedNotification("a.example", 2))
		return response.UnmarshalBERTLV(children(constructed(43), list))
	case *sgp22.NotificationSentRequest:
		q.removed = append(q.removed, req.SequenceNumber)
		return response.UnmarshalBERTLV(children(constructed(48), value(primitive(0), []byte{0})))
	}
	return fmt.Errorf("unexpected queue operation %T", request)
}

func (q *queueFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	var request sgp22.ES9HandleNotificationRequest
	if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
		return nil, err
	}
	var item sgp22v3.PendingNotification
	if err := item.UnmarshalBERTLV(request.PendingNotification); err != nil {
		return nil, err
	}
	seq := item.Notification.SequenceNumber
	q.sent = append(q.sent, seq)
	status := http.StatusNoContent
	if seq == 2 {
		status = http.StatusServiceUnavailable
	}
	return &http.Response{Header: http.Header{"X-Admin-Protocol": {"gsma/rsp/v2.1.0"}, "Content-Type": {"application/json;charset=UTF-8"}}, StatusCode: status, Body: http.NoBody}, nil
}

func TestSendNotificationsContinuesOtherRecipients(t *testing.T) {
	q := new(queueFixture)
	client := Client{APDU: q, HTTP: &rsphttp.Client{Client: &http.Client{Transport: q}}}
	err := client.SendNotifications()
	if err == nil || !slices.Equal(q.sent, []sgp22.SequenceNumber{1, 2, 4}) || !slices.Equal(q.removed, []sgp22.SequenceNumber{1, 4}) {
		t.Fatalf("sent=%v removed=%v err=%v", q.sent, q.removed, err)
	}
}

func TestInstallationDeliveryLeavesOtherRecordsQueued(t *testing.T) {
	q := new(queueFixture)
	client := Client{APDU: q, HTTP: &rsphttp.Client{Client: &http.Client{Transport: q}}}
	var result sgp22v3.PendingNotification
	if err := result.UnmarshalBERTLV(queuedNotification("a.example", 2)); err != nil {
		t.Fatal(err)
	}
	err := client.deliverNotifications((*sgp22.PendingNotification)(&result))
	if err == nil || !slices.Equal(q.sent, []sgp22.SequenceNumber{1, 2}) || !slices.Equal(q.removed, []sgp22.SequenceNumber{1}) {
		t.Fatalf("sent=%v removed=%v err=%v", q.sent, q.removed, err)
	}
}
