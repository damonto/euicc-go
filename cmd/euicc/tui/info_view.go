package tui

import (
	"fmt"

	"github.com/damonto/euicc-go/cmd/euicc/app"
)

// Cache wrapped rows because profile icons and raw responses can span many pages.
type infoLayout struct {
	screen screen
	width  int
	lines  []string
}

func (m *model) infoLines(width int) []string {
	if cache := m.infoLayout; cache.width == width && cache.screen == m.screen {
		return cache.lines
	}
	var fields []app.InfoField
	var lines []string
	if m.screen == detailScreen {
		fields = app.ProfileFields(m.detail)
		lines = append(lines, m.paint("title", profileName(m.detail)), "")
	} else {
		fields = app.CardFields(m.cardInfo)
	}
	for _, f := range fields {
		lines = append(lines, m.field(f.Label, f.Value, width)...)
	}
	m.infoLayout = infoLayout{m.screen, width, lines}
	return lines
}

// Use the last row for the position only when the fields overflow.
func infoWindow(total, height, offset int) (first, last int) {
	if total > height && height > 1 {
		height--
	}
	first = min(max(0, offset), max(0, total-height))
	return first, min(total, first+height)
}

func (m *model) infoPane(width, height int) []string {
	lines := m.infoLines(width)
	first, last := infoWindow(len(lines), height, m.infoOffset)
	page := lines[first:last:last]
	if len(lines) > height && height > 1 {
		page = append(page, m.paint("muted", fmt.Sprintf("%d–%d / %d", first+1, last, len(lines))))
	}
	return page
}

func (m *model) scrollInfo(key string) bool {
	switch key {
	case "up", "down", "pgup", "pgdown", "home", "end":
	default:
		return false
	}
	_, width, height, _, _ := m.frame()
	total := len(m.infoLines(width))
	first, last := infoWindow(total, height, m.infoOffset)
	page := last - first
	switch key {
	case "up":
		first--
	case "down":
		first++
	case "pgup":
		first -= page
	case "pgdown":
		first += page
	case "home":
		first = 0
	case "end":
		first = total
	}
	m.infoOffset, _ = infoWindow(total, height, first)
	return true
}
