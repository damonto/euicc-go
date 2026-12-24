package ccid

import (
	"context"
	"errors"
	"strings"

	"github.com/damonto/euicc-go/driver/iso7816"
	wwanccid "github.com/damonto/wwan-go/ccid"
	"github.com/telesma-app/pcsc"
)

type cardTransport struct {
	*pcsc.Card
	share pcsc.ShareMode
}

func openChannel(ctx context.Context, name string, options []iso7816.Option) (*iso7816.Channel, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	card := &cardTransport{share: pcsc.ShareModeShared}
	channel := iso7816.NewChannel(card, options...)
	mode, _, _ := channel.PortConfiguration()
	if mode != iso7816.SEP {
		// Port selection and LSI negotiation are global to the physical card.
		card.share = pcsc.ShareModeExclusive
	}
	conn, err := pcsc.Open(strings.TrimSpace(name), pcsc.WithShareMode(card.share), pcsc.WithPreferredProtocols(pcsc.ProtocolT0))
	if errors.Is(err, pcsc.ErrUnknownReader) {
		return nil, errors.Join(wwanccid.ErrReaderNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	card.Card = conn
	return channel, nil
}

// ResetExclusive preserves exclusive ownership across the warm reset.
func (c *cardTransport) ResetExclusive(ctx context.Context) error {
	if c.share != pcsc.ShareModeExclusive {
		return errors.New("card reset requires exclusive PC/SC ownership")
	}
	_, err := c.Reconnect(ctx, c.share, pcsc.ProtocolT0, pcsc.DispositionResetCard)
	return err
}
