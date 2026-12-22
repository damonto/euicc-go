//go:build !linux

package cli

import (
	"context"
	"io"

	"github.com/charmbracelet/x/term"
)

func promptInput(_ context.Context, in io.Reader) io.Reader { return in }
func (p *prompts) secret() (string, error) {
	value, err := term.ReadPassword(p.terminal.Fd())
	return string(value), err
}
