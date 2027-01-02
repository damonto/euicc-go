package tui

import (
	"cmp"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

// Text wrapping and keyboard scrolling must use exactly the same viewport.
type installLayout struct {
	width, height int
	sidebar       int
}

func (f *installFlow) layout(width, height int) installLayout {
	layout := installLayout{width: width, height: height}
	if f.operation == downloadOperation {
		switch {
		case width >= 68 && height >= 12:
			layout.sidebar = min(28, max(22, width*3/10))
			layout.width -= layout.sidebar + dividerWidth
		case height >= 9:
			layout.height-- // compact step indicator
		}
	}
	return layout
}

func (f *installFlow) downloadStep() int {
	switch f.page {
	case activationPage:
		return 1
	case identityPage:
		return 2
	case consentPage, matchingPage, codePage:
		return 3
	}
	// Authentication happens before the operator supplies a profile to review.
	if f.outcome.Installed || f.stage == lpa.DownloadStagePrepareDownload || f.stage == lpa.DownloadStageInstall {
		return 4
	}
	if f.profile.Name != "" {
		return 3
	}
	return 2
}

func (f *installFlow) source() string {
	if f.host == "" {
		return "Default SM-DP+"
	}
	return "Activation code"
}

func (m *model) downloadSteps(width, height int) []string {
	f := m.install
	current := f.downloadStep()
	steps := [...]string{"Activation", "Device identity", "Review", "Install"}
	if current > 1 && f.host == "" {
		steps[0] = "Default SM-DP+"
	}
	count := fmt.Sprintf("%d/4", current)
	if height == 1 {
		return []string{m.heading(fmt.Sprintf("Step %d of 4", current), width)}
	}
	rows := []string{pair(m.paint(styleTitle, "Download profile"), m.paint(styleMuted, count), width), ""}
	for i, title := range steps {
		role, icon, connector := styleMuted, "○", styleRule
		switch {
		case i+1 < current || f.outcome.Installed:
			role, icon, connector = styleGood, "✓", styleGood
		case i+1 == current:
			role, icon = styleSelected, "●"
		}
		rows = append(rows, m.paint(role, fit(" "+icon+"  "+title, width)))
		if i < len(steps)-1 {
			rows = append(rows, m.paint(connector, " │"))
			if height >= 16 {
				rows = append(rows, m.paint(connector, " │"))
			}
		}
	}
	var active []string
	unknown := false
	for _, p := range m.profiles {
		if p.State == sgp22.ProfileEnabled {
			active = append(active, pair(m.paint(styleGood, "● ")+profileName(p), m.paint(styleMuted, iccidTail(p.ICCID)), width))
		} else if p.State != sgp22.ProfileDisabled {
			unknown = true
		}
	}
	label := "Current line"
	if len(active) == 0 && unknown {
		active = []string{m.paint(styleMuted, "Status unavailable")}
	} else if len(active) == 0 {
		active = []string{m.paint(styleMuted, "No active profile")}
	} else if len(active) > 1 {
		label = "Current lines"
		if len(active) > height-len(rows)-2 {
			active = []string{m.paint(styleGood, fmt.Sprintf("● %d enabled", len(active)))}
		}
	}
	for len(rows) < height-len(active)-1 {
		rows = append(rows, "")
	}
	rows = append(rows, m.heading(label, width))
	return append(rows, active...)
}

func masked(value string, width int) string {
	return strings.Repeat("•", min(width, utf8.RuneCountInString(value)))
}

func (m *model) identityFields(width, height int) []string {
	f := m.install
	factor := "Removable eUICC"
	if m.target.MEP != iso7816.SEP || f.device.Capabilities.V3.FormFactor == sgp22.FormFactorFixed {
		factor = "Fixed eUICC"
	}
	input := m.editBox(masked(f.input, width), "8-digit TAC or 15-digit IMEI", width, true)
	if height == 1 {
		return []string{input}
	}
	kind := ""
	switch len(f.input) {
	case 8:
		kind = "TAC"
	case 15:
		kind = "IMEI"
	}
	var rows []string
	if height >= 6 {
		rows = append(rows, m.paint(styleTitle, "Device identity"))
		if height >= 10 && width >= 36 {
			rows = append(rows, "", m.paint(styleMuted, "Use an 8-digit TAC or 15-digit IMEI."), "")
		}
	}
	if height >= 3 || f.status == "" {
		rows = append(rows, pair(m.paint(styleAccent, "TAC or IMEI"), m.paint(styleMuted, kind), width))
	}
	rows = append(rows, input)
	if f.status != "" {
		rows = append(rows, m.wrapText(styleWarn, f.status, width)...)
	}
	if height >= 13 {
		rows = append(rows, "", m.rule(width))
	}
	if width < 30 {
		rows = append(rows, m.paint(styleTitle, factor))
	} else {
		rows = append(rows, pair(m.paint(styleMuted, "Form factor"), m.paint(styleTitle, factor), width))
	}
	if f.operation == downloadOperation {
		if height >= 14 {
			rows = append(rows, "", m.heading("Source", width))
			rows = append(rows, m.field("Method", f.source(), width)...)
		}
		rows = append(rows, m.field("SM-DP+", cmp.Or(f.host, "Card default"), width)...)
		if len(rows)+1 < height {
			rows = append(rows, "")
		}
		rows = append(rows, m.paint(styleAccent, "F3")+"  Edit activation details")
	}
	return rows
}

type activationField struct {
	label, hint, placeholder string
}

func (m *model) downloadFields(width, height int) []string {
	f := m.install
	form := &f.form
	fields := [downloadFieldCount]activationField{
		hostField:         {"SM-DP+ address", "", "smdp.example.com"},
		matchingField:     {"Activation code", "Matching ID", "Operator token or full LPA code"},
		confirmationField: {"Confirmation code", "Optional", "Ask if required"},
	}
	if ac := form.payload; ac != nil && ac.ConfirmationCodeRequired && strings.EqualFold(strings.TrimSpace(form.host), ac.SMDP.Host) {
		fields[confirmationField].hint = "Required"
	}
	if f.operation == rpmOperation {
		fields[hostField].placeholder = "Leave blank to use the default SM-DP+"
	}
	count := f.fieldCount()
	var rows []string
	if f.status != "" && height > 1 {
		warning := m.wrapText(styleWarn, f.status, width)
		rows = append(rows, warning[:min(len(warning), max(1, height-2*count))]...)
	}
	room := height - len(rows)
	if room < 2*count {
		// On very short screens keep the edited field and its label together.
		if room > 1 {
			rows = append(rows, m.paint(styleAccent, fields[form.focus].label))
		}
		i := form.focus
		return append(rows, m.editBox(form.display(i, width), fields[i].placeholder, width, true))
	}
	if room >= 2*count+4 {
		title := m.paint(styleTitle, "Activation details")
		if f.status == "" && room >= 2*count+7 && width >= 38 {
			rows = append(rows, title, "", m.paint(styleMuted, "Paste an LPA code or enter the fields."), "")
		} else {
			rows = append(rows, title)
		}
	}
	spaced := height-len(rows) >= 3*count-1
	for i := range count {
		if spaced && i != 0 {
			rows = append(rows, "")
		}
		focused := i == form.focus
		label := fields[i].label
		if focused {
			label = m.paint(styleAccent, label)
		}
		if width >= 32 {
			label = pair(label, m.paint(styleMuted, fields[i].hint), width)
		}
		rows = append(rows, label, m.editBox(form.display(i, width), fields[i].placeholder, width, focused))
	}
	if f.operation == downloadOperation {
		if height-len(rows) >= 2 {
			rows = append(rows, "")
		}
		rows = append(rows, m.paint(styleAccent, "F3")+"  Use default SM-DP+")
	}
	return rows
}

func (f *downloadForm) display(index, width int) string {
	switch index {
	case hostField:
		// Also mask malformed and partially typed LPA codes in the host field.
		if strings.Contains(f.host, "$") || strings.HasPrefix(strings.ToUpper(strings.TrimSpace(f.host)), "LPA:") {
			return masked(f.host, width)
		}
		return f.host
	case matchingField:
		return masked(f.matching, width)
	default:
		return masked(f.confirmation, width)
	}
}

// Each segment corresponds to an actual protocol stage. The server does not
// report a total number of bytes for the download.
func (m *model) installProgress(width, height int) []string {
	f := m.install
	stages := [...]struct {
		stage lpa.DownloadStage
		task  string
	}{
		{lpa.DownloadStageAuthenticateClient, "Authenticate"},
		{lpa.DownloadStagePrepareDownload, "Prepare download"},
		{lpa.DownloadStageInstall, "Install on card"},
	}
	index := -1
	for i, s := range stages {
		if s.stage == f.stage {
			index = i
			break
		}
	}
	if index < 0 || height == 1 {
		return []string{m.paint(styleAccent, cmp.Or(clean(f.status), string(f.stage)))}
	}

	segment := max(1, (min(width, 62)-2)/len(stages))
	var bar, tasks []string
	for i, s := range stages {
		role, glyph, icon, state := styleMuted, "░", "○", "Waiting"
		if i < index {
			role, glyph, icon, state = styleGood, "█", "✓", "Done"
		} else if i == index {
			role, glyph, icon, state = styleAccent, "▓", "›", "In progress"
		}
		bar = append(bar, m.paint(role, strings.Repeat(glyph, segment)))
		tasks = append(tasks, m.paint(role, pair(icon+"  "+s.task, state, width)))
	}
	lines := []string{m.paint(styleTitle, string(f.stage))}
	if f.status != "" {
		lines = append(lines, m.paint(styleAccent, clean(f.status)))
	}
	if height >= 12 && width >= 34 {
		lines = append(lines, "")
		if f.host != "" || f.operation == downloadOperation {
			lines = append(lines, pair(m.paint(styleMuted, "SM-DP+"), clip(clean(cmp.Or(f.host, "Card default")), max(1, width-9)), width), "")
		}
	}
	lines = append(lines, strings.Join(bar, " "))
	if height < 10 || width < 34 {
		lines = append(lines, m.paint(styleMuted, fmt.Sprintf("Stage %d of %d", index+1, len(stages))))
		if f.host != "" {
			lines = append(lines, m.field("SM-DP+", f.host, width)...)
		}
		return lines
	}
	lines = append(lines, "")
	for i, task := range tasks {
		if height >= 16 && i != 0 {
			lines = append(lines, "")
		}
		lines = append(lines, task)
	}
	if f.profile.Name != "" {
		lines = append(lines, "", m.heading("Profile", width))
		lines = append(lines, m.field("Name", f.profile.Name, width)...)
		lines = append(lines, m.field("ICCID", f.profile.ICCID, width)...)
	} else if f.operation == downloadOperation {
		lines = append(lines, "", m.heading("Source", width), m.paint(styleMuted, f.source()))
	}
	return lines
}

// Keep the credential prompt distinct from the form that started the download.
func (m *model) installCodePrompt(width, height int) []string {
	f := m.install
	title, hint := "Confirmation code required", "Enter the confirmation code supplied by your operator."
	if f.page == matchingPage {
		title, hint = "Activation code required", "Enter the matching ID from your operator to retry this order."
	}
	bordered := width >= 34 && height >= 9
	inside := width
	if bordered {
		inside = min(52, width-6)
	}
	mask := masked(f.input, inside)
	if height == 1 {
		return []string{m.inputLine(mask, inside)}
	}
	rows := []string{m.paint(styleTitle, title), m.inputLine(mask, inside)}
	if f.status != "" {
		rows = append(rows, m.paint(styleWarn, clean(f.status)))
	}
	if height >= 5 {
		rows = append(rows, " ")
		rows = append(rows, strings.Split(ansi.Wrap(hint, inside, ""), "\n")...)
	}
	if f.profile.Name != "" && len(rows)+4 < height {
		rows = append(rows, "", pair(m.paint(styleTitle, clean(f.profile.Name)), m.paint(styleMuted, iccidTail(f.profile.ICCID)), inside))
	}
	if !bordered || len(rows)+2 > height {
		return rows
	}
	indent := strings.Repeat(" ", (width-inside-4)/2)
	box := make([]string, min(2, (height-len(rows)-2)/2))
	box = append(box, indent+m.paint(styleRule, "╭"+strings.Repeat("─", inside+2)+"╮"))
	for _, row := range rows {
		box = append(box, indent+m.paint(styleRule, "│ ")+fit(row, inside)+m.paint(styleRule, " │"))
	}
	return append(box, indent+m.paint(styleRule, "╰"+strings.Repeat("─", inside+2)+"╯"))
}
