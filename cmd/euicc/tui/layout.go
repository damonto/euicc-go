package tui

import (
	"os"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

var palette = map[string]string{"title": "1", "accent": "1;36", "muted": "2", "selected": "1;30;46", "good": "32", "warn": "33", "danger": "1;31", "rule": "2;36"}

func (m *model) paint(role, text string) string {
	if text == "" || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return text
	}
	if code := palette[role]; code != "" {
		return "\x1b[" + code + "m" + text + "\x1b[0m"
	}
	return text
}
func clip(s string, w int) string { return ansi.Truncate(s, max(0, w), "…") }
func fit(s string, w int) string {
	s = clip(s, w)
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}
func window(total, cursor, limit int) (int, int) {
	limit = max(0, limit)
	first := max(0, min(cursor-limit/2, total-limit))
	return first, min(total, first+limit)
}
func (m *model) field(label, value string, width int) []string {
	width = max(1, width)
	value = clean(value)
	prefix := clean(label) + "  "
	n := ansi.StringWidth(prefix)
	if width-n >= min(32, ansi.StringWidth(value)) && n < width {
		parts := strings.Split(ansi.Hardwrap(value, width-n, true), "\n")
		for i := range parts {
			if i == 0 {
				parts[i] = m.paint("muted", prefix) + parts[i]
			} else {
				parts[i] = strings.Repeat(" ", n) + parts[i]
			}
		}
		return parts
	}
	labels := strings.Split(ansi.Hardwrap(clean(label), width, true), "\n")
	for i := range labels {
		labels[i] = m.paint("muted", labels[i])
	}
	return append(labels, strings.Split(ansi.Hardwrap(value, width, true), "\n")...)
}
func (m *model) inputLine(value string, width int) string {
	value = clean(value)
	end := ansi.StringWidth(value)
	return clip(m.paint("accent", "❯ ")+ansi.Cut(value, max(0, end-max(0, width-3)), end)+m.paint("accent", "▏"), width)
}
