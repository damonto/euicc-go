package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/damonto/euicc-go/driver"
	"github.com/damonto/euicc-go/driver/ccid"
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
	Slot int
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
	if d.Device == "" {
		return Target{}, errors.New("device name or path is required")
	}
	switch d.Driver {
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
		return Target{}, fmt.Errorf("unknown driver %q", d.Driver)
	}
	return Target{Device: d, Slot: slot}, nil
}

func (Hardware) Open(target Target) (Session, error) {
	target, err := target.Device.Target(target.Slot)
	if err != nil {
		return nil, err
	}
	var ch driver.SmartCardChannel
	if target.Driver == "ccid" {
		ch = ccid.NewWithReader(target.Device.Device)
	} else {
		ch, err = qcom.NewQMI(qcom.WithAutoDetect(target.Device.Device), qcom.WithSlot(uint8(target.Slot)))
		if err != nil {
			return nil, err
		}
	}
	client, err := lpa.New(&lpa.Options{Channel: ch})
	if err != nil {
		return nil, fmt.Errorf("open %s device %q: %w", target.Driver, target.Device.Device, err)
	}
	return &cardSession{client: client}, nil
}
