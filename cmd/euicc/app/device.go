package app

import (
	"cmp"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/damonto/euicc-go/driver"
	"github.com/damonto/euicc-go/driver/ccid"
	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/driver/qcom"
	"github.com/damonto/euicc-go/lpa"
	wwanccid "github.com/damonto/wwan-go/ccid"
	"github.com/damonto/wwan-go/modem"
)

type Device struct {
	Driver string `json:"driver"`
	Device string `json:"device"`
	Name   string `json:"name,omitempty"`
}

func (d Device) DisplayName() string {
	return cmp.Or(d.Name, d.Device)
}

type Target struct {
	Device
	Slot    int
	MEP     iso7816.MEPMode
	Port    *uint8
	Version lpa.Version
	RootCAs *x509.CertPool
}

// WithPort configures the terminal's requested MEP mode and profile port.
// A2 always lets the card choose the target port.
func (t Target) WithPort(mode string, port int) (Target, error) {
	if mode == "" && port == -1 {
		return t, nil
	}
	if t.Driver != "ccid" {
		return Target{}, fmt.Errorf("%w: MEP requires PC/SC transport", iso7816.ErrPortUnavailable)
	}
	switch mode {
	case "a1":
		t.MEP = iso7816.MEPA1
	case "a2":
		t.MEP = iso7816.MEPA2
	case "b":
		t.MEP = iso7816.MEPB
	default:
		return Target{}, fmt.Errorf("%w: select --mep a1, a2 or b", iso7816.ErrPortUnavailable)
	}
	if port < -1 || port > 31 || (t.MEP == iso7816.MEPA1 && port == 0) || (t.MEP == iso7816.MEPA2 && port != -1) {
		return Target{}, fmt.Errorf("%w: invalid profile port for MEP-%s", iso7816.ErrPortUnavailable, mode)
	}
	if port >= 0 {
		t.Port = new(uint8(port))
	}
	return t, nil
}

type Backend interface {
	PreviewProfiles(context.Context, Target) ([]ActiveProfile, error)
	Discover(context.Context) ([]Device, error)
	Open(Target) (Session, error)
}

type Hardware struct{}

func (Hardware) Discover(ctx context.Context) ([]Device, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	readerCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	readers, readerErr := wwanccid.ListReaders(readerCtx)
	cancel()
	if readerErr != nil {
		readerErr = fmt.Errorf("list CCID readers: %w", readerErr)
	}
	modems, modemErr := modem.Discover(ctx)
	devices := make([]Device, 0, len(readers)+len(modems))
	for _, name := range readers {
		devices = append(devices, Device{Driver: "ccid", Device: name, Name: name})
	}
	for _, m := range modems {
		name := modemName(m)
		for _, port := range m.Ports {
			if port.Protocol() == modem.ProtocolQMI && port.Path != "" {
				devices = append(devices, Device{Driver: "qmi", Device: port.Path, Name: name})
			}
		}
	}
	slices.SortFunc(devices, func(a, b Device) int {
		return cmp.Or(cmp.Compare(a.Driver, b.Driver), cmp.Compare(a.Device, b.Device))
	})
	if modemErr != nil {
		modemErr = fmt.Errorf("discover QMI ports: %w", modemErr)
	}
	devices = slices.CompactFunc(devices, func(a, b Device) bool {
		return a.Driver == b.Driver && a.Device == b.Device
	})
	return devices, errors.Join(readerErr, modemErr)
}

// USB product descriptors are available during discovery, before opening a port.
func modemName(m modem.Device) string {
	if m.Bus != modem.BusUSB || m.PhysicalPath == "" {
		return ""
	}
	product, err := os.ReadFile(filepath.Join(m.PhysicalPath, "product"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(product))
}

// Resolve accepts a complete explicit target even when discovery is unavailable.
// Slot zero selects the driver's default.
func Resolve(devices []Device, discoveryErr error, driver, device string, slot int) (Target, error) {
	if driver != "" && driver != "qmi" && driver != "ccid" {
		return Target{}, fmt.Errorf("unknown driver %q", driver)
	}
	if driver != "" && device != "" {
		return Device{Driver: driver, Device: device}.Target(slot)
	}
	if discoveryErr != nil {
		return Target{}, fmt.Errorf("device list is incomplete, specify --driver and --device: %w", discoveryErr)
	}
	var matches []Device
	for _, entry := range devices {
		if (driver == "" || entry.Driver == driver) && (device == "" || entry.Device == device) {
			matches = append(matches, entry)
		}
	}
	switch len(matches) {
	case 0:
		return Target{}, errors.New("no matching device, use device list or specify --driver and --device")
	case 1:
		return matches[0].Target(slot)
	default:
		return Target{}, errors.New("multiple devices match, specify --driver and --device")
	}
}

// Target validates the slot and applies the driver's default when slot is zero.
func (d Device) Target(slot int) (Target, error) {
	return Target{Device: d}.WithSlot(slot)
}

// WithSlot keeps the connection settings when selecting a physical slot.
func (t Target) WithSlot(slot int) (Target, error) {
	if t.Device.Device == "" {
		return Target{}, errors.New("device name or path is required")
	}
	switch t.Driver {
	case "ccid":
		if slot != 0 {
			return Target{}, errors.New("--slot applies to QMI devices only")
		}
	case "qmi":
		if slot == 0 {
			slot = 1
		}
		if slot < 1 || slot > 5 {
			return Target{}, errors.New("QMI slot must be between 1 and 5")
		}
	default:
		return Target{}, fmt.Errorf("unknown driver %q", t.Driver)
	}
	t.Slot = slot
	return t, nil
}

func (Hardware) Open(target Target) (Session, error) {
	target, err := target.WithSlot(target.Slot)
	if err != nil {
		return nil, err
	}
	var ch driver.SmartCardChannel
	if target.Driver == "ccid" {
		options := []iso7816.Option{iso7816.WithMEP(iso7816.SEP, 0, 0)}
		if target.MEP != iso7816.SEP {
			var commandPort byte
			if target.MEP == iso7816.MEPB && target.Port != nil {
				commandPort = *target.Port
			}
			options = append(options, iso7816.WithMEP(target.MEP, 31, commandPort))
		}
		ch = ccid.NewWithReader(target.Device.Device, options...)
	} else {
		ch, err = qcom.NewQMI(qcom.WithAutoDetect(target.Device.Device), qcom.WithSlot(uint8(target.Slot)))
		if err != nil {
			return nil, err
		}
	}
	client, err := lpa.New(&lpa.Options{Channel: ch, Version: target.Version, RootCAs: target.RootCAs})
	if err != nil {
		return nil, fmt.Errorf("open %s device %q: %w", target.Driver, target.Device.Device, err)
	}
	return &cardSession{client: client, target: target}, nil
}
