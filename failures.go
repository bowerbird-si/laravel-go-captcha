package captcha

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/date"

	"github.com/bowerbird-si/laravel-go-captcha/internal/challenge"
)

func (c *Captcha) withFailureReservation(ctx context.Context, profile string, check func() (Verdict, error)) (Verdict, error) {
	if c.cfg.Failures == 0 {
		return check()
	}
	ch, err := c.challengeCache(ctx)
	if err != nil {
		return Verdict{}, err
	}

	// rate can take a unit but cannot return just one. Use the challenge
	// cache's atomic counters, with a separate key per minute so a late
	// refund can only affect the window that admitted the check.
	sum := sha256.Sum256([]byte(profile + ":" + client(ctx)))
	minute := date.Now(ctx).Truncate(time.Minute)
	key := fmt.Sprintf("captcha:fail:%x:%d", sum[:16], minute.Unix())
	reserveCtx, cancel := cacheContext(ctx)
	total, err := ch.IncrementOrAdd(reserveCtx, key, 1, time.Minute)
	cancel()
	if err != nil {
		return Verdict{}, err
	}

	refunded := false
	refund := func() error {
		if refunded {
			return nil
		}
		// The decrement can commit even when it returns an error.
		refunded = true
		// A canceled check can still owe its reservation back. Increment on
		// a missing key does nothing, so a refund can't recreate a window.
		refundCtx, cancel := cacheContext(context.WithoutCancel(ctx))
		defer cancel()
		_, _, err := ch.Increment(refundCtx, key, -1)
		if err != nil {
			slog.WarnContext(ctx, "captcha: could not return a failure quota reservation", "profile", profile, "error", err)
		}
		return err
	}
	if total > int64(c.cfg.Failures) {
		refund()
		return Verdict{}, ErrTooManyFailures
	}

	v, err := check()
	if _, uncertain := errors.AsType[*challenge.SwapError](err); !uncertain && v.Kind != Wrong {
		if refundErr := refund(); refundErr != nil && err == nil && v.Kind == Passed {
			return Verdict{}, refundErr
		}
	}

	return v, err
}
