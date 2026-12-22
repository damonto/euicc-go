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
	}{
		{"no arguments", nil, 2},
		{"help", []string{"--help"}, 0},
		{"missing subcommand", []string{"--device", "reader"}, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if code := run(tt.args, in, out, &stderr); code != tt.want {
				t.Fatalf("exit code %d, want %d: %s", code, tt.want, &stderr)
			}
			if len(tt.args) == 0 && !strings.Contains(stderr.String(), "euicc --help") {
				t.Errorf("missing CLI hint: %s", &stderr)
			}
		})
	}
}
