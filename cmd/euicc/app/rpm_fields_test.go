package app

import (
	"strings"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

func TestRPMConsentLabels(t *testing.T) {
	query := lpa.RPMCommand{Action: lpa.RPMList, ProfileOwnerOID: "1.2.3", RequestedTags: []bertlv.Tag{sgp22.TagICCID, sgp22.TagNickname}}
	if got := RPMCommandLabel(query); got != "list for profile owner 1.2.3 [requested: ICCID, nickname]" {
		t.Fatal(got)
	}
	change := lpa.RPMCommand{Action: lpa.RPMUpdateMetadata, ICCID: "89000123456789012341", MetadataUpdates: []lpa.RPMMetadataUpdate{{Tag: sgp22.TagProfileName, Text: new("New name")}}, DeletedTags: []bertlv.Tag{sgp22.TagProfileIcon}}
	if got := RPMCommandLabel(change); !strings.Contains(got, `[set profile name to "New name"] [remove icon]`) {
		t.Fatal(got)
	}
}
