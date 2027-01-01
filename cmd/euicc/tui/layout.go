package tui

import (
	"os"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

type textStyle string

const (
	styleTitle    textStyle = "1"
	styleAccent   textStyle = "1;36"
	styleMuted    textStyle = "2"
	styleSelected textStyle = "1;30;46"
	styleGood     textStyle = "32"
	styleWarn     textStyle = "33"
	styleDanger   textStyle = "1;31"
	styleRule     textStyle = "2;36"
)

func (m *model) paint(style textStyle, text string) string {
	if text == "" || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return text
	}
	return "\x1b[" + string(style) + "m" + text + "\x1b[0m"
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
				parts[i] = m.paint(styleMuted, prefix) + parts[i]
			} else {
				parts[i] = strings.Repeat(" ", n) + parts[i]
			}
		}
		return parts
	}
	labels := strings.Split(ansi.Hardwrap(clean(label), width, true), "\n")
	for i := range labels {
		labels[i] = m.paint(styleMuted, labels[i])
	}
	return append(labels, strings.Split(ansi.Hardwrap(value, width, true), "\n")...)
}
func (m *model) inputLine(value string, width int) string {
	value = clean(value)
	end := ansi.StringWidth(value)
	return clip(m.paint(styleAccent, "❯ ")+ansi.Cut(value, max(0, end-max(0, width-3)), end)+m.paint(styleAccent, "▏"), width)
}
