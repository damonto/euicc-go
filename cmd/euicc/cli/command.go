package cli

import (
	"crypto/x509"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

const help = `Usage:
  euicc [--rsp-version v2|v3]                   Open the terminal UI
  euicc device list [--json]
  euicc [options] card info [--json]
  euicc [options] card set-default [--ci-key-id HEX] HOST
  euicc [options] card clear-default
  euicc [options] card reset [--operational] [--test-profiles] [--default-address]
  euicc [options] profile list [--json]
  euicc [options] profile show ICCID [--json]
  euicc [options] profile enable ICCID
  euicc [options] profile disable ICCID
  euicc [options] profile update ICCID
  euicc [options] rpm run (--default | --activation-code FULL_LPA_CODE)
  euicc [options] profile transfer [--target-eid EID] [--target-tac TAC] ICCID [ICCID ...]
  euicc [options] profile recover ICCID
  euicc [options] profile rename ICCID NICKNAME
  euicc [options] profile delete ICCID
  euicc [options] profile download --default [--confirmation-code CODE]
  euicc [options] profile download --smdp HOST [--activation-code MATCHING_ID] [--confirmation-code CODE]
  euicc [options] profile download --activation-code FULL_LPA_CODE [--confirmation-code CODE]
  euicc [options] notification list [--json]
  euicc [options] notification send
  euicc [options] discovery list [HOST] [--json]
  euicc [options] discovery process HOST EVENT_ID [SOURCE_OID EVENT_TYPE]

Options:
  --device DEVICE      PC/SC reader name or QMI control port path
  --driver DRIVER      ccid or qmi
  --mep MODE           PC/SC MEP mode (a1, a2 or b)
  --port NUMBER        Profile port for MEP-A1 or MEP-B
  --slot NUMBER        QMI physical slot (default 1)
  --rsp-version VER    RSP authentication version (v2 by default, or v3)
                       Use v3 for signed discovery, RPM, transfer and recovery
  --form-factor TYPE   removable or fixed (MEP uses fixed)
  --identity TAC|IMEI  Device identity for authenticated RSP operations
  --test-ci FILE       Use the specified SGP.26 test CI certificate (DER or PEM) for RSP TLS
  --test-mode          Indicate Device Test Mode for v3 authentication or test profile reset
  --yes                Confirm an ordinary install, enable or disable request
  --json               Write query results as JSON
  -h, --help           Show this help
`

// Command describes a validated invocation of the terminal or one subcommand.
type Command struct {
	name                             string
	version                          lpa.Version
	driver, device, testCI           string
	slot, port                       int
	mep                              string
	json                             bool
	iccid                            string
	transferIDs                      []string
	targetEID, targetTAC             string
	nickname                         string
	allowedCI                        []byte
	reset                            sgp22.EuiccMemoryResetRequest
	yes                              bool
	info                             lpa.DeviceInfo
	server, eventID, eventSource     string
	eventType                        int
	activationCode, confirmationCode string
}

var errUseV3 = fmt.Errorf("%w, pass --rsp-version v3 before the command", lpa.ErrV3Required)

// InteractiveVersion reports whether to open the TUI and which version to use.
func (c Command) InteractiveVersion() (lpa.Version, bool) {
	return c.version, c.name == ""
}

// Parse accepts either a CLI subcommand or just the optional TUI version.
func Parse(args []string) (Command, error) {
	var c Command
	flags := flag.NewFlagSet("euicc", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&c.driver, "driver", "", "driver")
	flags.StringVar(&c.device, "device", "", "device")
	flags.IntVar(&c.port, "port", -1, "eSIM profile port")
	flags.StringVar(&c.mep, "mep", "", "eSIM MEP mode")
	flags.IntVar(&c.slot, "slot", 0, "slot")
	flags.BoolVar(&c.json, "json", false, "json")
	flags.Func("rsp-version", "RSP authentication version", func(value string) error {
		switch value {
		case "v2":
			c.version = lpa.V2
		case "v3":
			c.version = lpa.V3
		default:
			return errors.New("expected v2 or v3")
		}
		return nil
	})
	formFactor := flags.String("form-factor", "", "eUICC form factor")
	identity := flags.String("identity", "", "device TAC or IMEI")
	flags.StringVar(&c.testCI, "test-ci", "", "SGP.26 test CI certificate file")
	testMode := flags.Bool("test-mode", false, "device is operating in Device Test Mode")
	flags.BoolVar(&c.yes, "yes", false, "confirm")
	if err := flags.Parse(args); err != nil {
		return c, err
	}
	interactive := len(args) == 0
	var optionErr error
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "rsp-version":
			interactive = flags.NArg() == 0 && flags.NFlag() == 1
		case "driver", "device", "test-ci":
			if f.Value.String() == "" {
				optionErr = fmt.Errorf("--%s requires a value", f.Name)
			}
		case "port":
			if c.port < 0 || c.port > 31 {
				optionErr = errors.New("--port must be 0 to 31")
			}
		case "slot":
			if c.slot <= 0 {
				optionErr = errors.New("--slot must be positive")
			}
		}
	})
	if optionErr != nil {
		return c, optionErr
	}
	if interactive {
		return c, nil
	}
	args = flags.Args()
	if len(args) < 2 {
		return c, errors.New("a command is required")
	}
	c.name = args[0] + " " + args[1]
	params := args[2:]
	var arity int
	var query bool
	switch c.name {
	case "card info", "device list", "profile list", "notification list", "discovery list":
		query = true
	case "profile show":
		query, arity = true, 1
	case "profile enable", "profile disable", "profile delete", "profile recover", "profile update":
		arity = 1
	case "profile transfer":
		fs := flag.NewFlagSet("profile transfer", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.StringVar(&c.targetEID, "target-eid", "", "destination EID")
		fs.StringVar(&c.targetTAC, "target-tac", "", "destination TAC")
		if err := fs.Parse(params); err != nil {
			return c, err
		}
		c.transferIDs = fs.Args()
		if len(c.transferIDs) == 0 {
			return c, errors.New("provide at least one source ICCID")
		}
		seen := map[string]bool{}
		for _, id := range c.transferIDs {
			if (len(id) != 19 && len(id) != 20) || strings.Trim(id, "0123456789") != "" || seen[id] {
				return c, errors.New("provide distinct 19- or 20-digit ICCIDs")
			}
			seen[id] = true
		}
		if c.targetEID != "" && (len(c.targetEID) != 32 || strings.Trim(c.targetEID, "0123456789") != "") {
			return c, errors.New("destination EID must be 32 digits")
		}
		if c.targetTAC != "" && (len(c.targetTAC) != 8 || strings.Trim(c.targetTAC, "0123456789") != "") {
			return c, errors.New("destination TAC must be 8 digits")
		}
		params = nil
	case "rpm run", "profile download":
		if err := c.parseDownload(params); err != nil {
			return c, err
		}
		params = nil
	case "card reset":
		fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.BoolVar(&c.reset.DeleteOperationalProfiles, "operational", false, "delete operational profiles")
		fs.BoolVar(&c.reset.DeleteFieldLoadedTestProfiles, "test-profiles", false, "delete field-loaded test profiles")
		fs.BoolVar(&c.reset.ResetDefaultSMDPAddress, "default-address", false, "restore default SM-DP+ address")
		if err := fs.Parse(params); err != nil {
			return c, err
		}
		if c.reset == (sgp22.EuiccMemoryResetRequest{}) {
			return c, errors.New("select at least one reset operation")
		}
		params = fs.Args()
	case "card set-default":
		fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		key := fs.String("ci-key-id", "", "allowed CI key identifier")
		if err := fs.Parse(params); err != nil {
			return c, err
		}
		if *key != "" {
			id, err := hex.DecodeString(*key)
			if err != nil || len(id) != 20 {
				return c, errors.New("--ci-key-id requires 40 hexadecimal digits")
			}
			c.allowedCI = id
		}
		if fs.NArg() != 1 || fs.Arg(0) == "" {
			return c, errors.New("provide the default SM-DP+ hostname")
		}
		c.server = fs.Arg(0)
		params = nil
	case "notification send", "card clear-default":
	case "discovery process":
		arity = 2
		if c.version == lpa.V3 {
			arity = 4
		} else if len(params) == 4 {
			return c, errUseV3
		}
	case "profile rename":
		arity = 2
	default:
		return c, fmt.Errorf("unknown command %q", c.name)
	}

	if query && len(params) != 0 && params[len(params)-1] == "--json" {
		c.json = true
		params = params[:len(params)-1]
	}
	if c.name == "discovery list" && len(params) == 1 {
		c.server = params[0]
		arity = 1
	}
	if c.json && !query {
		return c, errors.New("--json is supported for queries only")
	}
	if len(params) != arity {
		return c, fmt.Errorf("%s expects %d positional arguments", c.name, arity)
	}
	if c.driver != "" && c.driver != "qmi" && c.driver != "ccid" {
		return c, fmt.Errorf("unknown driver %q", c.driver)
	}
	if c.name == "device list" && (c.device != "" || c.driver != "" || c.slot != 0 || c.mep != "" || c.port != -1) {
		return c, errors.New("device list does not take device selection options")
	}
	switch c.name {
	case "rpm run", "profile update", "profile transfer", "profile recover":
		if c.version != lpa.V3 {
			return c, errUseV3
		}
		fallthrough
	case "profile download", "discovery list", "discovery process":
		var err error
		c.info, err = app.ParseDeviceInfo(*identity, c.version)
		if err != nil {
			return c, fmt.Errorf("--identity: %w", err)
		}
		c.info.TestMode = *testMode
		switch *formFactor {
		case "", "removable":
		case "fixed":
			c.info.Capabilities.V3.FormFactor = 1
		default:
			return c, errors.New("--form-factor must be removable or fixed")
		}
		if c.mep != "" && *formFactor == "removable" {
			return c, errors.New("MEP requires a non-removable eUICC")
		}
	default:
		if c.testCI != "" && c.name != "notification send" {
			return c, errors.New("--test-ci applies to RSP server operations only")
		}
		if c.reset.DeleteFieldLoadedTestProfiles && !*testMode {
			return c, errors.New("resetting field-loaded test profiles requires --test-mode")
		}
		if *testMode && !c.reset.DeleteFieldLoadedTestProfiles {
			return c, errors.New("--test-mode applies to RSP server operations and field-loaded test profile reset")
		}
		if *formFactor != "" {
			return c, errors.New("--form-factor applies to RSP server operations only")
		}
		if *identity != "" {
			return c, errors.New("--identity applies to RSP server operations only")
		}
	}
	if c.yes && c.name != "profile enable" && c.name != "profile disable" && c.name != "profile download" && c.name != "discovery process" {
		return c, errors.New("--yes applies to ordinary consent only")
	}
	if c.name == "discovery process" {
		c.server, c.eventID = params[0], params[1]
		if c.server == "" || c.eventID == "" {
			return c, errors.New("provide the discovery event host and event ID")
		}
		if c.version == lpa.V3 {
			c.eventSource = params[2]
			if _, err := x509.ParseOID(c.eventSource); err != nil {
				return c, fmt.Errorf("invalid discovery source OID: %w", err)
			}
			switch params[3] {
			case "1":
				c.eventType = 1
			case "2":
				c.eventType = 2
			default:
				return c, errors.New("event type must be 1 (download) or 2 (RPM)")
			}
		}
	}
	if strings.HasPrefix(c.name, "profile ") && arity > 0 {
		c.iccid = params[0]
		if (len(c.iccid) != 19 && len(c.iccid) != 20) || strings.Trim(c.iccid, "0123456789") != "" {
			return c, errors.New("provide the full 19- or 20-digit ICCID")
		}
	}
	if c.name == "profile rename" {
		c.nickname = params[1]
	}
	return c, nil
}

