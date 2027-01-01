package lpa

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// infoCard exercises both sides of the ES10 codecs at the LPA boundary.
type infoCard struct {
	sgp22.Transmitter
	request *bertlv.TLV
	reply   *bertlv.TLV
}

func (c *infoCard) Transmit(ctx context.Context, request bertlv.Marshaler, response bertlv.Unmarshaler) error {
	var err error
	c.request, err = request.MarshalBERTLV()
	if err != nil {
		return err
	}
	return response.UnmarshalBERTLV(c.reply)
}

func TestListProfileUsesSelectedEdition(t *testing.T) {
	for _, version := range []Version{V2, V3} {
		card := &infoCard{reply: children(constructed(45), children(constructed(0),
			children(new(sgp22.ProfileInfo).Tag(), value(sgp22.TagProfileIcon, []byte{1, 2}), value(sgp22v3.TagEnabledOnESIMPort, []byte{2})),
		))}
		client := Client{version: version, APDU: card}
		profiles, err := client.ListProfile(t.Context(), nil, nil)
		if err != nil || len(profiles) != 1 {
			t.Fatalf("version %d profiles=%v err=%v", version, profiles, err)
		}
		tags, err := rpmTags(card.request.First(bertlv.Application.Primitive(28)))
		if err != nil {
			t.Fatal(err)
		}
		hasTag := func(want bertlv.Tag) bool { return slices.ContainsFunc(tags, want.Equal) }
		if !hasTag(sgp22.TagICCID) || !hasTag(sgp22.TagProfileState) || !hasTag(sgp22.TagProfileIcon) ||
			hasTag(sgp22v3.TagEnabledOnESIMPort) != (version == V3) || !bytes.Equal(profiles[0].Icon, []byte{1, 2}) {
			t.Fatalf("version %d requested %x, icon %x", version, tags, profiles[0].Icon)
		}
		port := profiles[0].V3.EnabledOnESIMPort
		if version == V3 && (port == nil || *port != 2) || version == V2 && port != nil {
			t.Fatalf("version %d decoded eSIM port %v", version, port)
		}
	}
}

