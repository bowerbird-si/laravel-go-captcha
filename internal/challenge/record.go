package challenge

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"
)

// Version is the record encoding's version. Records are compared as raw
// bytes, so the encoding must stay stable within a version.
const Version = 1

// Mode is how a challenge reaches the client.
type Mode string

const (
	// Session challenges are found through the visitor's session.
	Session Mode = "session"
	// Keyed challenges are found through the id the client sends back.
	Keyed Mode = "keyed"
)

// State is where a challenge is in its life.
type State string

const (
	// StateOpen challenges may still be answered.
	StateOpen State = "open"
	// StateConsumed challenges were answered correctly once.
	StateConsumed State = "consumed"
	// StateExhausted challenges used up their attempts.
	StateExhausted State = "exhausted"
)

// Unlimited is the attempt limit of a challenge that may be retried until it
// is answered correctly.
const Unlimited = 0

// Record is a challenge as the store keeps it. The answer itself is never
// stored: only its verifier.
type Record struct {
	V         int    `json:"v"`
	ID        string `json:"id"`
	Mode      Mode   `json:"mode"`
	Profile   string `json:"profile"`
	Verifier  []byte `json:"verifier"`
	Sensitive bool   `json:"sensitive"`
	// Max is the attempt limit, or Unlimited.
	Max int `json:"max"`
	// Used counts the committed wrong attempts.
	Used int `json:"used"`
	// Deadline is when the challenge expires, in Unix milliseconds. It never
	// moves.
	Deadline int64 `json:"deadline"`
	State    State `json:"state"`
}

// NewID returns a fresh challenge id: 128 random bits, base64url without
// padding (22 characters).
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("challenge: reading random bytes: %v", err))
	}

	return base64.RawURLEncoding.EncodeToString(b[:])
}

// ValidID reports whether id has the shape of a challenge id, so a client's
// value is never used as a store key unchecked.
func ValidID(id string) bool {
	if len(id) != 22 {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(id)

	return err == nil && len(decoded) == 16
}

// encode returns the record's stable encoding.
func (r Record) encode() ([]byte, error) {
	return json.Marshal(r)
}

func decodeRecord(raw []byte) (Record, error) {
	var r Record
	if err := json.Unmarshal(raw, &r); err != nil {
		return r, fmt.Errorf("challenge: decoding a record: %w", err)
	}
	if r.V != Version {
		return r, fmt.Errorf("challenge: record version %d, want %d", r.V, Version)
	}

	if !ValidID(r.ID) || r.Deadline == 0 || len(r.Verifier) != sha256.Size {
		return r, fmt.Errorf("challenge: malformed record id, deadline, or verifier")
	}
	switch r.State {
	case StateOpen, StateConsumed, StateExhausted:
	default:
		return r, fmt.Errorf("challenge: unknown record state")
	}
	atLimit := r.Max != Unlimited && r.Used == r.Max
	if r.Max < 0 || r.Used < 0 || (r.Max != Unlimited && r.Used > r.Max) ||
		atLimit != (r.State == StateExhausted) {
		return r, fmt.Errorf("challenge: malformed record attempt counters")
	}

	return r, nil
}

// remaining returns the time left before the record's deadline at now.
func (r Record) remaining(now time.Time) time.Duration {
	return time.UnixMilli(r.Deadline).Sub(now)
}
