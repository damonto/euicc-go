package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

func TestPromptCancelsOpenPipe(t *testing.T) {
	in, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	defer writer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err = newPrompts(ctx, in, io.Discard).line(ctx, "", true)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("read returned %v", err)
	}
}
