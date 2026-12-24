package cli

import (
	"errors"
	"flag"
	"testing"
)

func TestValidCommand(t *testing.T) {
	c, err := parse([]string{"--driver", "qmi", "--device", "/dev/cdc-wdm0", "--slot", "2", "profile", "show", "8944476500001224158", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if c.driver != "qmi" || c.slot != 2 || !c.json || c.iccid != "8944476500001224158" {
		t.Fatalf("unexpected command: %+v", c)
	}
	c, err = parse([]string{"profile", "rename", "8944476500001224158", "--json"})
	if err != nil || c.nickname != "--json" {
		t.Fatalf("nickname parsed as flag: %+v, %v", c, err)
	}
}

func TestInvalidUsage(t *testing.T) {
	for _, args := range [][]string{
		{"--device", "/dev/cdc-wdm0"}, {"unknown", "command"}, {"profile", "list", "extra"},
		{"--slot", "0", "card", "info"}, {"--device=", "profile", "list"}, {"--driver", "at", "profile", "list"},
		{"profile", "show", "12345"}, {"profile", "enable", "894447650000122415a"},
		{"--json", "profile", "disable", "8944476500001224158"},
	} {
		if _, err := parse(args); err == nil {
			t.Errorf("parse(%q) succeeded", args)
		}
	}
	if _, err := parse([]string{"--help"}); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("--help: %v", err)
	}
}

func TestDownloadArguments(t *testing.T) {
	const full = "LPA:1$dp.example$TOKEN$1.2.3$1"
	base := []string{"--identity", "12345678", "profile", "download"}
	for _, tc := range []struct {
		args                       []string
		wantCode, wantConfirmation string
	}{
		{[]string{"--default", "--confirmation-code", "0012"}, "", "0012"},
		{[]string{"--smdp", "dp.example"}, "LPA:1$dp.example$", ""},
		{[]string{"--smdp", "dp.example", "--activation-code", "TOKEN", "--confirmation-code", "0012"}, "LPA:1$dp.example$TOKEN", "0012"},
		{[]string{"--activation-code", full}, full, ""},
		{[]string{"--activation-code", "1$dp.example$TOKEN"}, "1$dp.example$TOKEN", ""},
	} {
		c, err := parse(append(base, tc.args...))
		if err != nil || c.activationCode != tc.wantCode || c.confirmationCode != tc.wantConfirmation {
			t.Errorf("parse(%q) got activation %q, confirmation %q, err %v", tc.args, c.activationCode, c.confirmationCode, err)
		}
	}
	for _, args := range [][]string{
		nil, {"--activation-code", "TOKEN"}, {"--activation-code", "LPA:invalid"},
		{"--smdp", "https://dp.example"}, {"--smdp", "dp.example", "--activation-code", full},
		{"--smdp", "dp.example", "extra"}, {"--confirmation-code", "0012"},
	} {
		if _, err := parse(append(base, args...)); err == nil {
			t.Errorf("parse(%q) succeeded", args)
		}
	}
}

func TestRPMDefaultArguments(t *testing.T) {
	base := []string{"--identity", "12345678", "rpm", "run", "--default"}
	if c, err := parse(base); err != nil || c.activationCode != "" {
		t.Fatalf("RPM default selection: %+v, %v", c, err)
	}
	for _, extra := range [][]string{{"--activation-code", "TOKEN"}, {"--smdp", "dp.example"}, {"--confirmation-code", "1234"}} {
		if _, err := parse(append(base, extra...)); err == nil {
			t.Errorf("accepted incompatible flags %v", extra)
		}
	}
}

func TestProfileUpdateRequiresICCIDAndDevice(t *testing.T) {
	id := "8944476500001224158"
	c, err := parse([]string{"--identity", "12345678", "profile", "update", id})
	if err != nil || c.iccid != id || c.info.TAC != "12345678" {
		t.Fatalf("command = %+v, error=%v", c, err)
	}
	for _, args := range [][]string{{"profile", "update", id}, {"--identity", "12345678", "profile", "update", "invalid"}} {
		if _, err := parse(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestDeviceTestMode(t *testing.T) {
	for _, args := range [][]string{
		{"card", "reset", "--test-profiles"},
		{"card", "reset", "--operational", "--test-profiles"},
		{"--test-mode", "profile", "list"},
	} {
		if _, err := parse(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	c, err := parse([]string{"--test-mode", "card", "reset", "--test-profiles"})
	if err != nil || !c.reset.DeleteFieldLoadedTestProfiles {
		t.Fatalf("test profile reset: %+v, %v", c, err)
	}
	c, err = parse([]string{"--test-mode", "--identity", "12345678", "profile", "download", "--default"})
	if err != nil || !c.info.TestMode {
		t.Fatalf("test mode in device info: %+v, %v", c.info, err)
	}
}
