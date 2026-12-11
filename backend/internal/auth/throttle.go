package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/clientip"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Login throttling. Every sign-in writes a row to login_attempts before the
// password is checked; a success or a refusal removes it again, so the
// rows left are failures (and sign-ins still running). Past a limit in the
// window, POST /api/auth/login answers 429 with Retry-After until enough
// rows have aged out. The counts live in Postgres, so they hold across
// restarts and across backends.
const (
	// LoginWindow is the sliding window the limits count in.
	LoginWindow = 15 * time.Minute
	// loginLimitEmail is how many failed sign-ins one email may have in
	// the window, from any IP; the next one gets 429.
	loginLimitEmail = 10
	// loginLimitIP is the same per client IP, over all emails. It is
	// higher, because an office or a carrier can put many people behind
	// one address.
	loginLimitIP = 50
)

// errThrottled means a sign-in is over a limit. retryAfter is how long
// until the next one may go through.
type errThrottled struct {
	retryAfter time.Duration
}

func (e errThrottled) Error() string {
	return fmt.Sprintf("auth: too many sign-in attempts, retry after %s", e.retryAfter)
}

// throttleKey is the email as the limits see it: lowercased and trimmed
// like normalizeEmail, cut to the longest valid address, so a huge body
// can't make huge rows.
func throttleKey(email string) string {
	if len(email) > maxEmailLength {
		email = strings.ToValidUTF8(email[:maxEmailLength], "")
	}
	return email
}

// beginLogin records a sign-in for email and the request's client IP and
// checks the limits. Over a limit, it removes the row again and returns
// errThrottled. The row is written before the check, so concurrent
// sign-ins see each other and a burst can't slip past the limit.
func (a *Auth) beginLogin(ctx context.Context, r *http.Request, email string) error {
	now := a.now()
	email = throttleKey(email)
	var ip *netip.Addr
	if addr, ok := clientip.From(r); ok {
		ip = &addr
	}
	id, err := a.q.RecordLoginAttempt(ctx, store.RecordLoginAttemptParams{Email: email, Ip: ip, AttemptedAt: now})
	if err != nil {
		return fmt.Errorf("record login attempt: %w", err)
	}
	since := now.Add(-LoginWindow)

	byEmail, err := a.q.RecentLoginAttemptsByEmail(ctx, store.RecentLoginAttemptsByEmailParams{
		Email: email, Since: since, ExcludeID: id, MaxRows: loginLimitEmail,
	})
	if err != nil {
		return fmt.Errorf("count login attempts by email: %w", err)
	}
	until := blockedUntil(byEmail, loginLimitEmail)

	if ip != nil {
		byIP, err := a.q.RecentLoginAttemptsByIP(ctx, store.RecentLoginAttemptsByIPParams{
			Ip: ip, Since: since, ExcludeID: id, MaxRows: loginLimitIP,
		})
		if err != nil {
			return fmt.Errorf("count login attempts by ip: %w", err)
		}
		if t := blockedUntil(byIP, loginLimitIP); t.After(until) {
			until = t
		}
	}

	if until.IsZero() {
		return nil
	}
	// A refused sign-in isn't counted, so hammering the endpoint doesn't
	// push the end of the block further out.
	if err := a.q.DeleteLoginAttempt(ctx, id); err != nil {
		return fmt.Errorf("delete login attempt: %w", err)
	}
	return errThrottled{retryAfter: until.Sub(now)}
}

// blockedUntil returns when the next sign-in may go through, given the
// other attempts in the window (newest first, at most limit of them), or
// the zero time when it may go through now. With limit attempts already
// in the window, the next one waits until the oldest of them ages out.
func blockedUntil(recent []time.Time, limit int) time.Time {
	if len(recent) < limit {
		return time.Time{}
	}
	return recent[limit-1].Add(LoginWindow)
}

// loginSucceeded clears the attempts of the email that signed in, this
// one included, so a typo or two don't follow the user around. Other
// emails keep theirs, and so does the client IP for them. A failure only
// leaves the rows to age out, so it is logged, not returned.
func (a *Auth) loginSucceeded(ctx context.Context, email string) {
	if err := a.q.DeleteLoginAttemptsByEmail(ctx, throttleKey(email)); err != nil {
		a.log.WarnContext(ctx, "could not clear login attempts", "error", err)
	}
}

// writeThrottled answers 429 with Retry-After in whole seconds, rounded up.
func writeThrottled(w http.ResponseWriter, e errThrottled) {
	secs := int64((e.retryAfter + time.Second - 1) / time.Second)
	w.Header().Set("Retry-After", strconv.FormatInt(max(secs, 1), 10))
	writeError(w, http.StatusTooManyRequests, apiError{
		Error: "Too many sign-in attempts. Wait a few minutes and try again.",
		Code:  "too_many_attempts",
	})
}

// PruneLoginAttempts deletes attempts older than the window, which no
// limit counts any more. The prune_login_attempts housekeeping job runs it.
func (a *Auth) PruneLoginAttempts(ctx context.Context) error {
	n, err := a.q.PruneLoginAttempts(ctx, a.now().Add(-LoginWindow))
	if err != nil {
		return fmt.Errorf("prune login attempts: %w", err)
	}
	if n > 0 {
		a.log.InfoContext(ctx, "pruned login attempts", "rows", n)
	}
	return nil
}
