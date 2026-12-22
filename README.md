# eUICC Go

`euicc-go` is a Go library for managing eSIM profiles with the GSMA SGP.22 v2.x protocols.
Use the Local Profile Assistant (`lpa`) to read a card, download and manage profiles,
discover pending downloads through SM-DS, and deliver notifications to an SM-DP+.

## Terminal tool

The [euicc application](cmd/euicc/README.md) provides a terminal UI and a scriptable CLI for Linux PC/SC readers and QMI modems.
It has its own Go module. To install it from this checkout, run `(cd cmd/euicc && go install .)`.
Run `euicc` for the TUI or `euicc --help` for CLI commands.

## Quick start

You need Go 1.26.3 or later and access to an eUICC. This example uses a PC/SC reader
and prints the card's EID and installed profiles. Add the dependencies to your Go module.

```sh
go get github.com/damonto/euicc-go/lpa github.com/damonto/euicc-go/driver/ccid
```

Save this as `main.go` and run `go run . "your PC/SC reader name"`. To discover reader
names programmatically, call `ccid.New().ListReaders()`.

```go
package main

import (
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/damonto/euicc-go/driver/ccid"
	"github.com/damonto/euicc-go/lpa"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("pass the PC/SC reader name as the only argument")
	}
	if err := listProfiles(os.Args[1]); err != nil {
		log.Fatal(err)
	}
}

func listProfiles(reader string) (err error) {
	client, err := lpa.New(&lpa.Options{Channel: ccid.NewWithReader(reader)})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, client.Close()) }()

	eid, err := client.EID()
	if err != nil {
		return err
	}
	fmt.Printf("EID: %X\n", eid)

	profiles, err := client.ListProfile(nil, nil)
	if err != nil {
		return err
	}
	for _, p := range profiles {
		fmt.Printf("%s  %s  %s\n", p.ICCID, p.ProfileState, p.ProfileName)
	}
	return nil
}
```

## Connect a reader or modem

Pass the channel that matches your hardware to `lpa.Options.Channel`. PC/SC needs a
working reader stack. Modem drivers need access to the device and its UICC slot.

| Transport | Channel constructor |
| --- | --- |
| CCID / PC/SC | `ccid.NewWithReader(readerName)` |
| AT serial | `at.New("/dev/ttyUSB7")` |
| MBIM proxy | `mbim.New(mbim.WithProxy("/dev/cdc-wdm0"), mbim.WithSlot(1))` |
| Qualcomm QMI proxy | `qcom.NewQMI(qcom.WithProxy("/dev/cdc-wdm0"), qcom.WithSlot(1))` |
| Qualcomm QRTR | `qcom.NewQRTR(qcom.WithSlot(1))` |

Drivers live under `github.com/damonto/euicc-go/driver/`. MBIM, QMI, and QRTR use
one-based slot numbers and accept `WithTimeout` for modem operations. `lpa.New`
connects the channel and opens the logical channel. Serialize operations on each
card, including `Close`. The modem or terminal handles proactive commands and REFRESH.

## Read the card and manage profiles

| Task | LPA call |
| --- | --- |
| Read the RSP version and CI key identifiers in card preference order | `client.EUICCInfo1()` |
| Read firmware, memory and card capabilities | `client.EUICCInfo2()` |
| Read the eUICC challenge | `client.EUICCChallenge()` |
| Read configured server addresses or set the default SM-DP+ | `client.EUICCConfiguredAddresses()`, `client.SetDefaultDPAddress(host)` |
| List or filter installed profiles | `client.ListProfile(criterion, tags)` accepts `nil`, ICCID, ISD-P AID, or profile class |
| Get one profile's details | `client.ProfileDetails(iccid)` requests all 14 SGP.22 v2.5 profile-list fields |
| Enable, disable, or rename | `client.EnableProfile(id, refresh)`, `client.DisableProfile(id, refresh)`, `client.SetNickname(iccid, name)` |

Use `sgp22.NewICCID` to parse a printed ICCID. `ProfileDetails` returns
`sgp22.ErrICCIDNotFound` for an unmatched ICCID. Use `profile.HasField(sgp22.TagNickname)`
to distinguish an omitted nickname from an explicitly empty one. To count installed
profiles, count the entries returned by `ListProfile(nil, nil)`. SGP.22 sets the
installed-application count in the card resource block to zero. To check whether
the card reports capacity for an additional profile, read the card's `RSPAdditionalProfile` capability with
`info.RSPCapabilities.Has(sgp22.RSPAdditionalProfile)`.

Use `client.DeleteProfile(identifier)` to send ES10c.DeleteProfile with an ICCID or ISD-P AID. The application owns user interaction, disabling an active profile, and waiting for REFRESH.
For a memory reset, select the intended operations explicitly. For example,
`client.MemoryReset(sgp22.EuiccMemoryResetRequest{ResetDefaultSMDPAddress: true})`
resets only the default address.

## Download and discovery

Parse the manual or QR activation code with `lpa.ActivationCode.UnmarshalText`.
Supply the device's eight-digit TAC or full IMEI separately in `DownloadOptions.Device`.
The application can supply the operator code if the activation code or SM-DP+ requires it.

