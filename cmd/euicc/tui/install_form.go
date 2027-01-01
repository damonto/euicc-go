package tui

import (
	"cmp"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/damonto/euicc-go/lpa"
)

const (
	hostField = iota
	matchingField
	confirmationField
	downloadFieldCount
)

type downloadForm struct {
	host, matching, confirmation string
	focus                        int
	// Keep the operator's requirements with the server that supplied them.
	payload *lpa.ActivationCode
}

func isActivationPayload(text string) bool {
	return strings.HasPrefix(text, "LPA:") || strings.HasPrefix(text, "1$")
}

func (f *downloadForm) acceptPayload(text string) bool {
	var ac lpa.ActivationCode
	if ac.UnmarshalText([]byte(text)) != nil {
		return false
	}
	f.host, f.matching = ac.SMDP.Host, ac.MatchingID
	f.payload = &ac
	return true
}

func (f *downloadForm) activationCode(version lpa.Version) (*lpa.ActivationCode, error) {
	ac := lpa.ActivationCode{
		SMDP:       &url.URL{Scheme: "https", Host: strings.TrimSpace(f.host)},
		MatchingID: strings.TrimSpace(f.matching),
	}
	if f.payload != nil && strings.EqualFold(f.payload.SMDP.Host, ac.SMDP.Host) {
		if f.payload.MatchingID == ac.MatchingID {
			if f.payload.DeleteNotificationForDC != nil && version != lpa.V3 {
				return nil, errUseV3
			}
			return f.payload, nil
		}
		ac.CIIndicator = f.payload.CIIndicator
		ac.OID = f.payload.OID
		ac.ConfirmationCodeRequired = f.payload.ConfirmationCodeRequired
	}
	if _, err := ac.MarshalText(); err != nil {
		return nil, err
	}
	return &ac, nil
}

func (f *downloadForm) current() *string {
	switch f.focus {
	case matchingField:
		return &f.matching
	case confirmationField:
		return &f.confirmation
	default:
		return &f.host
	}
}

func (f *downloadForm) setCurrent(value string) {
	field := f.current()
	if *field != value && f.focus != confirmationField && *field != "" {
		f.confirmation = ""
	}
	*field = value
}

func (f *downloadForm) paste(text string, status *string) {
	text = strings.TrimSpace(text)
	if f.focus != confirmationField && isActivationPayload(text) {
		previousHost, previousID := f.host, f.matching
		if !f.acceptPayload(text) {
			*f = downloadForm{host: clean(text)}
			*status = "Invalid activation code."
			return
		}
		if previousHost != "" && (!strings.EqualFold(previousHost, f.host) || previousID != f.matching) {
			f.confirmation = ""
		}
	} else {
		f.setCurrent(*f.current() + clean(text))
	}
	*status = ""
}

func (f *downloadForm) submit(flow *installFlow, version lpa.Version) bool {
	for _, value := range []string{f.host, f.matching} {
		if isActivationPayload(value) {
			if !f.acceptPayload(value) {
				flow.status = "Invalid activation code."
				return false
			}
			break
		}
	}
	if flow.operation == rpmOperation && f.host == "" && f.matching == "" && f.confirmation == "" {
		flow.host, flow.activation = "", nil
		return true
	}
	if f.host == "" {
		flow.status = "Enter the SM-DP+ hostname."
		f.focus = hostField
		return false
	}
	ac, err := f.activationCode(version)
	if err != nil {
		flow.status = err.Error()
		return false
	}
	flow.host, flow.activation = ac.SMDP.Host, ac
	return true
}

func (m *model) downloadFields(width, height int) []string {
	f := m.install
	labels := [downloadFieldCount]string{"SM-DP+ address", "Activation Code (matching ID)", "Confirmation Code (optional)"}
	placeholders := [downloadFieldCount]string{"smdp.example.com", "Operator token or full LPA code", "Ask during download if needed"}
	if f.operation == rpmOperation {
		placeholders[hostField] = "Leave empty to use the configured SM-DP+"
	}
	var rows []string
	compact := height < 2*downloadFieldCount+2
	for i, value := range [...]string{f.form.host, f.form.matching, f.form.confirmation} {
		if f.operation == rpmOperation && i == confirmationField {
			break
		}
		if value != "" && (i != hostField || strings.Contains(value, "$") || strings.HasPrefix(value, "LPA:")) {
			value = strings.Repeat("•", min(width, utf8.RuneCountInString(value)))
		}
		focused := i == f.form.focus
		marker, role := "  ", styleMuted
		if focused {
			marker, role = "▸ ", styleAccent
		}
		if value == "" {
			value = m.paint(styleMuted, placeholders[i])
			if focused {
				value = m.paint(styleAccent, "▏") + value
			}
		} else if focused {
			value = m.inputLine(value, max(1, width-4))
		}
		if compact {
			rows = append(rows, m.paint(role, marker+labels[i])+"  "+value)
		} else {
			rows = append(rows, m.paint(role, marker+labels[i]), "  "+m.paint(role, "│ ")+value)
		}
	}
	if f.status != "" {
		rows = append([]string{m.paint(styleWarn, clean(f.status))}, rows...)
	}
	if len(rows) > height {
		first := min(f.form.focus, len(rows)-height)
		if f.status != "" {
			first = 0
		}
		return rows[first : first+height]
	}
	return rows
}

// Each segment corresponds to an actual protocol stage. The server does not
// report a total number of bytes for the download.
func (m *model) installProgress(width, height int) []string {
	f := m.install
	stage := f.stage
	stages := []lpa.DownloadStage{lpa.DownloadStageAuthenticateClient, lpa.DownloadStagePrepareDownload, lpa.DownloadStageInstall}
	index := -1
	for i, s := range stages {
		if s == stage {
			index = i
			break
		}
	}
	if index < 0 {
		return []string{m.paint(styleAccent, clean(f.status))}
	}
	if height < 2 {
		return []string{m.paint(styleAccent, cmp.Or(clean(f.status), string(stage)))}
	}
	segment := max(1, (min(width, 56)-2)/len(stages))
	bar := make([]string, len(stages))
	for i := range stages {
		role, glyph := styleMuted, "░"
		if i < index {
			role, glyph = styleGood, "█"
		} else if i == index {
			role, glyph = styleAccent, "▓"
		}
		bar[i] = m.paint(role, strings.Repeat(glyph, segment))
	}
	lines := []string{m.paint(styleTitle, string(stage)), strings.Join(bar, " "), m.paint(styleMuted, fmt.Sprintf("Stage %d of %d", index+1, len(stages)))}
	if f.status != "" {
		lines = append(lines, clean(f.status))
	}
	if f.host != "" {
		lines = append(lines, m.field("SM-DP+", f.host, width)...)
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
	mask := strings.Repeat("•", min(inside, utf8.RuneCountInString(f.input)))
	rows := []string{m.paint(styleTitle, title), m.inputLine(mask, inside)}
	if f.status != "" {
		rows = append(rows, m.paint(styleWarn, clean(f.status)))
	}
	if height >= 5 {
		rows = append(rows, " ")
		rows = append(rows, strings.Split(ansi.Wrap(hint, inside, ""), "\n")...)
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
