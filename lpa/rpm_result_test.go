package lpa

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

func TestRPMSignedPartialFailure(t *testing.T) {
	value := func(tag bertlv.Tag, s string) *bertlv.TLV {
		b, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return bertlv.NewValue(tag, b)
	}
	c, p := bertlv.ContextSpecific.Constructed, bertlv.ContextSpecific.Primitive
	seq := bertlv.Universal.Constructed(16)
	id := "988821436587092143f5"
	cardID, _ := hex.DecodeString(id)
	commands := []RPMCommand{{Action: RPMList, ICCID: sgp22.ICCID(cardID).String()}, {Action: RPMDelete, ICCID: sgp22.ICCID(cardID).String()}, {Action: RPMEnable}}
	notification := bertlv.NewChildren(c(47), value(p(0), "01"), value(p(1), "0001"), bertlv.NewValue(bertlv.Universal.Primitive(12), []byte("dp.example")))
	listed := bertlv.NewChildren(seq, bertlv.NewChildren(c(45), bertlv.NewChildren(c(45), bertlv.NewChildren(c(0)))))
	denied := bertlv.NewChildren(seq, value(sgp22.TagICCID, id), bertlv.NewChildren(c(51), value(p(0), "03")))
	final := bertlv.NewChildren(c(2), bertlv.NewChildren(c(0), listed, denied))
	signed := bertlv.NewChildren(c(0), value(p(0), "01"), notification, value(bertlv.Universal.Primitive(6), "2a03"), final)
	reply := bertlv.NewChildren(c(68), bertlv.NewChildren(c(0), signed, bertlv.NewValue(p(1), bytes.Repeat([]byte{1}, 64))))
	out, pending, err := decodeRPMResult(reply, []byte{1}, commands)
	if err == nil || pending == nil || out == nil || len(out.Outcomes) != 2 || out.Outcomes[1].Code != 3 {
		t.Fatalf("partial execution: %+v, pending=%v, err=%v", out, pending, err)
	}
	if !pending.PendingNotification.Tag.Equal(c(1)) {
		t.Fatalf("receipt tag %x", pending.PendingNotification.Tag)
	}
	if _, receipt, err := decodeRPMResult(reply, []byte{2}, commands); err == nil || receipt != nil {
		t.Fatal("accepted mismatched transaction")
	}
}
