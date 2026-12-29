# eUICC Go

`euicc-go` is a Go library for managing eSIM profiles on GSMA SGP.22 v2.5 and v3.1 cards.
Its Local Profile Assistant (LPA) can download, list, enable, disable, and delete profiles.
It also supports SM-DS discovery, remote profile management, and profile transfer and recovery on compatible cards.

## Go library

With Go 1.26.3 or later, add the LPA and the driver for your hardware. For a PC/SC reader, run:

```sh
go get github.com/damonto/euicc-go/lpa github.com/damonto/euicc-go/driver/ccid
```

Use a reader name from `ccid.New().ListReaders()` to open the card and read its EID:

```go
import (
	"github.com/damonto/euicc-go/driver/ccid"
	"github.com/damonto/euicc-go/lpa"
)

func readEID(readerName string) ([]byte, error) {
	client, err := lpa.New(&lpa.Options{Channel: ccid.NewWithReader(readerName)})
	if err != nil {
		return nil, err
	}
	defer client.Close()
	return client.EID()
}
```

Use the same client to list installed profiles with `client.ListProfile(nil, nil)`.
RSP authentication defaults to `lpa.V2` (SGP.22 v2.5). To use v3.1, set
`Version: lpa.V3` in `lpa.Options` when creating the client. The selection
stays fixed regardless of the card or server. Signed SM-DS discovery, remote
profile management, transfer and recovery require `lpa.V3`.
See the [LPA package](lpa) for other operations and the [drivers](driver) for AT, MBIM, QMI, and QRTR modem connections.

## Terminal tool

On Linux, use `euicc` with a PC/SC reader or QMI modem. From the repository root, install and start the interactive UI:

```sh
(cd cmd/euicc && go install .)
euicc
```

For scripting, run `euicc device list` to find a device. See the [CLI guide](cmd/euicc/README.md) for commands and examples.

[MIT License](LICENSE)
