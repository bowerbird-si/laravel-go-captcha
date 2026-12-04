package challenge

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"time"
	"unicode/utf8"
)

// Store is what the challenge state machine needs from a cache: raw reads,
// add-if-absent, replace, and an atomic compare-and-swap. Expired entries
// read as missing.
type Store interface {
	Get(ctx context.Context, key string) ([]byte, error)
	Add(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error)
	Put(ctx context.Context, key string, value []byte, ttl time.Duration) error
	CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error)
}

// Kind is the outcome of a check.
type Kind int

const (
	// Missing: no open challenge (never issued, expired and evicted, already
	// passed, or replaced by a newer image).
	Missing Kind = iota
	// Passed: the answer was correct, and this check consumed the challenge.
	Passed
	// Wrong: the answer was wrong; Verdict.Remaining says how many attempts
	// are left, or -1 when unlimited.
	Wrong
	// Exhausted: the challenge has no attempts left.
	Exhausted
	// Expired: the challenge was found after its deadline.
	Expired
	// ProfileMismatch: a keyed challenge was found, issued for another profile.
	ProfileMismatch
)

func (k Kind) String() string {
	return [...]string{"missing", "passed", "wrong", "exhausted", "expired", "profile mismatch"}[k]
}

// Verdict is the committed outcome of a check.
type Verdict struct {
	Kind Kind
	// Remaining is the attempts left after a Wrong verdict, or -1 when the
	// challenge allows unlimited attempts.
	Remaining int
	stale     bool
}

// Stale reports whether the session named a different generation.
func (v Verdict) Stale() bool { return v.stale }

// ErrContended is returned when other checks kept changing the challenge, so
// this check couldn't commit a decision. The form fails closed.
var ErrContended = errors.New("captcha: the challenge kept changing while it was checked; try again")

// SwapError means a swap may have committed even though the check returned an error.
type SwapError struct{ Cause error }

func (e *SwapError) Error() string { return e.Cause.Error() }
func (e *SwapError) Unwrap() error { return e.Cause }

// MaxSwaps is how many times a check tries to commit its decision.
const MaxSwaps = 8

// Expect is what a check requires of the challenge it finds.
type Expect struct {
	Mode    Mode
	Profile string
	// ID is the keyed lookup id or the session's generation marker, if any.
	ID string
}

// Issue describes a challenge to store.
type Issue struct {
	Mode      Mode
	Profile   string
	Answer    string
	Sensitive bool
	Max       int
	Lifetime  time.Duration
}

// ErrExists is returned when a keyed challenge's key is already taken.
var ErrExists = errors.New("challenge: a challenge with this id already exists")

// Create stores a new challenge under keyFor(its id) and returns its record.
// Keyed challenges are added only if the key is free; session challenges
// replace the previous one for the same session and profile.
func Create(ctx context.Context, store Store, keyFor func(id string) string, appKey []byte, in Issue, now time.Time) (Record, error) {
	if in.Lifetime <= 0 {
		return Record{}, fmt.Errorf("challenge: lifetime %v must be positive", in.Lifetime)
	}
	normalized, ok := Normalize(in.Answer, in.Sensitive)
	if !ok {
		switch {
		case len(in.Answer) > MaxAnswerBytes:
			return Record{}, fmt.Errorf("challenge: the answer is longer than %d bytes", MaxAnswerBytes)
		case !utf8.ValidString(in.Answer):
			return Record{}, errors.New("challenge: the answer contains invalid UTF-8")
		default:
			return Record{}, errors.New("challenge: the answer contains the Unicode replacement character (U+FFFD)")
		}
	}
	r := Record{
		V:         Version,
		ID:        NewID(),
		Mode:      in.Mode,
		Profile:   in.Profile,
		Sensitive: in.Sensitive,
		Max:       in.Max,
		Deadline:  now.Add(in.Lifetime).UnixMilli(),
		State:     StateOpen,
	}
	r.Verifier = Verifier(appKey, r.ID, r.Profile, normalized)
	raw, err := r.encode()
	if err != nil {
		return Record{}, err
	}
	if in.Mode == Keyed {
		added, err := store.Add(ctx, keyFor(r.ID), raw, in.Lifetime)
		if err != nil {
			return Record{}, err
		}
		if !added {
			return Record{}, ErrExists
		}

		return r, nil
	}

	return r, store.Put(ctx, keyFor(r.ID), raw, in.Lifetime)
}

