package tui

import (
	"os"

	"charm.land/lipgloss/v2"
)

type textStyle uint8

const (
	stylePlain textStyle = iota
	styleTitle
	styleHeading
	styleAccent
	styleMuted
	styleRule
	styleGood
	styleWarn
	styleDanger
	styleSelected
	styleSelectedMuted
	styleSelectedGood
	styleSuccess
	styleSuccessMuted
	styleInput
	stylePlaceholder
	styleFocused
	styleBackdrop
)

type palette [styleBackdrop + 1]lipgloss.Style

var (
	darkTheme  = newPalette(false)
	lightTheme = newPalette(true)
)

func newPalette(light bool) *palette {
	ink, muted, rule, accent := "#e4e9f3", "#a2afc3", "#465164", "#8bbaff"
	good, warn, danger := "#60dbad", "#f0bd74", "#ff928f"
	tint, input := "#202a3a", "#171d27"
	success := "#142427"
	if light {
		ink, muted, rule, accent = "#1e2938", "#526175", "#bec9da", "#2457c6"
		good, warn, danger = "#067357", "#98590b", "#b83133"
		tint, input = "#dfe8fa", "#f0f4fa"
		success = "#e1f4ed"
	}
	fg := func(s string) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(lipgloss.Color(s))
	}
	selected := lipgloss.NewStyle().Background(lipgloss.Color(tint))
	field := lipgloss.NewStyle().Background(lipgloss.Color(input))
	return &palette{
		styleTitle:         lipgloss.NewStyle().Bold(true),
		styleHeading:       fg(muted).Bold(true),
		styleAccent:        fg(accent).Bold(true),
		styleMuted:         fg(muted),
		styleRule:          fg(rule),
		styleGood:          fg(good),
		styleWarn:          fg(warn),
		styleDanger:        fg(danger).Bold(true),
		styleSelected:      fg(accent).Bold(true).Inherit(selected),
		styleSelectedMuted: fg(muted).Inherit(selected),
		styleSelectedGood:  fg(good).Inherit(selected),
		styleSuccess:       fg(good).Bold(true).Background(lipgloss.Color(success)),
		styleSuccessMuted:  fg(muted).Background(lipgloss.Color(success)),
		styleInput:         fg(ink).Inherit(field),
		stylePlaceholder:   fg(muted).Inherit(field),
		styleFocused:       fg(ink).Inherit(selected),
		styleBackdrop:      fg(muted).Faint(true),
	}
}

func initialTheme() *palette {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return nil
	}
	return darkTheme
}

func (m *model) paint(style textStyle, text string) string {
	if text == "" || m.theme == nil || style == stylePlain {
		return text
	}
	return m.theme[style].Render(text)
}
