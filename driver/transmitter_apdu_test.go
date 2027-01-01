package driver

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

func TestTransmitterBuildsRecordedES10APDUs(t *testing.T) {
	iccid, err := sgp22.NewICCID("00000000000000000000")
	if err != nil {
		t.Fatalf("NewICCID() error = %v", err)
	}
	seqNumber := sgp22.SequenceNumber(1 << 30)
	searchCriteria, err := bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(0), seqNumber)
	if err != nil {
		t.Fatalf("MarshalValue() error = %v", err)
	}
	installEvent := sgp22v3.NotificationEventInstall
	enableEvent := sgp22v3.NotificationEventEnable
	disableEvent := sgp22v3.NotificationEventDisable
	deleteEvent := sgp22v3.NotificationEventDelete
	installCriteria, err := bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(1), &installEvent)
	if err != nil {
		t.Fatalf("MarshalValue() error = %v", err)
	}
	enableCriteria, err := bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(1), &enableEvent)
	if err != nil {
		t.Fatalf("MarshalValue() error = %v", err)
	}
	disableCriteria, err := bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(1), &disableEvent)
	if err != nil {
		t.Fatalf("MarshalValue() error = %v", err)
	}
	deleteCriteria, err := bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(1), &deleteEvent)
	if err != nil {
		t.Fatalf("MarshalValue() error = %v", err)
	}

	tests := []struct {
		name    string
		request bertlv.Marshaler
		apdu    string
	}{
		{
			name:    "EuiccConfiguredAddresses",
			request: new(sgp22v3.EuiccConfiguredAddressesRequest),
			apdu:    "81E2910003BF3C0000",
		},
		{
			name:    "SetDefaultDPAddress",
			request: &sgp22v3.SetDefaultDPAddressRequest{DefaultDPAddress: "example.com"},
			apdu:    "81E2910010BF3F0D800B6578616D706C652E636F6D00",
		},
		{
			name:    "GetEuiccData",
			request: new(sgp22.GetEuiccDataRequest),
			apdu:    "81E2910006BF3E035C015A00",
		},
		{
			name:    "GetEuiccChallenge",
			request: new(sgp22.GetEuiccChallengeRequest),
			apdu:    "81E2910003BF2E0000",
		},
		{
			name:    "GetEuiccInfo1",
			request: &sgp22.GetEuiccInfoRequest{Version: sgp22.EuiccInfoVersion1},
			apdu:    "81E2910003BF200000",
		},
		{
			name:    "GetEuiccInfo2",
			request: &sgp22.GetEuiccInfoRequest{Version: sgp22.EuiccInfoVersion2},
			apdu:    "81E2910003BF220000",
		},
		{
			name:    "ListNotificationAll",
			request: new(sgp22v3.ListNotificationRequest),
			apdu:    "81E2910003BF280000",
		},
		{
			name: "ListNotificationInstall",
			request: &sgp22v3.ListNotificationRequest{
				Filter: map[sgp22v3.NotificationEvent]bool{sgp22v3.NotificationEventInstall: true},
			},
			apdu: "81E2910007BF28048102078000",
		},
		{
			name: "ListNotificationEnable",
			request: &sgp22v3.ListNotificationRequest{
				Filter: map[sgp22v3.NotificationEvent]bool{sgp22v3.NotificationEventEnable: true},
			},
			apdu: "81E2910007BF28048102064000",
		},
		{
			name: "ListNotificationDisable",
			request: &sgp22v3.ListNotificationRequest{
				Filter: map[sgp22v3.NotificationEvent]bool{sgp22v3.NotificationEventDisable: true},
			},
			apdu: "81E2910007BF28048102052000",
		},
		{
			name: "ListNotificationDelete",
			request: &sgp22v3.ListNotificationRequest{
				Filter: map[sgp22v3.NotificationEvent]bool{sgp22v3.NotificationEventDelete: true},
			},
			apdu: "81E2910007BF28048102041000",
		},
		{
			name:    "RetrieveNotificationsListAll",
			request: new(sgp22v3.RetrieveNotificationsListRequest),
			apdu:    "81E2910003BF2B0000",
		},
		{
			name: "RetrieveNotificationsListInstall",
			request: &sgp22v3.RetrieveNotificationsListRequest{
				SearchCriteria: installCriteria,
			},
			apdu: "81E2910009BF2B06A0048102078000",
		},
		{
			name: "RetrieveNotificationsListEnable",
			request: &sgp22v3.RetrieveNotificationsListRequest{
				SearchCriteria: enableCriteria,
			},
			apdu: "81E2910009BF2B06A0048102064000",
		},
		{
			name: "RetrieveNotificationsListDisable",
			request: &sgp22v3.RetrieveNotificationsListRequest{
				SearchCriteria: disableCriteria,
			},
			apdu: "81E2910009BF2B06A0048102052000",
		},
		{
			name: "RetrieveNotificationsListDelete",
			request: &sgp22v3.RetrieveNotificationsListRequest{
				SearchCriteria: deleteCriteria,
			},
			apdu: "81E2910009BF2B06A0048102041000",
		},
		{
			name:    "ProfileInfoListAll",
			request: new(sgp22v3.ProfileInfoListRequest),
			apdu:    "81E2910003BF2D0000",
		},
		{
			name: "EuiccMemoryReset",
			request: &sgp22.EuiccMemoryResetRequest{
				DeleteOperationalProfiles:     true,
				DeleteFieldLoadedTestProfiles: true,
				ResetDefaultSMDPAddress:       false,
			},
			apdu: "81E2910007BF3404820206C000",
		},
		{
			name: "SetNickname",
			request: &sgp22.SetNicknameRequest{
				ICCID:    iccid,
				Nickname: []byte("euicc-go-test"),
			},
			apdu: "81E291001EBF291B5A0A00000000000000000000900D65756963632D676F2D7465737400",
		},
		{
			name: "EnableProfile",
			request: &sgp22v3.ProfileOperationRequest{
				Operation:  sgp22.EnableProfile,
				Identifier: bertlv.NewValue(bertlv.Application.Primitive(26), iccid),
				Refresh:    false,
			},
			apdu: "81E2910014BF3111A00C5A0A0000000000000000000081010000",
		},
		{
			name: "DisableProfile",
			request: &sgp22v3.ProfileOperationRequest{
				Operation:  sgp22.DisableProfile,
				Identifier: bertlv.NewValue(bertlv.Application.Primitive(26), iccid),
				Refresh:    false,
			},
			apdu: "81E2910014BF3211A00C5A0A0000000000000000000081010000",
		},
		{
			name: "DeleteProfile",
			request: &sgp22v3.ProfileOperationRequest{
				Operation:  sgp22.DeleteProfile,
				Identifier: bertlv.NewValue(bertlv.Application.Primitive(26), iccid),
			},
			apdu: "81E291000FBF330C5A0A0000000000000000000000",
		},
		{
			name: "RetrieveNotificationsListBySequence",
			request: &sgp22v3.RetrieveNotificationsListRequest{
				SearchCriteria: searchCriteria,
			},
			apdu: "81E291000BBF2B08A00680044000000000",
		},
		{
			name: "NotificationSent",
			request: &sgp22.NotificationSentRequest{
				SequenceNumber: seqNumber,
			},
			apdu: "81E2910009BF300680044000000000",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			channel := &fakeSmartCardChannel{
				logicalChannel: 1,
				responses:      [][]byte{{0x90, 0x00}},
			}
			tx, err := NewTransmitter(t.Context(), discardLogger(), channel, []byte{0xA0}, 254)
			if err != nil {
				t.Fatalf("NewTransmitter() error = %v", err)
			}
			tlv, err := tt.request.MarshalBERTLV()
			if err != nil {
				t.Fatalf("MarshalBERTLV() error = %v", err)
			}
			encoded, err := tlv.Bytes()
			if err != nil {
				t.Fatalf("TLV.Bytes() error = %v", err)
			}
			if _, err := tx.TransmitRaw(t.Context(), encoded); err != nil {
				t.Fatalf("TransmitRaw() error = %v", err)
			}
			if got := hex.EncodeToString(channel.requests[0]); got != lowerHex(tt.apdu) {
				t.Fatalf("APDU = %s, want %s", got, lowerHex(tt.apdu))
			}
		})
	}
}

func lowerHex(s string) string {
	decoded, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return hex.EncodeToString(decoded)
}

func TestTransmitRetainsCardInfoResponseData(t *testing.T) {
	// The outer length uses two octets. Encoding the parsed TLV again
	// would shorten it and change the data sent to the SM-DP+.
	want := []byte{0xbf, 0x20, 0x81, 9, 0x82, 3, 2, 5, 0, 0xa9, 0, 0xaa, 0}
	channel := &fakeSmartCardChannel{
		logicalChannel: 1,
		responses:      [][]byte{append(bytes.Clone(want), 0x90, 0x00)},
	}
	tx, err := NewTransmitter(t.Context(), discardLogger(), channel, nil, 255)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var info sgp22v3.EUICCInfo1
	if err := tx.Transmit(t.Context(), &sgp22.GetEuiccInfoRequest{Version: sgp22.EuiccInfoVersion1}, &info); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(info.ResponseData, want) || info.LowestSVN.String() != "2.5.0" {
		t.Fatalf("ResponseData %x, SVN %v", info.ResponseData, info.LowestSVN)
	}
}
