package sgp22

import (
	"bytes"
	"encoding/hex"
	"testing"
)

// This v3 eUICC supports Ov3 signing and has no variant O signing key.
func TestCardInfo1V3Fields(t *testing.T) {
	raw, err := hex.DecodeString("bf20408203020100a91604140000000000000000000000000000000000000000aa00b11604140000000000000000000000000000000000000001880200c09303030100")
	if err != nil {
		t.Fatal(err)
	}
	var info EUICCInfo1
	if err := info.UnmarshalResponseAPDU(raw); err != nil {
		t.Fatal(err)
	}
	if info.LowestSVN.String() != "2.1.0" || info.HighestSVN == nil || info.HighestSVN.String() != "3.1.0" ||
		len(info.SigningKeyIDs) != 0 || len(info.SigningKeyIDsV3) != 1 || info.SigningKeyIDsV3[0][19] != 1 ||
		!info.RSPCapabilities.Has(1) || !bytes.Equal(info.ResponseData, raw) {
		t.Fatalf("decoded info: %+v", info)
	}
}
