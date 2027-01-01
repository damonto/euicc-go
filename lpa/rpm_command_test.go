package lpa

import (
	"bytes"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

func TestRPMConsentDetails(t *testing.T) {
	iccid := "89000123456789012341"
	id, _ := sgp22.NewICCID(iccid)
	target := value(sgp22.TagICCID, id)
	tags := value(bertlv.Application.Primitive(28), []byte{0x91, 0x9f, 0x70})
	search := children(constructed(0), target)
	name := value(sgp22.TagProfileName, []byte("New name"))
	metadata := children(constructed(42), name, tags)
	pkg := children(constructed(1),
		children(sequence, children(constructed(4), search, tags)),
		children(sequence, children(constructed(4), children(constructed(0), value(primitive(0), []byte{42, 3})))),
		children(sequence, children(constructed(5), target, metadata)))
	commands, err := rpmCommands(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if commands[0].ICCID != iccid || len(commands[0].RequestedTags) != 2 || !commands[0].RequestedTags[1].Equal(sgp22.TagProfileState) {
		t.Fatalf("list ICCID: %+v", commands[0])
	}
	if commands[1].ProfileOwnerOID != "1.2.3" || commands[1].RequestedTags != nil {
		t.Fatalf("list owner: %+v", commands[1])
	}
	update := commands[2]
	encoded, _ := name.Bytes()
	if update.ICCID != iccid || len(update.DeletedTags) != 2 || len(update.MetadataUpdates) != 1 || update.MetadataUpdates[0].Text == nil || *update.MetadataUpdates[0].Text != "New name" || !bytes.Equal(update.MetadataUpdates[0].Encoded, encoded) {
		t.Fatalf("metadata: %+v", update)
	}
	for _, detail := range []*bertlv.TLV{
		children(constructed(1), target, target),
		children(constructed(2), value(sgp22.TagICCID, bytes.Repeat([]byte{0xfa}, 10))),
		children(constructed(4), target), children(constructed(4), children(constructed(0), target, target)),
		children(constructed(4), search, value(bertlv.Application.Primitive(28), []byte{0x9f})),
		children(constructed(5), target), children(constructed(5), target, children(constructed(42))),
		children(constructed(5), target, children(constructed(42), name, name)),
		children(constructed(5), target, children(constructed(42), name, value(bertlv.Application.Primitive(28), []byte{0x92}))),
	} {
		if _, err := rpmCommands(children(constructed(1), children(sequence, detail))); err == nil {
			t.Errorf("accepted malformed RPM command %v", detail)
		}
	}
}
