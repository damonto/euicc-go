package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestNonInteractiveInvocation(t *testing.T) {
	in, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	defer out.Close()
	for _, tt := range []struct {
		name string
		args []string
		want int
		hint string
	}{
		{"no arguments", nil, 2, "euicc --help"},
		{"v3 TUI", []string{"--rsp-version", "v3"}, 2, "interactive terminal"},
		{"invalid version", []string{"--rsp-version=auto"}, 2, "v2 or v3"},
		{"help", []string{"--help"}, 0, "Usage:"},
		{"missing subcommand", []string{"--device", "reader"}, 2, "a command is required"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if code := run(tt.args, in, out, &stderr); code != tt.want {
				t.Fatalf("exit code %d, want %d: %s", code, tt.want, &stderr)
			}
			if !strings.Contains(stderr.String(), tt.hint) {
				t.Errorf("missing %q: %s", tt.hint, &stderr)
			}
		})
	}
}
