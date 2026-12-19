package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"time"

	"github.com/damonto/euicc-go/driver/qcom"
	"github.com/damonto/euicc-go/lpa"
	sgp22 "github.com/damonto/euicc-go/v2"
)

func main() {
	operation := flag.String("operation", "info", "example to run: info, download, list-notifications, enable-profile, disable-profile, send-notification, discovery")

	flag.Parse()

	slog.SetLogLoggerLevel(slog.LevelDebug)
	if err := run(*operation); err != nil {
		fmt.Fprintf(os.Stderr, "euicc example: %v\n", err)
		os.Exit(1)
	}
}

func run(operation string) (err error) {
	operations := map[string]func(*lpa.Client) error{
		"info": func(client *lpa.Client) error {
			if err := testEID(client); err != nil {
				return err
			}
			return testListProfiles(client)
		},
		"download":           testDownload,
		"list-notifications": testListNotifications,
		"enable-profile":     testEnableProfile,
		"disable-profile":    testDisableProfile,
		"send-notification":  (*lpa.Client).SendNotifications,
		"discovery":          testDiscovery,
	}
	runExample, ok := operations[operation]
	if !ok {
		return fmt.Errorf("unknown operation %q", operation)
	}

	// ch, err := mbim.New(mbim.WithProxy("/dev/cdc-wdm0"), mbim.WithSlot(1), mbim.WithTimeout(30*time.Second))
	// if err != nil {
	// 	return fmt.Errorf("open MBIM channel: %w", err)
	// }
	ch, err := qcom.NewQMI(qcom.WithProxy("/dev/cdc-wdm0"), qcom.WithSlot(1), qcom.WithTimeout(30*time.Second))
	// ch, err := qcom.NewQRTR(qcom.WithSlot(1))
	if err != nil {
		return fmt.Errorf("open QMI channel: %w", err)
	}
	// ch, err := at.New("/dev/ttyUSB7")
	// if err != nil {
	// 	return fmt.Errorf("open AT channel: %w", err)
	// }
	// ch := ccid.New()
	// reader, err := ch.ListReaders()
	// if err != nil {
	// 	return fmt.Errorf("list CCID readers: %w", err)
	// }
	// if len(reader) == 0 {
	// 	return errors.New("no CCID readers found")
	// }
	// fmt.Printf("Using reader: %s\n", reader[0])
	// if err := ch.SetReader(reader[0]); err != nil {
	// 	return fmt.Errorf("select CCID reader: %w", err)
	// }

	client, err := lpa.New(&lpa.Options{
		Channel: ch,
	})
	if err != nil {
		return fmt.Errorf("create LPA client: %w", err)
	}
	defer func() {
		err = errors.Join(err, client.Close())
	}()

	return runExample(client)
}

func testEID(client *lpa.Client) error {
	eid, err := client.EID()
	if err != nil {
		return fmt.Errorf("read EID: %w", err)
	}
	fmt.Printf("EID: %X\n", eid)
	return nil
}

func testDownload(client *lpa.Client) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	installResult, err := client.DownloadProfile(ctx, &lpa.ActivationCode{
		SMDP:       &url.URL{Scheme: "https", Host: "smdp.io"},
		MatchingID: "QR-G-5C-1LS-1W1Z9P7",
	}, &lpa.DownloadOptions{
		Device: lpa.DeviceInfo{IMEI: "356938035643809"},
		OnProgress: func(stage lpa.DownloadStage) {
			fmt.Println(stage)
		},
		Confirm: func(ctx context.Context, metadata *sgp22.ProfileInfo, strong bool) error {
			if strong {
				fmt.Println("This profile requires approval through a trusted device prompt.")
				return lpa.ErrPostponed
			}
			fmt.Printf("Install %s from %s? Type yes to install: ", metadata.ProfileName, metadata.ServiceProviderName)
			answer, err := readAnswer(ctx)
			if err != nil || answer != "yes" {
				return lpa.ErrPostponed
			}
			return nil
		},
		GetConfirmationCode: func(ctx context.Context) (string, error) {
			fmt.Print("Operator confirmation code: ")
			return readAnswer(ctx)
		},
	})
	if errors.Is(err, lpa.ErrNotificationPending) {
		fmt.Println("Installation notification pending. Retry delivery using SendNotifications.")
	}
	if installResult != nil && (err == nil || errors.Is(err, lpa.ErrNotificationPending)) && installResult.Valid() == nil {
		fmt.Println("Installed profile", installResult.ISDPAID(), installResult.Notification)
	}
	if err != nil {
		return fmt.Errorf("download profile: %w", err)
	}
	return nil
}

// This example exits after a single operation, including a prompt timeout.
func readAnswer(ctx context.Context) (string, error) {
	type answer struct {
		text string
		err  error
	}
	input := make(chan answer, 1)
	go func() {
		var a answer
		_, a.err = fmt.Scanln(&a.text)
		input <- a
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case a := <-input:
		return a.text, a.err
	}
}

func testListProfiles(client *lpa.Client) error {
	profiles, err := client.ListProfile(sgp22.ProfileClassOperational, nil)
	if err != nil {
		return fmt.Errorf("list profiles: %w", err)
	}
	for _, profile := range profiles {
		fmt.Printf("%s (%s): %s\n", profile.ProfileName, profile.ICCID, profile.ProfileState)
	}
	return nil
}

func testListNotifications(client *lpa.Client) error {
	notifications, err := client.ListNotification()
	if err != nil {
		return fmt.Errorf("list notifications: %w", err)
	}
	for _, notification := range notifications {
		fmt.Printf("Sequence: %d, ICCID: %s, Operation: %d\n",
			notification.SequenceNumber, notification.ICCID, notification.ProfileManagementOperation)
	}
	return nil
}

func testEnableProfile(client *lpa.Client) error {
	id, err := sgp22.NewICCID("8944476500001224158")
	if err != nil {
		return fmt.Errorf("parse ICCID: %w", err)
	}
	if err := client.EnableProfile(id, true); err != nil {
		return fmt.Errorf("enable profile: %w", err)
	}
	fmt.Println("Profile enabled successfully")
	return nil
}

func testDisableProfile(client *lpa.Client) error {
	id, err := sgp22.NewICCID("8944476500001224158")
	if err != nil {
		return fmt.Errorf("parse ICCID: %w", err)
	}
	if err := client.DisableProfile(id, true); err != nil {
		return fmt.Errorf("disable profile: %w", err)
	}
	fmt.Println("Profile disabled successfully")
	return nil
}

func testDiscovery(client *lpa.Client) error {
	addresses := []url.URL{
		{Scheme: "https", Host: "lpa.ds.gsma.com"},
		{Scheme: "https", Host: "lpa.live.esimdiscovery.com"},
	}
	device := lpa.DeviceInfo{IMEI: "356938035643809"}
	var errs []error
	for _, address := range addresses {
		fmt.Printf("Discovering profiles at %s...\n", address.Host)
		entries, err := client.Discovery(context.Background(), &address, device, "")
		if err != nil {
			errs = append(errs, fmt.Errorf("discover profiles at %s: %w", address.Host, err))
			continue
		}
		for _, entry := range entries {
			fmt.Printf("Discovered profile: %s, URL: %s\n", entry.EventID, entry.Address)
		}
	}
	return errors.Join(errs...)
}
