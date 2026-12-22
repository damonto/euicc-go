package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/damonto/euicc-go/lpa"
)

func (m *model) installKeys() []string {
	f := m.install
	switch f.page {
	case progressPage:
		return []string{"Esc Cancel", "q Quit"}
	case activationPage:
		return []string{"Tab/⇧Tab Field", "Enter Continue", "Ctrl+U Clear", "Esc Cancel"}
	case consentPage:
		return []string{"y Install", "n Reject", "↑↓ Scroll", "Esc Postpone"}
	case eventsPage:
		if len(f.events) == 0 {
			return []string{"Esc Profiles"}
		}
		return []string{"↑↓ Select", "Enter Open event", "Esc Profiles"}
	case outcomePage:
		if f.outcome.NotificationPending {
			return []string{"s Send notifications", "Enter Profiles"}
		}
		return []string{"Enter Profiles"}
	}
	return []string{"Enter Continue", "Ctrl+U Clear", "Esc Cancel"}
}

func (m *model) installPane(width, height int) []string {
	if width < 1 || height < 1 {
		return nil
	}
	f := m.install
	var lines []string
	switch f.page {
	case activationPage:
		lines = m.downloadFields(width, height)
	case matchingPage, codePage:
		lines = m.installCodePrompt(width, height)
	case serverPage, identityPage:
		label, hint := "SM-DS hostname", "Use the root server or enter a discovery server hostname."
		value := f.input
		if f.page == identityPage {
			label, hint = "Device identity", "Enter the device’s 8-digit TAC or 15-digit IMEI."
			value = strings.Repeat("•", min(width, utf8.RuneCountInString(value)))
		}
		lines = []string{m.paint("title", label), m.inputLine(value, width)}
		if f.status != "" {
			lines = append(lines, m.paint("warn", clean(f.status)))
		}
		if height > len(lines)+1 {
			lines = append(lines, "", m.paint("muted", hint))
		}
	case progressPage:
		lines = m.installProgress(width, height)
	case consentPage:
		rows := m.consentLines(width)
		first := min(f.consentOffset, max(0, len(rows)-height))
		lines = rows[first:]
	case eventsPage:
		lines = m.discoveryEvents(width, height)
	case outcomePage:
		title, role := "Installation result", "title"
		if f.outcome.Installed {
			title, role = "✓  Profile installed", "good"
		} else if errors.Is(f.failure, context.Canceled) {
			title, role = "Operation canceled", "warn"
		} else if errors.Is(f.failure, lpa.ErrPostponed) {
			title, role = "Installation postponed", "warn"
		} else if errors.Is(f.failure, lpa.ErrRejected) {
			title, role = "Installation declined", "warn"
		} else if f.failure != nil {
			title, role = "Operation failed", "danger"
		}
		lines = append(lines, m.paint(role, title))
		if f.outcome.NotificationPending {
			lines = append(lines, m.paint("warn", "Notification pending"))
		}
		if f.status != "" {
			lines = append(lines, clean(f.status))
		}
		if f.outcome.ISDPAID != "" {
			lines = append(lines, m.field("ISD-P AID", clean(f.outcome.ISDPAID), width)...)
		}
		if f.failure != nil {
			lines = append(lines, m.field("Details", clean(f.failure.Error()), width)...)
		}
	}
	for i, line := range lines {
		lines[i] = clip(line, width)
	}
	return lines[:min(len(lines), max(0, height))]
}

func (m *model) discoveryEvents(width, height int) []string {
	f := m.install
	if len(f.events) == 0 {
		return []string{m.paint("title", "No pending discovery events.")}
	}
	lines := []string{m.paint("title", fmt.Sprintf("Discovery events  ·  %d", len(f.events)))}
	current := f.events[f.cursor]
	details := m.field("Event ID", clean(current.EventID), width)
	if height < 5 {
		details = nil
	}
	first, last := window(len(f.events), f.cursor, max(1, height-2-len(details)))
	for i := first; i < last; i++ {
		row := "  " + clean(f.events[i].Address)
		if i == f.cursor {
			row = m.paint("selected", fit("▸ "+clean(f.events[i].Address), width))
		}
		lines = append(lines, row)
	}
	if len(details) != 0 {
		lines = append(lines, "")
		lines = append(lines, details...)
	}
	return lines
}

func (m *model) consentLines(width int) []string {
	f := m.install
	var lines []string
	lines = append(lines, m.paint("title", "Install "+cmp.Or(clean(f.prompt.name), "profile")+"?"))
	lines = append(lines, m.field("ICCID", clean(f.prompt.iccid), width)...)
	lines = append(lines, m.field("Provider", clean(f.prompt.provider), width)...)
	if f.host != "" {
		lines = append(lines, m.field("SM-DP+", f.host, width)...)
	}
	if f.prompt.class != "" {
		lines = append(lines, m.field("Class", f.prompt.class, width)...)
	}
	if f.prompt.policy != "" {
		lines = append(lines, m.field("Policy", f.prompt.policy, width)...)
	}
	return lines
}
