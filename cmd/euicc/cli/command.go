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
	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

const help = `Usage:
  euicc [--rsp-version v2|v3]                   Open the terminal UI
  euicc device list
  euicc [options] card info
  euicc [options] card set-default [--ci-key-id HEX] HOST
  euicc [options] card clear-default
  euicc [options] card reset [--operational] [--test-profiles] [--default-address]
  euicc [options] profile list
  euicc [options] profile show ICCID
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
  euicc [options] notification list
  euicc [options] notification send
  euicc [options] discovery list [HOST]
  euicc [options] discovery process HOST EVENT_ID [SOURCE_OID EVENT_TYPE]

Subcommands write JSON results to stdout.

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
  -h, --help           Show this help
`

type commandName string

const (
	cmdDeviceList       commandName = "device list"
	cmdCardInfo         commandName = "card info"
	cmdCardSetDefault   commandName = "card set-default"
	cmdCardClearDefault commandName = "card clear-default"
	cmdCardReset        commandName = "card reset"
	cmdProfileList      commandName = "profile list"
	cmdProfileShow      commandName = "profile show"
	cmdProfileEnable    commandName = "profile enable"
	cmdProfileDisable   commandName = "profile disable"
	cmdProfileUpdate    commandName = "profile update"
	cmdProfileTransfer  commandName = "profile transfer"
	cmdProfileRecover   commandName = "profile recover"
	cmdProfileRename    commandName = "profile rename"
	cmdProfileDelete    commandName = "profile delete"
	cmdProfileDownload  commandName = "profile download"
	cmdRpmRun           commandName = "rpm run"
	cmdNotificationList commandName = "notification list"
	cmdNotificationSend commandName = "notification send"
	cmdDiscoveryList    commandName = "discovery list"
	cmdDiscoveryProcess commandName = "discovery process"
)