func TestReadEUICCInfo(t *testing.T) {
	octets := bertlv.Universal.Primitive(4)
	keyA, keyB := bytes.Repeat([]byte{0x11}, 20), bytes.Repeat([]byte{0x22}, 20)
	common := []*bertlv.TLV{
		value(primitive(2), []byte{2, 5, 0}),
		children(constructed(9), value(octets, keyB), value(octets, keyA)),
		children(constructed(10), value(octets, keyA)),
	}
	card := &infoCard{reply: children(constructed(32), common...)}
	client := Client{APDU: card}
	first, err := client.EUICCInfo1(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wantResponseData, err := card.reply.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.ResponseData, wantResponseData) {
		t.Fatalf("Info1 ResponseData = %x, want %x", first.ResponseData, wantResponseData)
	}
	if !card.request.Tag.Equal(constructed(32)) || first.LowestSVN.String() != "2.5.0" {
		t.Fatalf("Info1 tag %x, SVN %v", card.request.Tag, first.LowestSVN)
	}
	if !reflect.DeepEqual(first.VerificationKeyIDs, [][]byte{keyB, keyA}) || !reflect.DeepEqual(first.SigningKeyIDs, [][]byte{keyA}) {
		t.Fatalf("unexpected key IDs: %+v", first)
	}
	card.reply = children(constructed(34), common...)
	resource := value(primitive(4), []byte{0x81, 1, 0, 0x82, 3, 1, 2, 3, 0x83, 2, 0, 0x80})
	card.reply.Children = append(card.reply.Children,
		value(primitive(1), []byte{2, 3, 1}), value(primitive(3), []byte{1, 0, 0}), resource,
		value(primitive(5), []byte{6, 0x40}), value(primitive(8), []byte{2, 0x84}),
		value(octets, []byte{1, 1, 0}), value(bertlv.Universal.Primitive(12), []byte("SAS")))
	info, err := client.EUICCInfo2(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wantResponseData, err = card.reply.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(info.ResponseData, wantResponseData) {
		t.Fatalf("Info2 ResponseData = %x, want %x", info.ResponseData, wantResponseData)
	}
	if !card.request.Tag.Equal(constructed(34)) || info.FirmwareVersion.String() != "1.0.0" || info.SASAccreditationNumber != "SAS" {
		t.Fatalf("Info2 header: %+v", info)
	}
	wantResources := sgp22.CardResources{FreeNonVolatileBytes: 0x010203, FreeVolatileBytes: 128}
	if info.Resources != wantResources {
		t.Fatalf("resources: %+v", info.Resources)
	}
	if !info.RSPCapabilities.Has(sgp22.RSPServiceSpecificData) || info.RSPCapabilities.Has(sgp22.RSPCRLSupport) || !info.UICCCapabilities.Has(sgp22.UICCUSIM) {
		t.Fatalf("capabilities: RSP %v, UICC %v", info.RSPCapabilities, info.UICCCapabilities)
	}
	if info.Certification != nil || info.TS102241Version != nil {
		t.Fatal("missing optional fields were populated")
	}
	card.reply.Children = append(card.reply.Children,
		value(primitive(6), []byte{1, 2, 3}), children(constructed(12), value(primitive(0), []byte("platform")), value(primitive(1), []byte("https://example.org"))),
		value(primitive(13), []byte{6, 0x40}), children(constructed(15), value(octets, []byte{3, 2, 0})))
	info, err = client.EUICCInfo2(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if info.TS102241Version == nil || info.TS102241Version.String() != "1.2.3" {
		t.Fatalf("TS 102 241 version: %v", info.TS102241Version)
	}
	if info.Certification == nil || info.Certification.PlatformLabel != "platform" || !info.TREProperties.Has(sgp22.TREIntegrated) {
		t.Fatalf("certification: %+v, TRE %v", info.Certification, info.TREProperties)
	}
	if !reflect.DeepEqual(info.AdditionalProfileVersions, []sgp22.Version{{Major: 3, Minor: 2}}) {
		t.Fatalf("additional versions: %v", info.AdditionalProfileVersions)
	}
	resource.Value = resource.Value[:len(resource.Value)-1]
	if info, err = client.EUICCInfo2(t.Context()); err == nil || info != nil {
		t.Fatalf("truncated resources: %+v, %v", info, err)
	}
}

func TestProfileDetails(t *testing.T) {
	id, err := sgp22.NewICCID("8944476500001224158")
	if err != nil {
		t.Fatal(err)
	}
	entry := children(bertlv.Private.Constructed(3), value(sgp22.TagICCID, id), value(sgp22.TagNickname, nil))
	list := children(constructed(0), entry)
	card := &infoCard{reply: children(constructed(45), list)}
	client := Client{APDU: card}
	var profile *sgp22.ProfileInfo
	for _, tc := range []struct {
		version Version
		tags    string
	}{
		{V2, "5a4f9f70909192939495b7b699b8bf22"},
		{V3, "5a4f9f70909192939495b7ba9f24bf20b699b8bf22"},
	} {
		client.version = tc.version
		profile, err = client.ProfileDetails(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		tagList := card.request.First(bertlv.Application.Primitive(28))
		if tagList == nil || hex.EncodeToString(tagList.Value) != tc.tags {
			t.Fatalf("edition %d profile detail tags = %v, want %s", tc.version, tagList, tc.tags)
		}
		if criterion := card.request.Select(constructed(0), sgp22.TagICCID); criterion == nil || !bytes.Equal(criterion.Value, id) {
			t.Fatalf("edition %d profile detail search criterion = %v", tc.version, criterion)
		}
	}
	if !profile.HasField(sgp22.TagNickname) || profile.HasField(sgp22.TagProfileName) || profile.IconType != sgp22.ProfileIconTypeUnknown {
		t.Fatalf("unexpected optional fields: %+v", profile)
	}
	entry.First(sgp22.TagICCID).Value = make([]byte, 10)
	if _, err := client.ProfileDetails(t.Context(), id); err == nil {
		t.Fatal("accepted mismatched ICCID")
	}
	list.Children = nil
	if _, err := client.ProfileDetails(t.Context(), id); !errors.Is(err, sgp22.ErrICCIDNotFound) {
		t.Fatalf("empty list: %v", err)
	}
}

func TestQueuedInstallationResult(t *testing.T) {
	for _, failed := range []bool{false, true} {
		f := newDownloadFixture(t)
		f.installationFails = failed
		f.ack = 200 // Leave the signed result in the queue.
		live, err := f.download()
		if live == nil || !errors.Is(err, ErrNotificationPending) {
			t.Fatalf("download: %v", err)
		}
		list, err := f.client().RetrieveNotificationList(t.Context(), nil)
		if err != nil || len(list) != 1 {
			t.Fatalf("retrieve: %v, %v", list, err)
		}
		result, err := list[0].InstallationResult()
		var cardErr *sgp22.LoadBoundProfilePackageError
		if result == nil || (err != nil) != failed || errors.As(err, &cardErr) != failed || !bytes.Equal(result.TransactionID, live.Installation.TransactionID) ||
			!bytes.Equal(result.ISDPAID(), live.Installation.ISDPAID()) || result.Notification.SequenceNumber != 7 || result.SMDPOID != "1.2.3" {
			t.Fatalf("queued installation result: %+v, %v", result, err)
		}
	}
	other := sgp22v3.PendingNotification{PendingNotification: children(sequence)}
	if r, err := other.InstallationResult(); r != nil || err != nil {
		t.Fatalf("ordinary notification: %v, %v", r, err)
	}
	invalid := sgp22v3.PendingNotification{PendingNotification: children(constructed(55))}
	if r, err := invalid.InstallationResult(); r != nil || err == nil {
		t.Fatalf("invalid installation result: %v, %v", r, err)
	}
}
