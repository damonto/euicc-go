package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
)

func (m *model) installPane(width, height int) []string {
	if width < 1 || height < 1 {
		return nil
	}
	layout := m.install.layout(width, height)
	lines := m.installBody(layout.width, layout.height)
	lines = lines[:min(len(lines), layout.height)]
	for i, line := range lines {
		lines[i] = clip(line, layout.width)
	}
	if layout.sidebar > 0 {
		return m.columns(m.downloadSteps(layout.sidebar, height), lines, layout.sidebar, height)
	}
	if layout.height < height {
		return append(m.downloadSteps(width, 1), lines...)
	}
	return lines
}

func (m *model) installBody(width, height int) []string {
	f := m.install
	switch f.page {
	case activationPage:
		return m.downloadFields(width, height)
	case identityPage:
		return m.identityFields(width, height)
	case matchingPage, codePage:
		return m.installCodePrompt(width, height)
	case serverPage, recoveryPage, transferByICCIDPage, destinationEIDPage, destinationTACPage:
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
		if height == 1 {
			return []string{m.inputLine(value, width)}
		}
		lines := []string{m.paint(styleTitle, label), m.inputLine(value, width)}
		if f.status != "" {
			lines = append(lines, m.wrapText(styleWarn, f.status, width)...)
		}
		if height > len(lines)+1 {
			lines = append(lines, "")
			lines = append(lines, m.wrapText(styleMuted, hint, width)...)
		}
		return lines
	case progressPage:
		return m.installProgress(width, height)
	case consentPage, outcomePage:
		return m.scrollPane(m.installText(width), height, f.offset)
	case eventsPage:
		return m.discoveryEvents(width, height)
	}
	return nil
}

func (m *model) installText(width int) []string {
	if m.install.page == consentPage {
		return m.consentLines(width)
	}
	return m.outcomeLines(width)
}

func (m *model) outcomeLines(width int) []string {
	f := m.install
	if f.transferCode != "" {
		return m.transferCodeLines(width)
	}
	var lines []string
	var titleCause error
	title, role := "Installation result", styleTitle
	if !f.outcome.Installed && (f.operation == rpmOperation || f.operation == pollOperation || len(f.outcome.RPM) > 0) && f.failure == nil {
		title = fmt.Sprintf("Received %d signed RPM results", len(f.outcome.RPM))
	} else if f.outcome.Installed {
		title, role = "Profile installed", styleGood
	} else if errors.Is(f.failure, lpa.ErrStateUncertain) {
		title, role = "Card state unconfirmed", styleWarn
	} else if errors.Is(f.failure, context.Canceled) {
		titleCause = context.Canceled
		title, role = "Operation canceled", styleWarn
	} else if errors.Is(f.failure, lpa.ErrPostponed) {
		titleCause = lpa.ErrPostponed
		title, role = "Installation postponed", styleWarn
	} else if errors.Is(f.failure, lpa.ErrRejected) {
		titleCause = lpa.ErrRejected
		title, role = "Installation declined", styleWarn
	} else if f.failure != nil {
		title, role = "Operation failed", styleDanger
	}
	lines = append(lines, m.wrapText(role, title, width)...)
	details := f.failure
	if pending := f.pendingNotification(); pending != nil {
		lines = append(lines, m.wrapText(styleWarn, "Notification pending", width)...)
		if details == pending {
			details = errors.Join(pending.WithoutNotification(), pending.Notification)
		}
	}
	if f.status != "" {
		statusRole := styleGood
		if f.pendingNotification() != nil {
			statusRole = styleWarn
		}
		lines = append(lines, m.wrapText(statusRole, f.status, width)...)
	}
	if f.outcome.Installed {
		lines = append(lines, m.installedProfile(f.profile, width)...)
	}
	if aid := f.outcome.ISDPAID(); len(aid) > 0 {
		lines = append(lines, m.field("ISD-P AID", aid.String(), width)...)
	}
	if details != nil && details != titleCause {
		lines = append(lines, m.field("Details", details.Error(), width)...)
	}
	if receipt := f.outcome.Installation; f.outcome.Installed && receipt != nil && receipt.Notification != nil && f.pendingNotification() == nil && f.status == "" {
		lines = append(lines, "", m.heading("Notification", width), m.paint(styleGood, "✓ Delivered"))
	}
	for _, line := range app.RPMResultLines(f.outcome.RPM) {
		lines = append(lines, strings.Split(ansi.Hardwrap(clean(line), width, true), "\n")...)
	}
	if f.outcome.Installed {
		lines = append(lines, "")
		lines = append(lines, m.wrapText(styleMuted, "Return to Profiles to check the new line.", width)...)
	}
	return lines
}

func (m *model) installedProfile(p app.Profile, width int) []string {
	lines := []string{""}
	if p.Name != "" && width >= 20 {
		add := func(prefix, value string, style textStyle) {
			for _, line := range strings.Split(ansi.Hardwrap(clean(value), width-4, true), "\n") {
				lines = append(lines, m.paint(style, fit(prefix+line, width)))
				prefix = "▎   "
			}
		}
		add("▎ ✓ ", p.Name, styleSuccess)
		if p.Provider != "" {
			add("▎   ", p.Provider, styleSuccessMuted)
		}
		lines = append(lines, "")
	} else if p.Name != "" {
		lines = append(lines, m.field("Name", p.Name, width)...)
		lines = append(lines, m.field("Provider", p.Provider, width)...)
	}
	if p.ICCID != "" {
		lines = append(lines, m.field("ICCID", p.ICCID, width)...)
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
	events := f.outcome.Events
	if len(events) == 0 {
		return []string{m.paint(styleTitle, "No pending discovery events.")}
	}
	lines := []string{m.paint(styleTitle, fmt.Sprintf("Discovery events  ·  %d", len(events)))}
	current := events[f.cursor]
	details := m.field("Event ID", clean(current.EventID), width)
	if height < 5 {
		details = nil
	}
	first, last := window(len(events), f.cursor, max(1, height-2-len(details)))
	for i := first; i < last; i++ {
		row := "  " + clean(events[i].Address)
		if i == f.cursor {
			row = m.paint(styleSelected, fit("▸ "+clean(events[i].Address), width))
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
	p := f.prompt
	lines := m.wrapText(styleTitle, cmp.Or(p.text, "Install this profile?"), width)
	if p.text == "" && width >= 40 {
		lines = append(lines, "", m.paint(styleMuted, "Check the details before installing."))
	}
	lines = append(lines, "")
	field := func(label, value string) {
		if value != "" {
			lines = append(lines, m.field(label, value, width)...)
		}
	}
	field("Name", p.name)
	field("Provider", p.provider)
	field("ICCID", p.iccid)
	host := f.host
	if f.operation == downloadOperation && host == "" {
		host = "Card default"
	}
	field("SM-DP+", host)
	field("Class", p.class)
	if p.policy != "" || p.name != "" {
		heading := "Policy"
		if p.name == "" {
			heading = "Commands"
		}
		lines = append(lines, "", m.heading(heading, width))
		if p.policy != "" {
			lines = append(lines, m.wrapText(styleWarn, p.policy, width)...)
		} else {
			lines = append(lines, m.wrapText(styleMuted, "No restrictions reported", width)...)
		}
	}
	if p.providerMessage != "" {
		lines = append(lines, "")
		lines = append(lines, strings.Split(ansi.Hardwrap(clean(p.providerMessage), width, true), "\n")...)
	}
	return lines
}
