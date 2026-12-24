package lpa

import "testing"

func TestActivationCodeForms(t *testing.T) {
	for _, input := range []string{"1$DP.EXAMPLE$ABC$$1", "LPA:1$DP.EXAMPLE$ABC$$1$$$extension"} {
		var code ActivationCode
		if err := code.UnmarshalText([]byte(input)); err != nil {
			t.Fatal(err)
		}
		raw, err := code.MarshalText()
		if err != nil || string(raw) != "LPA:1$DP.EXAMPLE$ABC$$1" || !code.ConfirmationCodeRequired {
			t.Fatalf("round trip = %s, %v", raw, err)
		}
	}
	for _, input := range []string{"LPA:10$DP.EXAMPLE$ABC", "1$DP.EXAMPLE", "1$dp.example/path$ABC", "1$dp.example$bad-token", "1$dp.example$ABC$$2"} {
		var code ActivationCode
		if err := code.UnmarshalText([]byte(input)); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}
