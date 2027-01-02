package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type storageTestCard struct {
	*testCard
	free uint64
	err  error
}

func (c *storageTestCard) FreeStorageBytes(context.Context) (uint64, error) { return c.free, c.err }

func TestHeaderReportsCurrentCardStorage(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m, c := setup(t)
	id, _ := c.EID(t.Context())
	view := m.View().Content
	_, after, found := strings.Cut(view, "EID "+id)
	line, _, _ := strings.Cut(after, "\n")
	if !found || !strings.HasSuffix(line, "Free space 8 KiB") {
		t.Fatal(view)
	}
	card := &storageTestCard{testCard: c}
	m.conn.card = card
	m.detail = c.rows[0]
	drain(m, m.write(renameAction, "Work"))
	if !strings.Contains(m.View().Content, "Free space 0 KiB") {
		t.Fatal(m.View().Content)
	}
	card.err = errors.New("unavailable")
	drain(m, m.write(renameAction, "Home"))
	if m.stale || !strings.Contains(m.View().Content, "Free space unavailable") {
		t.Fatal(m.View().Content)
	}
	m.width = 24
	header := m.header(m.frame())
	wrapped := strings.Join(strings.Fields(strings.Join(header, "")), "")
	if !strings.Contains(wrapped, id) {
		t.Fatalf("truncated EID: %q", header)
	}
}