```go
var ac lpa.ActivationCode
if err := ac.UnmarshalText([]byte(activationCode)); err != nil {
	return nil, err
}
return client.DownloadProfile(ctx, &ac, &lpa.DownloadOptions{
	Device:              lpa.DeviceInfo{TAC: tac},
	GetConfirmationCode: readOperatorCode,
})
```

- `Confirm(ctx, profile, strong)` is optional. Omit it or return `nil` to continue. Applications can inspect the profile and the RAT consent flag and return `lpa.ErrRejected` or `lpa.ErrPostponed` to cancel the protocol session. The application sets its own interaction deadlines.
- `GetConfirmationCode(ctx)` supplies the operator credential only when required.
- `OnProgress` reports download stages. Query the root SM-DS with `client.Discovery(ctx, rootURL, device, "")`. Pass a selected entry from the returned slice to `client.ProcessEvent(ctx, *entries[i], opts)`. An SM-DS returns further entries, and an SM-DP+ returns the installation result.

### Installation results and notifications

A download can return **both a signed installation result and an error**.
`result.Valid()` reports the card's decision when `result != nil`. If
`errors.Is(err, lpa.ErrNotificationPending)`, call `client.SendNotifications()`
to drain the pending queue. During installation the client sends the signed result and earlier notifications for that recipient. The client sends records in sequence order per recipient and
removes each record after an HTTP 204 acknowledgement.

Use `client.ListNotification()` for metadata or `client.RetrieveNotificationList(nil)`
for signed queue entries. Call `entry.InstallationResult()` to inspect an entry.

| Queue entry | Result | Error |
| --- | --- | --- |
| Ordinary profile management notification | `nil` | `nil` |
| Successful installation | Signed result with `ISDPAID()` | `nil` |
| Card-reported installation failure | Signed result | `*sgp22.LoadBoundProfilePackageError` |
| Malformed installation result | `nil` | Decoding error |

For an RSP server error, use `errors.As(err, &server)` with
`var server *sgp22.ServerError`. Read `server.Status` and, when `server.Details != nil`,
its subject code, reason code, subject identifier, and message.

## API and transport reference

- [lpa](lpa) provides the client and workflow options. Defaults include the GSMA
  ISD-R AID, an MSS of 255, admin protocol version `2.5.0`, a 30-second HTTP
  timeout, and `slog.Default()`. `AdminProtocolVersion` accepts a leading `v`.
- [v2](v2) (Go package `sgp22`) provides protocol types, BPP segmentation,
  `InvokeAPDU`, and `InvokeHTTP`. To decode an installation result directly, use
  `LoadBoundProfilePackageResponse.UnmarshalBinary` for bytes or `UnmarshalBERTLV`
  for a TLV, then call `Valid()`.
- [driver](driver) defines the channel and transmitter interfaces.
  [driver/iso7816](driver/iso7816) adapts raw APDU transports.
  [bertlv](bertlv/README.md) provides standalone BER-TLV parsing and encoding.
- [http](http) carries RSP JSON over HTTPS. The default transport uses TLS 1.2
  with ECDHE-ECDSA and AES-128-GCM, production CI roots, and current issuer-signed
  CRLs. For a test environment, set `lpa.Options.RootCAs` to the pool returned by
  `rootci.TestRootCAs()`. Debug logs include APDU lengths, instructions, status words,
  HTTP hosts, and status codes. See [http/rootci](http/rootci).

### Migrating existing callers

- **Card information.** `EUICCInfo1()` and `EUICCInfo2()` return typed fields such as
  `SVN`. Info2 also exposes `Resources.FreeNonVolatileBytes`. Both carry the BF20 or
  BF22 payload in `ResponseData`. For byte-exact forwarding, custom transmitters
  can pass the received bytes to `sgp22.ResponseAPDUUnmarshaler`. A transmitter
  that supplies a TLV tree gets the re-encoded bytes.
- **Profile extensions.** `SMDPProprietaryData` exposes the SM-DP+ OID and encoded
  fields. `ServiceSpecificData` contains vendor OID/value pairs in card order.
  Download metadata also exposes `NonStoredServiceSpecificData`.
- **Downloads.** Move device identity to `DownloadOptions.Device`. Use `Confirm` for application interaction and `GetConfirmationCode` for the operator credential.
- **Deletion and reset.** Pass the identifier to `DeleteProfile` and the selected reset operations to `MemoryReset`.
- **Discovery.** Replace `Discovery(address, imei)` with
  `Discovery(ctx, address, device, eventID)`. Use an empty event ID for the root.

## Development

Run the library and application tests from the repository root.

```sh
go test ./...
(cd cmd/euicc && go test ./...)
```

To test edits to both modules together, run `go work init . ./cmd/euicc` in a fresh checkout before running these commands.

Protocol references include [GSMA SGP.22 v2.5](https://www.gsma.com/solutions-and-impact/technologies/esim/wp-content/uploads/2023/05/SGP.22-v2.5.docx),
[Infineon LPA message definitions](https://github.com/CursedHardware/infineon-lpa-mirror/tree/4.0.3/messages/src/main/java/com/gsma/sgp/messages/rspdefinitions),
and [asn1bean](https://github.com/beanit/asn1bean). Licensed under the [MIT License](LICENSE).