// Command describes a validated invocation of the terminal or one subcommand.
type Command struct {
	name                         commandName
	version                      lpa.Version
	driver                       app.Driver
	device, testCI               string
	slot, port                   int
	mep                          iso7816.MEPMode
	iccid                        string
	transferIDs                  []string
	targetEID, targetTAC         string
	nickname                     string
	allowedCI                    []byte
	reset                        sgp22.EuiccMemoryResetRequest
	yes                          bool
	info                         lpa.DeviceInfo
	server, eventID, eventSource string
	eventType                    sgp22.EventType
	activationCode               *lpa.ActivationCode
	confirmationCode             string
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
	driver := flags.String("driver", "", "driver")
	flags.StringVar(&c.device, "device", "", "device")
	flags.IntVar(&c.port, "port", -1, "eSIM profile port")
	flags.Func("mep", "eSIM MEP mode", func(value string) error {
		mode, err := iso7816.ParseMEPMode(value)
		if err != nil || mode == iso7816.SEP {
			return errors.New("expected a1, a2 or b")
		}
		c.mep = mode
		return nil
	})
	flags.IntVar(&c.slot, "slot", 0, "slot")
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
	c.driver = app.Driver(*driver)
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
	c.name = commandName(args[0] + " " + args[1])
	params := args[2:]
	var arity int
	switch c.name {
	case cmdCardInfo, cmdDeviceList, cmdProfileList, cmdNotificationList, cmdNotificationSend, cmdCardClearDefault:
	case cmdProfileShow, cmdProfileEnable, cmdProfileDisable, cmdProfileDelete, cmdProfileRecover, cmdProfileUpdate:
		arity = 1
	case cmdProfileTransfer:
		fs := flag.NewFlagSet(string(c.name), flag.ContinueOnError)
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
	case cmdRpmRun, cmdProfileDownload:
		if err := c.parseDownload(params); err != nil {
			return c, err
		}
		params = nil
	case cmdCardReset:
		fs := flag.NewFlagSet(string(c.name), flag.ContinueOnError)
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
	case cmdCardSetDefault:
		fs := flag.NewFlagSet(string(c.name), flag.ContinueOnError)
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
	case cmdDiscoveryList:
		if len(params) > 0 {
			if strings.HasPrefix(params[0], "-") {
				return c, fmt.Errorf("unexpected option %q", params[0])
			}
			c.server = params[0]
			arity = 1
		}
	case cmdDiscoveryProcess:
		arity = 2
		if c.version == lpa.V3 {
			arity = 4
		} else if len(params) == 4 {
			return c, errUseV3
		}
	case cmdProfileRename:
		arity = 2
	default:
		return c, fmt.Errorf("unknown command %q", c.name)
	}

	if len(params) != arity {
		return c, fmt.Errorf("%s expects %d positional arguments", c.name, arity)
	}
	if c.driver != "" && !c.driver.Valid() {
		return c, fmt.Errorf("unknown driver %q", c.driver)
	}
	if c.name == cmdDeviceList && (c.device != "" || c.driver != "" || c.slot != 0 || c.mep != iso7816.SEP || c.port != -1) {
		return c, errors.New("device list does not take device selection options")
	}
	switch c.name {
	case cmdRpmRun, cmdProfileUpdate, cmdProfileTransfer, cmdProfileRecover:
		if c.version != lpa.V3 {
			return c, errUseV3
		}
		fallthrough
	case cmdProfileDownload, cmdDiscoveryList, cmdDiscoveryProcess:
		var err error
		c.info, err = app.ParseDeviceInfo(*identity, c.version)
		if err != nil {
			return c, fmt.Errorf("--identity: %w", err)
		}
		c.info.TestMode = *testMode
		switch *formFactor {
		case "", "removable":
		case "fixed":
			c.info.Capabilities.V3.FormFactor = sgp22.FormFactorFixed
		default:
			return c, errors.New("--form-factor must be removable or fixed")
		}
		if c.mep != iso7816.SEP && *formFactor != "" && c.info.Capabilities.V3.FormFactor == sgp22.FormFactorRemovable {
			return c, errors.New("MEP requires a non-removable eUICC")
		}
	default:
		if c.testCI != "" && c.name != cmdNotificationSend {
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
	if c.yes && c.name != cmdProfileEnable && c.name != cmdProfileDisable && c.name != cmdProfileDownload && c.name != cmdDiscoveryProcess {
		return c, errors.New("--yes applies to ordinary consent only")
	}
	if c.name == cmdDiscoveryProcess {
		c.server, c.eventID = params[0], params[1]
		if c.server == "" || c.eventID == "" {
			return c, errors.New("provide the discovery event host and event ID")
		}
		if c.version == lpa.V3 {
			c.eventSource = params[2]
			if _, err := x509.ParseOID(c.eventSource); err != nil {
				return c, fmt.Errorf("discovery source: %w", err)
			}
			switch params[3] {
			case "1":
				c.eventType = sgp22.EventDownload
			case "2":
				c.eventType = sgp22.EventRPM
			default:
				return c, errors.New("event type must be 1 (download) or 2 (RPM)")
			}
		}
	}
	switch c.name {
	case cmdProfileShow, cmdProfileEnable, cmdProfileDisable, cmdProfileDelete, cmdProfileRecover, cmdProfileUpdate, cmdProfileRename:
		c.iccid = params[0]
		if (len(c.iccid) != 19 && len(c.iccid) != 20) || strings.Trim(c.iccid, "0123456789") != "" {
			return c, errors.New("provide the full 19- or 20-digit ICCID")
		}
	}
	if c.name == cmdProfileRename {
		c.nickname = params[1]
	}
	return c, nil
}

func (c *Command) parseDownload(args []string) error {
	flags := flag.NewFlagSet(string(c.name), flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	useDefault := flags.Bool("default", false, "use the default SM-DP+ configured on the card")
	host := flags.String("smdp", "", "SM-DP+ hostname")
	code := flags.String("activation-code", "", "matching ID or full activation code")
	if c.name == cmdProfileDownload {
		flags.StringVar(&c.confirmationCode, "confirmation-code", "", "operator confirmation code")
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("%s expects named options only", c.name)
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
		c.activationCode = &ac
		return nil
	}
	if *host == "" {
		return errors.New("provide --smdp HOST or a full --activation-code")
	}
	ac.SMDP = &url.URL{Scheme: "https", Host: *host}
	ac.MatchingID = *code
	if _, err := ac.MarshalText(); err != nil {
		return err
	}
	c.activationCode = &ac
	return nil
}
