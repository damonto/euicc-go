package cli

import (
	"errors"
	"flag"
	"testing"

	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

func TestInteractiveVersion(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want lpa.Version
		ui   bool
	}{
		{nil, lpa.V2, true},
		{[]string{"--rsp-version=v2"}, lpa.V2, true},
		{[]string{"--rsp-version", "v3"}, lpa.V3, true},
		{[]string{"--rsp-version", "v3", "profile", "list"}, lpa.V3, false},
		{[]string{"profile", "list"}, lpa.V2, false},
	} {
		cmd, err := Parse(tc.args)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tc.args, err)
		}
		if got, ui := cmd.InteractiveVersion(); ui != tc.ui || got != tc.want {
			t.Errorf("Parse(%q) = %v, %v, want %v, %v", tc.args, got, ui, tc.want, tc.ui)
		}
	}
}

func TestValidCommand(t *testing.T) {
	c, err := Parse([]string{"--driver", "qmi", "--device", "/dev/cdc-wdm0", "--slot", "2", "profile", "show", "8944476500001224158"})
	if err != nil {
		t.Fatal(err)
	}
	if c.driver != app.DriverQMI || c.slot != 2 || c.iccid != "8944476500001224158" {
		t.Fatalf("unexpected command: %+v", c)
	}
	c, err = Parse([]string{"profile", "rename", "8944476500001224158", "--json"})
	if err != nil || c.nickname != "--json" {
		t.Fatalf("nickname parsed as flag: %+v, %v", c, err)
	}
}

func TestDiscoveryArguments(t *testing.T) {
	args := []string{"--identity", "12345678", "discovery"}
	list, err := Parse(append(append([]string{}, args...), "list", "root.example"))
	if err != nil || list.version != lpa.V2 || list.server != "root.example" {
		t.Fatalf("v2 discovery list: %+v, %v", list, err)
	}
	process, err := Parse(append(args, "process", "dp.example", "order"))
	if err != nil || process.version != lpa.V2 || process.eventID != "order" || process.eventType != sgp22.EventUnspecified {
		t.Fatalf("v2 discovery process: %+v, %v", process, err)
	}
}

func TestInvalidUsage(t *testing.T) {
	for _, args := range [][]string{
		{"--rsp-version", "auto"}, {"--rsp-version=bad", "--rsp-version=v3"},
		{"--rsp-version", "v3", "--json"}, {"--rsp-version", "v3", "--yes=false"},
		{"--rsp-version", "auto", "profile", "list"}, {"--rsp-version=", "profile", "list"},
		{"--device", "/dev/cdc-wdm0"}, {"unknown", "command"}, {"profile", "list", "extra"},
		{"--slot", "0", "card", "info"}, {"--device=", "profile", "list"}, {"--driver", "at", "profile", "list"},
		{"profile", "show", "12345"}, {"profile", "enable", "894447650000122415a"},
		{"--json", "profile", "list"}, {"profile", "list", "--json"},
		{"profile", "show", "8944476500001224158", "--json"},
		{"--identity", "12345678", "discovery", "list", "--json"},
		{"--identity", "12345678", "discovery", "list", "root.example", "--json"},
	} {
		if _, err := Parse(args); err == nil {
			t.Errorf("Parse(%q) succeeded", args)
		}
	}
	if _, err := Parse([]string{"--help"}); !errors.Is(err, flag.ErrHelp) {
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
		{[]string{"--activation-code", "1$dp.example$TOKEN"}, "LPA:1$dp.example$TOKEN", ""},
	} {
		c, err := Parse(append(base, tc.args...))
		if err != nil {
			t.Fatalf("Parse(%q): %v", tc.args, err)
		}
		var encoded []byte
		if c.activationCode != nil {
			encoded, err = c.activationCode.MarshalText()
		}
		if err != nil || string(encoded) != tc.wantCode || c.confirmationCode != tc.wantConfirmation {
			t.Errorf("Parse(%q) got activation %q, confirmation %q, err %v", tc.args, encoded, c.confirmationCode, err)
		}
	}
	for _, args := range [][]string{
		nil, {"--activation-code", "TOKEN"}, {"--activation-code", "LPA:invalid"},
		{"--smdp", "https://dp.example"}, {"--smdp", "dp.example", "--activation-code", full},
		{"--smdp", "dp.example", "extra"}, {"--confirmation-code", "0012"},
	} {
		if _, err := Parse(append(base, args...)); err == nil {
			t.Errorf("Parse(%q) succeeded", args)
		}
	}
}

func TestRPMDefaultArguments(t *testing.T) {
	base := []string{"--rsp-version", "v3", "--identity", "12345678", "rpm", "run", "--default"}
	if c, err := Parse(base); err != nil || c.activationCode != nil {
		t.Fatalf("RPM default selection: %+v, %v", c, err)
	}
	for _, extra := range [][]string{{"--activation-code", "TOKEN"}, {"--smdp", "dp.example"}, {"--confirmation-code", "1234"}} {
		if _, err := Parse(append(base, extra...)); err == nil {
			t.Errorf("accepted incompatible flags %v", extra)
		}
	}
}

func TestProfileUpdateRequiresICCIDAndDevice(t *testing.T) {
	id := "8944476500001224158"
	c, err := Parse([]string{"--rsp-version", "v3", "--identity", "12345678", "profile", "update", id})
	if err != nil || c.iccid != id || c.info.TAC != "12345678" {
		t.Fatalf("command = %+v, error=%v", c, err)
	}
	for _, args := range [][]string{{"--rsp-version", "v3", "profile", "update", id}, {"--rsp-version", "v3", "--identity", "12345678", "profile", "update", "invalid"}} {
		if _, err := Parse(args); err == nil {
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
		if _, err := Parse(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	c, err := Parse([]string{"--test-mode", "card", "reset", "--test-profiles"})
	if err != nil || !c.reset.DeleteFieldLoadedTestProfiles {
		t.Fatalf("test profile reset: %+v, %v", c, err)
	}
	c, err = Parse([]string{"--test-mode", "--identity", "12345678", "profile", "download", "--default"})
	if err != nil || !c.info.TestMode {
		t.Fatalf("test mode in device info: %+v, %v", c.info, err)
	}
}