// Check answers the challenge stored under key and commits the decision with
// a compare-and-swap, so at most one check passes and every reported decision
// was counted. A decision whose swap lost is never reported: the check reads
// the record again and decides afresh. keys are the application keys, newest
// first. now returns the current time.
func Check(ctx context.Context, store Store, key string, keys [][]byte, want Expect, answer string, now func() time.Time) (Verdict, error) {
	for attempt := range MaxSwaps {
		if attempt > 0 {
			if err := backOff(ctx, attempt); err != nil {
				return Verdict{}, err
			}
		}
		if err := ctx.Err(); err != nil {
			return Verdict{}, err
		}
		raw, err := store.Get(ctx, key)
		if err != nil {
			return Verdict{}, err
		}
		if raw == nil {
			return Verdict{Kind: Missing}, nil
		}
		r, err := decodeRecord(raw)
		if err != nil {
			return Verdict{}, err
		}
		if want.Mode == Keyed && want.ID != "" && r.ID != want.ID {
			return Verdict{}, errors.New("challenge: record id differs from its lookup id")
		}
		if r.Mode != want.Mode {
			return Verdict{Kind: Missing}, nil
		}
		if want.ID != "" && r.ID != want.ID {
			return Verdict{Kind: Missing, stale: true}, nil
		}
		if r.Profile != want.Profile {
			if r.Mode == Keyed {
				return Verdict{Kind: ProfileMismatch}, nil
			}

			return Verdict{Kind: Missing}, nil
		}
		if want.Mode == Session && want.ID == "" {
			want.ID = r.ID
		}
		if r.State != StateOpen {
			if r.State == StateExhausted {
				return Verdict{Kind: Exhausted}, nil
			}
			return Verdict{Kind: Missing}, nil
		}
		at := now()
		ttl := r.remaining(at)
		if ttl <= 0 {
			return Verdict{Kind: Expired}, nil
		}

		next := r
		verdict := Verdict{Kind: Passed}
		if Matches(keys, r.Verifier, r.ID, r.Profile, answer, r.Sensitive) {
			next.State = StateConsumed
		} else {
			if next.Used < math.MaxInt {
				next.Used++
			}
			verdict = Verdict{Kind: Wrong, Remaining: -1}
			if r.Max != Unlimited {
				verdict.Remaining = max(r.Max-next.Used, 0)
				if verdict.Remaining == 0 {
					next.State = StateExhausted
				}
			}
		}
		encoded, err := next.encode()
		if err != nil {
			return Verdict{}, err
		}
		if err := ctx.Err(); err != nil {
			return Verdict{}, err
		}
		swapped, err := store.CompareAndSwap(ctx, key, raw, encoded, ttl)
		if err != nil {
			return Verdict{}, &SwapError{Cause: err}
		}
		// Once the store confirms a wrong attempt, keep it counted even
		// if the request was canceled while the swap was in flight.
		if err := ctx.Err(); err != nil {
			if !swapped {
				return Verdict{}, err
			}
			if verdict.Kind != Wrong {
				return Verdict{}, &SwapError{Cause: err}
			}
		}
		if swapped {
			return verdict, nil
		}
	}

	return Verdict{}, ErrContended
}

// backOff waits a short, jittered time before the next swap, or returns the
// context's error.
func backOff(ctx context.Context, attempt int) error {
	wait := time.Duration(1<<min(attempt, 5))*time.Millisecond + time.Duration(rand.IntN(1000))*time.Microsecond
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
