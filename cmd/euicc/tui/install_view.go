package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/lpa"
)

func (m *model) installKeys() []string {
	f := m.install
	switch f.page {
	case identityPage:
		if m.target.MEP == iso7816.SEP {
			return []string{"Enter Continue", "F2 Change form factor", "Ctrl+U Clear", "Esc Cancel"}
		}
	case progressPage:
		return []string{"Esc Cancel", "q Quit"}
	case activationPage:
		return []string{"Tab/⇧Tab Field", "Enter Continue", "Ctrl+U Clear", "Esc Cancel"}
	case consentPage:
		return []string{"y Confirm", "n Reject", "↑↓ Scroll", "Esc Postpone"}
	case eventsPage:
		if len(f.events) == 0 {
			return []string{"Esc Profiles"}
		}
		return []string{"↑↓ Select", "Enter Open event", "Esc Profiles"}
	case outcomePage:
		keys := []string{"↑↓ Scroll", "Enter Profiles"}
		if f.outcome.NotificationPending {
			keys = append(keys, "s Send notifications")
		}
		return keys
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
	case serverPage, identityPage, recoveryPage, transferByICCIDPage, destinationEIDPage, destinationTACPage:
		label, hint := "SM-DS hostname", "Leave blank to use the root SM-DS configured on this card."
		value := f.input
		if f.page == destinationEIDPage {
			label, hint = "Destination EID", "Enter the new card’s EID if the order requires it."
		}
		if f.page == destinationTACPage {
			label, hint = "Destination TAC", "Enter the new device’s TAC if the order requires it."
		}
		if f.page == transferByICCIDPage {
			label, hint = "Source profile ICCID", "Enter the original ICCID to start or resume a transfer."
		}
		if f.page == recoveryPage {
			label, hint = "Recover profile", "Enter the ICCID deleted from this card during device change."
		}
		if f.page == identityPage {
			label, hint = "Device identity · removable eUICC", "Enter the device’s 8-digit TAC or 15-digit IMEI."
			if m.target.MEP != iso7816.SEP || f.device.Capabilities.V3.FormFactor == 1 {
				label = "Device identity · fixed eUICC"
			}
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
		rows := m.outcomeLines(width)
		first := min(f.consentOffset, max(0, len(rows)-height))
		lines = rows[first:]
	}
	for i, line := range lines {
		lines[i] = clip(line, width)
	}
	return lines[:min(len(lines), max(0, height))]
}

func (m *model) outcomeLines(width int) []string {
	f := m.install
	if f.transferCode != "" {
		return m.transferCodeLines(width)
	}
	var lines []string
	var titleCause error
	title, role := "Installation result", "title"
	if !f.outcome.Installed && (f.rpm || len(f.outcome.RPM) > 0) && f.failure == nil {
		title = fmt.Sprintf("Received %d signed RPM results", len(f.outcome.RPM))
	} else if f.outcome.Installed {
		title, role = "✓  Profile installed", "good"
	} else if errors.Is(f.failure, context.Canceled) {
		titleCause = context.Canceled
		title, role = "Operation canceled", "warn"
	} else if errors.Is(f.failure, lpa.ErrPostponed) {
		titleCause = lpa.ErrPostponed
		title, role = "Installation postponed", "warn"
	} else if errors.Is(f.failure, lpa.ErrRejected) {
		titleCause = lpa.ErrRejected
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
		// Joined errors put standalone status messages on their own lines.
		details := strings.Split(f.failure.Error(), "\n")
		pendingShown := f.outcome.NotificationPending && errors.Is(f.failure, lpa.ErrNotificationPending)
		details = slices.DeleteFunc(details, func(line string) bool {
			return (titleCause != nil && line == titleCause.Error()) || (pendingShown && line == lpa.ErrNotificationPending.Error())
		})
		if len(details) > 0 {
			lines = append(lines, m.field("Details", strings.Join(details, "\n"), width)...)
		}
	}
	for _, line := range app.RPMResultLines(f.outcome.RPM) {
		lines = append(lines, clean(line))
	}
	return lines
}

func (m *model) transferCodeLines(width int) []string {
	lines := []string{"Enter this activation code on the destination device:"}
	code := m.install.transferCode
	for len(code) > 0 {
		n := min(max(1, width), len(code))
		lines = append(lines, code[:n])
		code = code[n:]
	}
	return lines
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
	lines = append(lines, m.paint("title", cmp.Or(clean(f.prompt.text), "Install "+cmp.Or(clean(f.prompt.name), "profile")+"?")))
	lines = append(lines, m.field("ICCID", clean(f.prompt.iccid), width)...)
	lines = append(lines, m.field("Provider", clean(f.prompt.provider), width)...)
	if f.host != "" {
		lines = append(lines, m.field("SM-DP+", f.host, width)...)
	}
	if f.prompt.providerMessage != "" {
		lines = append(lines, strings.Split(ansi.Hardwrap(f.prompt.providerMessage, max(1, width), true), "\n")...)
	}
	if f.prompt.class != "" {
		lines = append(lines, m.field("Class", f.prompt.class, width)...)
	}
	if f.prompt.policy != "" {
		lines = append(lines, m.field("Policy", f.prompt.policy, width)...)
	}
	return lines
}
