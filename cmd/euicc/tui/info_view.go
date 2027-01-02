package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/cmd/euicc/app"
)

// Cache wrapped rows because profile icons and raw responses can span many pages.
type infoLayout struct {
	screen screen
	width  int
	lines  []string
	raw    int
}

func (m *model) infoPage(width int) infoLayout {
	if cache := m.infoLayout; cache.width == width && cache.screen == m.screen {
		return cache
	}
	page := infoLayout{screen: m.screen, width: width}
	if m.screen == detailScreen {
		page.lines = []string{m.paint(styleTitle, profileName(m.detail))}
		groups := app.GroupProfileFields(m.detail)
		group := func(title string, fields []app.InfoField) {
			if len(fields) == 0 {
				return
			}
			page.lines = append(page.lines, "", m.heading(title, width))
			for _, f := range fields {
				page.lines = append(page.lines, m.field(f.Label, f.Value, width)...)
			}
		}
		group("Identity", groups[app.IdentityFields])
		group("Network", groups[app.NetworkFields])
		group("Policy", groups[app.PolicyFields])
		group("Metadata", groups[app.MetadataFields])
		page.raw = len(page.lines) + 1
		group("Raw data", groups[app.RawFields])
	} else {
		for _, f := range app.CardFields(m.cardInfo) {
			page.lines = append(page.lines, m.field(f.Label, f.Value, width)...)
		}
	}
	m.infoLayout = page
	return page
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
	return m.scrollPane(m.infoPage(width).lines, height, m.infoOffset)
}

func (m *model) scrollPane(lines []string, height, offset int) []string {
	first, last := infoWindow(len(lines), height, offset)
	page := lines[first:last:last]
	if len(lines) > height && height > 1 {
		page = append(page, m.paint(styleMuted, fmt.Sprintf("↑↓  %d–%d / %d", first+1, last, len(lines))))
	}
	return page
}

func scrollKey(key rune) bool {
	switch key {
	case tea.KeyUp, tea.KeyDown, tea.KeyPgUp, tea.KeyPgDown, tea.KeyHome, tea.KeyEnd:
		return true
	}
	return false
}

func scrollOffset(key rune, total, height, offset int) int {
	first, last := infoWindow(total, height, offset)
	page := last - first
	switch key {
	case tea.KeyUp:
		first--
	case tea.KeyDown:
		first++
	case tea.KeyPgUp:
		first -= page
	case tea.KeyPgDown:
		first += page
	case tea.KeyHome:
		first = 0
	case tea.KeyEnd:
		first = total
	}
	first, _ = infoWindow(total, height, first)
	return first
}

func (m *model) cardPane(w, h int) []string {
	if m.busy != "" {
		return nil
	}
	if m.screen == cardInfoScreen {
		return m.infoPane(w, h)
	}
	if len(m.notifications) == 0 {
		if m.notice != "" {
			return nil
		}
		return []string{m.paint(styleGood, "No pending notifications.")}
	}
	n := m.notifications[m.notificationCursor]
	details := m.field("Recipient", n.Address, w)
	if n.ICCID != "" {
		details = append(details, m.field("ICCID", n.ICCID, w)...)
	}
	var rows []string
	if h >= 2 {
		rows = append(rows, m.heading(fmt.Sprintf("Pending delivery  ·  %d", len(m.notifications)), w))
	}
	if h >= 8 {
		rows = append(rows, "")
	}
	first, last := window(len(m.notifications), m.notificationCursor, max(1, h-len(details)-len(rows)-2))
	for i := first; i < last; i++ {
		item := m.notifications[i]
		row := fmt.Sprintf("%4d  %s  %s", item.Sequence, fit(clean(item.Operation), 9), clean(item.Address))
		if i == m.notificationCursor {
			row = m.paint(styleSelected, fit("▸ "+row, w))
		} else {
			row = "  " + row
		}
		rows = append(rows, row)
	}
	if h > len(rows)+len(details) {
		rows = append(rows, "")
	}
	if h > len(rows)+len(details) {
		rows = append(rows, m.heading("Selected notification", w))
	}
	return append(rows, details...)
}
