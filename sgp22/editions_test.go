package sgp22_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v2 "github.com/damonto/euicc-go/sgp22/v2"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

func TestProfilePortIsEditionSpecific(t *testing.T) {
	port := bertlv.NewValue(sgp22v3.TagEnabledOnESIMPort, []byte{2})
	item := bertlv.NewChildren(bertlv.Private.Constructed(3), port,
		bertlv.NewValue(sgp22v3.TagEnabledOnESIMPort, []byte{32}))
	var legacy sgp22.ProfileInfo
	var current sgp22v3.ProfileInfo
	if err := current.UnmarshalBERTLV(item); err != nil || !current.HasField(sgp22v3.TagEnabledOnESIMPort) || current.V3.EnabledOnESIMPort == nil || *current.V3.EnabledOnESIMPort != 2 {
		t.Fatalf("v3 profile port = %v, error = %v", current.V3.EnabledOnESIMPort, err)
	}
	port.Value = []byte{32}
	if err := legacy.UnmarshalBERTLV(item); err != nil {
		t.Fatalf("v2 rejected unknown profile field: %v", err)
	}
	if err := current.UnmarshalBERTLV(item); err == nil || *current.V3.EnabledOnESIMPort != 2 {
		t.Fatalf("invalid v3 port replaced previous response: %+v, %v", current, err)
	}
}

func TestRPMNotificationEventIsEditionSpecific(t *testing.T) {
	wire := []byte{0, 1} // Named bit 7, rpmResult.
	var current sgp22v3.NotificationEvent
	if err := current.UnmarshalBinary(wire); err != nil || current != sgp22v3.NotificationEventRPMResult {
		t.Fatalf("v3 decoded event = %v, error = %v", current, err)
	}
	var legacy sgp22.NotificationEvent
	if err := legacy.UnmarshalBinary(wire); err == nil {
		t.Fatal("v2 accepted rpmResult")
	}
	if _, err := sgp22.NotificationEvent(7).MarshalBinary(); err == nil {
		t.Fatal("v2 encoded rpmResult")
	}
}

func TestCommonNotificationFiltersHaveSameEncoding(t *testing.T) {
	legacy, err := (&sgp22v2.ListNotificationRequest{
		Filter: map[sgp22.NotificationEvent]bool{sgp22.NotificationEventInstall: true, sgp22.NotificationEventDelete: true},
	}).MarshalBERTLV()
	if err != nil {
		t.Fatal(err)
	}
	current, err := (&sgp22v3.ListNotificationRequest{
		Filter: map[sgp22v3.NotificationEvent]bool{sgp22v3.NotificationEventInstall: true, sgp22v3.NotificationEventDelete: true},
	}).MarshalBERTLV()
	if err != nil {
		t.Fatal(err)
	}
	v2Wire, err := legacy.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	v3Wire, err := current.Bytes()
	if err != nil || !bytes.Equal(v2Wire, v3Wire) {
		t.Fatalf("common filter encodings: v2=%x v3=%x err=%v", v2Wire, v3Wire, err)
	}
}

func TestDeviceCapabilityFieldsFollowEdition(t *testing.T) {
	releases := map[sgp22.Capability][3]byte{sgp22.CRL: {2, 5, 0}}
	old, err := (sgp22.DeviceCapabilities{Releases: releases}).MarshalBERTLV()
	if err != nil || old.First(bertlv.ContextSpecific.Primitive(7)) == nil {
		t.Fatalf("v2 CRL encoding: %v, %v", old, err)
	}
	if _, err := (sgp22v3.DeviceCapabilities{Releases: releases}).MarshalBERTLV(); err == nil {
		t.Fatal("v3 advertised v2 CRL capability")
	}
	current, err := (sgp22v3.DeviceCapabilities{
		Releases:   map[sgp22.Capability][3]byte{sgp22.LTE: {1, 2, 3}},
		FormFactor: 1,
		NAI:        &[3]byte{1, 0, 0},
	}).MarshalBERTLV()
	if err != nil {
		t.Fatal(err)
	}
	data, err := current.Bytes()
	// LTE release, LPA version, CAT classes, form factor and NAI, in ASN.1 field order.
	want := []byte{0xa1, 0x17, 0x85, 3, 1, 2, 3, 0x8b, 3, 3, 1, 0, 0x8c, 1, 0, 0x8d, 1, 1, 0xae, 5, 0x80, 3, 1, 0, 0}
	if err != nil || !bytes.Equal(data, want) {
		t.Fatalf("v3 capabilities = %x, error = %v", data, err)
	}
}

func TestDownloadFailureUsesASN1Integer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		response sgp22.CardResponse
	}{
		{"v2", (&sgp22v2.PrepareDownloadRequest{TransactionID: []byte{9}}).CardResponse()},
		{"v3", (&sgp22v3.PrepareDownloadRequest{TransactionID: []byte{9}}).CardResponse()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, tag := range []bertlv.Tag{bertlv.ContextSpecific.Primitive(1), bertlv.Universal.Primitive(2)} {
				reply := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(33),
					bertlv.NewChildren(bertlv.ContextSpecific.Constructed(1),
						bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), []byte{9}),
						bertlv.NewValue(tag, []byte{2})))
				if err := tc.response.UnmarshalBERTLV(reply); err != nil {
					t.Fatal(err)
				}
				err := tc.response.Valid()
				if !tag.Equal(bertlv.Universal.Primitive(2)) {
					if !errors.Is(err, sgp22.ErrUnexpectedTag) {
						t.Fatalf("unexpected error tag %x: %v", tag, err)
					}
					continue
				}
				var card *sgp22.CardOperationError
				if !errors.As(err, &card) || card.Code != 2 || !bytes.Equal(card.TransactionID, []byte{9}) {
					t.Fatalf("error tag %x: %v", tag, err)
				}
			}
		})
	}
}

func TestQueuedRPMResultByEdition(t *testing.T) {
	metadata := notificationMetadataTLV()
	metadata.First(bertlv.ContextSpecific.Primitive(1)).Value = []byte{0, 1}
	signature := bertlv.NewValue(bertlv.ContextSpecific.Primitive(1), make([]byte, 64))
	reply := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(1),
		bertlv.NewChildren(bertlv.ContextSpecific.Constructed(0), metadata), signature)
	var current sgp22v3.PendingNotification
	if err := current.UnmarshalBERTLV(reply); err != nil || current.Notification.ProfileManagementOperation != sgp22.NotificationEventRPMResult {
		t.Fatalf("v3 RPM result: %+v, %v", current, err)
	}
	if installed, err := current.InstallationResult(); installed != nil || err != nil {
		t.Fatalf("RPM result reported as installation: %+v, %v", installed, err)
	}
	var legacy sgp22.PendingNotification
	if err := legacy.UnmarshalBERTLV(reply); !errors.Is(err, sgp22.ErrUnexpectedTag) {
		t.Fatalf("v2 RPM result: %v", err)
	}
	signature.Value = signature.Value[:63]
	if err := current.UnmarshalBERTLV(reply); !errors.Is(err, sgp22.ErrUnexpectedTag) {
		t.Fatalf("truncated RPM signature: %v", err)
	}
}
