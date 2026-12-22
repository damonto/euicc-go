package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// Polling the input fd lets a canceled CLI command unwind the LPA session
// even while the user is typing on a terminal or a pipe remains open.
type promptFile struct {
	file *os.File
	ctx  context.Context
}

func promptInput(ctx context.Context, in io.Reader) io.Reader {
	if file, ok := in.(*os.File); ok {
		return promptFile{file: file, ctx: ctx}
	}
	return in
}

func (r promptFile) Read(p []byte) (int, error) {
	fds := []unix.PollFd{{Fd: int32(r.file.Fd()), Events: unix.POLLIN}}
	for {
		if err := r.ctx.Err(); err != nil {
			return 0, err
		}
		n, err := unix.Poll(fds, 100)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n > 0 {
			return r.file.Read(p)
		}
	}
}

// Keep the terminal's normal line editing and signal handling for secret
// prompts. Restore echo on both normal completion and cancellation.
func (p *prompts) secret() (value string, err error) {
	fd := int(p.terminal.Fd())
	original, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return "", err
	}
	hidden := *original
	hidden.Lflag &^= unix.ECHO
	if err = unix.IoctlSetTermios(fd, unix.TCSETS, &hidden); err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, unix.IoctlSetTermios(fd, unix.TCSETS, original)) }()
	value, err = p.input.ReadString('\n')
	if errors.Is(err, io.EOF) && value != "" {
		err = nil
	}
	return strings.TrimRight(value, "\r\n"), err
}
