package sgp22

import (
	"bytes"
	"crypto/sha256"
	"net/url"
	"slices"
)

type EventType int

const (
	EventUnspecified EventType = iota
	EventDownload
	EventRPM
)

// EventEntry identifies a download or management event reported by SM-DS.
type EventEntry struct {
	HashedICCIDs        [][]byte    `json:"hashedIccids,omitempty"`
	Salt                []byte      `json:"salt,omitempty"`
	ServiceProviderName string      `json:"serviceProviderName,omitempty"`
	OperatorID          *OperatorId `json:"operatorId,omitempty"`
	SourceOID           string      `json:"sourceOid,omitempty"`
	EventType           EventType   `json:"eventType,omitempty"`
	EventID             string      `json:"eventId"`
	Address             string      `json:"rspServerAddress"`
}

// MatchesICCID reports whether the event targets the selected profile. An
// event without a target list applies to any profile (SGP.22 §5.9.1).
func (e EventEntry) MatchesICCID(iccid ICCID) bool {
	if len(e.HashedICCIDs) == 0 {
		return true
	}
	digits := iccid.String()
	if len(digits) == 19 {
		digits += "F"
	}
	digest := sha256.Sum256(append([]byte(digits), e.Salt...))
	return slices.ContainsFunc(e.HashedICCIDs, func(hash []byte) bool { return bytes.Equal(hash, digest[:]) })
}

func (e *EventEntry) URL() *url.URL {
	return &url.URL{Scheme: "https", Host: e.Address}
}
