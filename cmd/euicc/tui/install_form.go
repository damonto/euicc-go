package tui

import (
	"errors"
	"net/url"
	"strings"

	tea "charm.land/bubbletea/v2"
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
	// The last parsed or submitted order owns any operator requirements.
	payload *lpa.ActivationCode
}

func isActivationPayload(text string) bool {
	return strings.HasPrefix(text, "LPA:") || strings.HasPrefix(text, "1$")
}

// An activation payload replaces both fields, whether pasted or typed.
// A confirmation code belongs only to one server and matching ID.
func (f *downloadForm) loadPayload(text string) error {
	var ac lpa.ActivationCode
	if ac.UnmarshalText([]byte(text)) != nil {
		*f = downloadForm{host: clean(text)}
		return errors.New("Invalid activation code.")
	}
	if !strings.EqualFold(strings.TrimSpace(f.host), ac.SMDP.Host) || strings.TrimSpace(f.matching) != ac.MatchingID {
		f.confirmation = ""
	}
	f.host, f.matching, f.payload = ac.SMDP.Host, ac.MatchingID, &ac
	return nil
}

func (f *downloadForm) parsePayload() error {
	for _, field := range []string{f.host, f.matching} {
		if text := strings.TrimSpace(field); isActivationPayload(text) {
			return f.loadPayload(text)
		}
	}
	return nil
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
	if *field == value {
		return
	}
	if f.focus == hostField && (f.payload != nil || value == "") && !strings.EqualFold(f.host, value) {
		// Discard the previous order on an address change. A token entered
		// before the first hostname is still part of the unfinished form.
		f.matching, f.payload = "", nil
	}
	if f.focus != confirmationField {
		f.confirmation = ""
	}
	*field = value
}

func (f *downloadForm) paste(text string) error {
	text = strings.TrimSpace(text)
	if f.focus != confirmationField && isActivationPayload(text) {
		return f.loadPayload(text)
	}
	f.setCurrent(*f.current() + clean(text))
	return nil
}

func (f *downloadForm) submit(version lpa.Version, allowDefault bool) (*lpa.ActivationCode, error) {
	if err := f.parsePayload(); err != nil {
		return nil, err
	}
	if allowDefault && f.host == "" && f.matching == "" && f.confirmation == "" {
		return nil, nil
	}
	if strings.TrimSpace(f.host) == "" {
		f.focus = hostField
		return nil, errors.New("Enter the SM-DP+ hostname.")
	}
	ac, err := f.activationCode(version)
	if err == nil {
		f.payload = ac
	}
	return ac, err
}

func (f *installFlow) fieldCount() int {
	if f.operation == rpmOperation {
		return confirmationField // RPM has no confirmation field.
	}
	return downloadFieldCount
}

func (f *installFlow) editActivation(key tea.KeyPressMsg) {
	form := &f.form
	code := shortcutCode(key, 0)
	step := 0
	switch {
	case code == tea.KeyTab || code == tea.KeyDown:
		step = 1
	case shortcutCode(key, tea.ModShift) == tea.KeyTab || code == tea.KeyUp:
		step = -1
	default:
		current := *form.current()
		if value := editText(current, key); value != current {
			form.setCurrent(value)
			f.status = ""
		}
		return
	}
	// Parse a typed LPA code before the operator enters a confirmation code.
	if err := form.parsePayload(); err != nil {
		f.status = err.Error()
		return
	}
	count := f.fieldCount()
	form.focus = (form.focus + step + count) % count
}
