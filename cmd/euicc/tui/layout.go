package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

func clip(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return ansi.Truncate(s, w, "…")
}

func fit(s string, w int) string {
	s = clip(s, w)
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// pair keeps the trailing value aligned even when the name is too long.
func pair(left, right string, width int) string {
	if right == "" {
		return clip(left, width)
	}
	space := width - ansi.StringWidth(right)
	if space < 2 {
		return clip(left, width)
	}
	return fit(left, space-1) + " " + right
}

func window(total, cursor, limit int) (int, int) {
	limit = max(0, limit)
	first := max(0, min(cursor-limit/2, total-limit))
	return first, min(total, first+limit)
}

func (m *model) rule(width int) string {
	return m.paint(styleRule, strings.Repeat("─", max(0, width)))
}

func (m *model) heading(title string, width int) string {
	return clip(m.paint(styleHeading, title)+" "+m.rule(width-ansi.StringWidth(title)-1), width)
}

func (m *model) wrapText(style textStyle, text string, width int) []string {
	lines := strings.Split(ansi.Wrap(clean(text), max(1, width), ""), "\n")
	for i, s := range lines {
		lines[i] = m.paint(style, s)
	}
	return lines
}

// Both panes share the same gutters and scrolling never moves the divider.
const dividerWidth = 5

func (m *model) columns(left, right []string, leftWidth, height int) []string {
	divider := m.paint(styleRule, "  │  ")
	lines := make([]string, height)
	for i := range lines {
		var a, b string
		if i < len(left) {
			a = left[i]
		}
		if i < len(right) {
			b = right[i]
		}
		lines[i] = fit(a, leftWidth) + divider + b
	}
	return lines
}

func (m *model) field(label, value string, width int) []string {
	width = max(1, width)
	label, value = clean(label), clean(value)
	n := ansi.StringWidth(label) + 2
	// Align short labels, but give an identifier the entire line if needed.
	if width-12 >= min(32, ansi.StringWidth(value)) {
		n = max(n, 12)
	}
	if width-n >= min(32, ansi.StringWidth(value)) && n < width {
		parts := strings.Split(ansi.Hardwrap(value, width-n, true), "\n")
		parts[0] = m.paint(styleMuted, fit(label, n)) + parts[0]
		for i := 1; i < len(parts); i++ {
			parts[i] = strings.Repeat(" ", n) + parts[i]
		}
		return parts
	}
	labels := strings.Split(ansi.Hardwrap(label, width, true), "\n")
	for i := range labels {
		labels[i] = m.paint(styleMuted, labels[i])
	}
	return append(labels, strings.Split(ansi.Hardwrap(value, width, true), "\n")...)
}

func (m *model) inputLine(value string, width int) string {
	return m.editBox(value, "", width, true)
}

func (m *model) editBox(value, placeholder string, width int, focused bool) string {
	value = clean(value)
	prefix, role, hint := m.paint(styleRule, "│  "), styleInput, stylePlaceholder
	if focused {
		prefix, role, hint = m.paint(styleSelected, "▎❯ "), styleFocused, styleSelectedMuted
	}
	room := max(0, width-3)
	if value == "" {
		if focused {
			placeholder = "▏" + placeholder
		}
		return clip(prefix+m.paint(hint, fit(placeholder, room)), width)
	}
	if focused {
		end := ansi.StringWidth(value)
		value = ansi.Cut(value, max(0, end-room+1), end) + "▏"
	}
	return clip(prefix+m.paint(role, fit(value, room)), width)
}