func (c *Command) parseDownload(args []string) error {
	flags := flag.NewFlagSet(c.name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	useDefault := flags.Bool("default", false, "use the default SM-DP+ configured on the card")
	host := flags.String("smdp", "", "SM-DP+ hostname")
	code := flags.String("activation-code", "", "matching ID or full activation code")
	if c.name == "profile download" {
		flags.StringVar(&c.confirmationCode, "confirmation-code", "", "operator confirmation code")
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return errors.New(c.name + " expects named options only")
	}
	if *useDefault {
		if *host != "" || *code != "" {
			return errors.New("--default selects the card’s configured SM-DP+ and takes no activation code")
		}
		return nil
	}
	var ac lpa.ActivationCode
	if strings.HasPrefix(*code, "LPA:") || strings.HasPrefix(*code, "1$") {
		if *host != "" {
			return errors.New("a full activation code already specifies the SM-DP+ host")
		}
		if err := ac.UnmarshalText([]byte(*code)); err != nil {
			return errors.New("invalid full activation code")
		}
		if ac.DeleteNotificationForDC != nil && c.version != lpa.V3 {
			return errUseV3
		}
		c.activationCode = *code
		return nil
	}
	if *host == "" {
		return errors.New("provide --smdp HOST or a full --activation-code")
	}
	ac.SMDP = &url.URL{Scheme: "https", Host: *host}
	ac.MatchingID = *code
	payload, err := ac.MarshalText()
	if err != nil {
		return err
	}
	c.activationCode = string(payload)
	return nil
}
