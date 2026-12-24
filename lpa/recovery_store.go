package lpa

import (
	"context"
	"time"
)

// RecoveryRecord identifies a deleted Profile the original eUICC may recover.
// ExpiresAt is the absolute validity limit supplied by the SM-DP+.
type RecoveryRecord struct {
	EID         string    `json:"eid"`
	ICCID       string    `json:"iccid"`
	SMDPAddress string    `json:"smdp_address"`
	AllowedCI   []byte    `json:"allowed_ci,omitempty"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// RecoveryStore persists the old device's recovery information across resets.
// Load returns stored records including expired ones so the LPA can remove them.
type RecoveryStore interface {
	Save(context.Context, RecoveryRecord) error
	Load(ctx context.Context, eid, iccid string) (RecoveryRecord, error)
	Remove(ctx context.Context, eid, iccid string) error
}
