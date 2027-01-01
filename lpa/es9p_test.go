package lpa

import (
	"context"
	"encoding/json"
	"errors"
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
	pending       map[sgp22.SequenceNumber]string
	failDelivery  sgp22.SequenceNumber
	afterAck      func()
	sent, removed []sgp22.SequenceNumber
}

func newQueueFixture() *queueFixture {
	return &queueFixture{pending: map[sgp22.SequenceNumber]string{4: "b.example", 3: "a.example", 1: "a.example", 2: "a.example"}, failDelivery: 2}
}

func queuedNotification(host string, seq byte) *bertlv.TLV {
	metadata := children(constructed(47), value(primitive(0), []byte{seq}), value(primitive(1), []byte{6, 0x40}), value(bertlv.Universal.Primitive(12), []byte(host)))
	return children(sequence, metadata, signature(), children(sequence), children(sequence))
}
func (q *queueFixture) Transmit(ctx context.Context, request bertlv.Marshaler, response bertlv.Unmarshaler) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch req := request.(type) {
	case *sgp22v3.RetrieveNotificationsListRequest:
		list := children(constructed(0))
		for seq, host := range q.pending {
			list.Children = append(list.Children, queuedNotification(host, byte(seq)))
		}
		return response.UnmarshalBERTLV(children(constructed(43), list))
	case *sgp22.NotificationSentRequest:
		q.removed = append(q.removed, req.SequenceNumber)
		delete(q.pending, req.SequenceNumber)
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
	if seq == q.failDelivery {
		status = http.StatusServiceUnavailable
	} else if q.afterAck != nil {
		q.afterAck()
	}
	return &http.Response{Header: http.Header{"X-Admin-Protocol": {"gsma/rsp/v2.1.0"}, "Content-Type": {"application/json;charset=UTF-8"}}, StatusCode: status, Body: http.NoBody}, nil
}

func TestSendNotificationsContinuesOtherRecipients(t *testing.T) {
	q := newQueueFixture()
	client := Client{APDU: q, HTTP: &rsphttp.Client{Client: &http.Client{Transport: q}}}
	err := client.SendNotifications(t.Context())
	if err == nil || !slices.Equal(q.sent, []sgp22.SequenceNumber{1, 2, 4}) || !slices.Equal(q.removed, []sgp22.SequenceNumber{1, 4}) {
		t.Fatalf("sent=%v removed=%v err=%v", q.sent, q.removed, err)
	}
	q.failDelivery = 0
	err = client.SendNotifications(t.Context())
	if err != nil || !slices.Equal(q.sent, []sgp22.SequenceNumber{1, 2, 4, 2, 3}) || !slices.Equal(q.removed, []sgp22.SequenceNumber{1, 4, 2, 3}) || len(q.pending) != 0 {
		t.Fatalf("retry: sent=%v removed=%v pending=%v err=%v", q.sent, q.removed, q.pending, err)
	}
}

func TestSendNotificationsCanceledAfterAck(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := newQueueFixture()
	q.afterAck = cancel
	client := Client{APDU: q, HTTP: &rsphttp.Client{Client: &http.Client{Transport: q}}}
	err := client.SendNotifications(ctx)
	if !errors.Is(err, context.Canceled) || !slices.Equal(q.sent, []sgp22.SequenceNumber{1}) || !slices.Equal(q.removed, q.sent) {
		t.Fatalf("sent=%v removed=%v err=%v", q.sent, q.removed, err)
	}
}

func TestInstallationDeliveryLeavesOtherRecordsQueued(t *testing.T) {
	q := newQueueFixture()
	client := Client{APDU: q, HTTP: &rsphttp.Client{Client: &http.Client{Transport: q}}}
	var result sgp22v3.PendingNotification
	if err := result.UnmarshalBERTLV(queuedNotification("a.example", 2)); err != nil {
		t.Fatal(err)
	}
	err := client.deliverNotifications(t.Context(), (*sgp22.PendingNotification)(&result))
	if err == nil || !slices.Equal(q.sent, []sgp22.SequenceNumber{1, 2}) || !slices.Equal(q.removed, []sgp22.SequenceNumber{1}) {
		t.Fatalf("sent=%v removed=%v err=%v", q.sent, q.removed, err)
	}
}
