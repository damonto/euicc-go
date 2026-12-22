package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
)

const help = `Usage:
  euicc                                         Open the terminal UI
  euicc device list [--json]
  euicc [options] card info [--json]
  euicc [options] profile list [--json]
  euicc [options] profile show ICCID [--json]
  euicc [options] profile enable ICCID
  euicc [options] profile disable ICCID
  euicc [options] profile rename ICCID NICKNAME
  euicc [options] profile delete ICCID
  euicc [options] profile download --smdp HOST [--activation-code MATCHING_ID] [--confirmation-code CODE]
  euicc [options] profile download --activation-code FULL_LPA_CODE [--confirmation-code CODE]
  euicc [options] notification list [--json]
  euicc [options] notification send
  euicc [options] discovery list [HOST] [--json]
  euicc [options] discovery process HOST EVENT_ID

Options:
  --device DEVICE      PC/SC reader name or QMI control port path
  --driver DRIVER      ccid or qmi
  --slot NUMBER        QMI physical slot (default 1)
  --identity TAC|IMEI  Required device identity for download and discovery
  --yes                Confirm profile deletion or ordinary installation consent
  --json               Write query results as JSON
  -h, --help           Show this help
`

type command struct {
	name                             string
	driver, device                   string
	slot                             int
	json                             bool
	iccid                            string
	nickname                         string
	yes                              bool
	info                             lpa.DeviceInfo
	server, eventID                  string
	activationCode, confirmationCode string
}

func parse(args []string) (command, error) {
	var c command
	flags := flag.NewFlagSet("euicc", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&c.driver, "driver", "", "driver")
	flags.StringVar(&c.device, "device", "", "device")
	flags.IntVar(&c.slot, "slot", 0, "slot")
	flags.BoolVar(&c.json, "json", false, "json")
	identity := flags.String("identity", "", "device TAC or IMEI")
	flags.BoolVar(&c.yes, "yes", false, "confirm")
	if err := flags.Parse(args); err != nil {
		return c, err
	}
	var optionErr error
	flags.Visit(func(f *flag.Flag) {
		if (f.Name == "driver" || f.Name == "device") && f.Value.String() == "" {
			optionErr = fmt.Errorf("--%s requires a value", f.Name)
		}
		if f.Name == "slot" && c.slot <= 0 {
			optionErr = errors.New("--slot must be positive")
		}
	})
	if optionErr != nil {
		return c, optionErr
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
	case "profile enable", "profile disable", "profile delete":
		arity = 1
	case "profile download":
		if err := c.parseDownload(params); err != nil {
			return c, err
		}
		params = nil
	case "notification send":
	case "discovery process", "profile rename":
		arity = 2
	default:
		return c, fmt.Errorf("unknown command %q", c.name)
	}

	if query && len(params) != 0 && params[len(params)-1] == "--json" {
		c.json = true
		params = params[:len(params)-1]
	}
	if c.name == "discovery list" {
		c.server = app.DefaultDiscoveryServer
		if len(params) == 1 {
			c.server = params[0]
			arity = 1
		}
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
	if c.name == "device list" && (c.device != "" || c.driver != "" || c.slot != 0) {
		return c, errors.New("device list does not take device selection options")
	}
	switch c.name {
	case "discovery list", "discovery process", "profile download":
		var err error
		c.info, err = app.ParseDeviceInfo(*identity)
		if err != nil {
			return c, fmt.Errorf("--identity: %w", err)
		}
	default:
		if *identity != "" {
			return c, errors.New("--identity applies to discovery and download only")
		}
	}
	if c.yes && c.name != "profile delete" && c.name != "profile download" && c.name != "discovery process" {
		return c, errors.New("--yes applies to profile deletion and installation only")
	}
	if c.name == "discovery process" {
		c.server, c.eventID = params[0], params[1]
		if c.server == "" || c.eventID == "" {
			return c, errors.New("provide the discovery event host and event ID")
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

func (c *command) parseDownload(args []string) error {
	flags := flag.NewFlagSet("profile download", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	host := flags.String("smdp", "", "SM-DP+ hostname")
	code := flags.String("activation-code", "", "matching ID or full activation code")
	flags.StringVar(&c.confirmationCode, "confirmation-code", "", "operator confirmation code")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return errors.New("profile download expects named options only")
	}
	var ac lpa.ActivationCode
	if strings.HasPrefix(*code, "LPA:") || strings.HasPrefix(*code, "1$") {
		if *host != "" {
			return errors.New("a full activation code already specifies the SM-DP+ host")
		}
		if err := ac.UnmarshalText([]byte(*code)); err != nil {
			return errors.New("invalid full activation code")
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
