package settings

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	// The distroless image has no zone database, so time_zone needs this one.
	_ "time/tzdata"
)

// The catalog: every setting, grouped by topic. A Name is the settings table
// key, so it never changes once released. Each setting also goes in
// .env.example with a short comment.

// Site.
var (
	SiteName        = define(spec[string]{Name: "site_name", Env: "SITE_NAME", Default: "Statusly", Check: siteName})
	PublicURL       = define(spec[string]{Name: "public_url", Env: "PUBLIC_URL", Check: httpURL})
	DefaultLanguage = define(spec[string]{Name: "default_language", Env: "DEFAULT_LANGUAGE", Default: "nl", Options: []string{"nl", "en", "de"}})
	TimeZone        = define(spec[string]{Name: "time_zone", Env: "TIME_ZONE", Default: "Europe/Amsterdam", Check: timeZone})
	// NoIndex asks search engines not to index the site.
	NoIndex = define(spec[bool]{Name: "noindex", Env: "NOINDEX"})
)

// Accounts.
var (
	// SignupOpen lets anyone make an account. Off by default, because one
	// instance is shared by everyone who can reach it.
	SignupOpen = define(spec[bool]{Name: "signup_open", Env: "SIGNUP_OPEN"})
)

// Updates.
var (
	// UpdateCheck lets the master ask GitHub for the newest release, to
	// show admins when an update is out (see package updates).
	UpdateCheck = define(spec[bool]{Name: "update_check", Env: "UPDATE_CHECK", Default: true})
)

// Email, sent over SMTP. Email counts as set up once smtp_host and
// smtp_from are filled in.
var (
	// SMTPHost is the mail server's host name, without a port.
	SMTPHost = define(spec[string]{Name: "smtp_host", Env: "SMTP_HOST", Check: hostName})
	SMTPPort = define(spec[int]{Name: "smtp_port", Env: "SMTP_PORT", Default: 587, Check: portNumber})
	// SMTPUsername and SMTPPassword sign in to the server. An empty
	// username sends mail without signing in.
	SMTPUsername = define(spec[string]{Name: "smtp_username", Env: "SMTP_USERNAME"})
	SMTPPassword = define(spec[string]{Name: "smtp_password", Env: "SMTP_PASSWORD", Secret: true})
	// SMTPFrom is the sender's address. The site name is its display name.
	SMTPFrom = define(spec[string]{Name: "smtp_from", Env: "SMTP_FROM", Check: emailAddress})
	// SMTPTLS is how the connection is encrypted: starttls upgrades a plain
	// connection (usually port 587), tls starts encrypted (usually port 465),
	// none sends everything in the clear.
	SMTPTLS = define(spec[string]{Name: "smtp_tls", Env: "SMTP_TLS", Default: "starttls", Options: []string{"starttls", "tls", "none"}})
)

// Operations.
var (
	LogLevel = define(spec[string]{Name: "log_level", Env: "LOG_LEVEL", Default: "info", Options: []string{"debug", "info", "warn", "error"}})
	// CheckConcurrency is how many checks one backend runs at once. Checks
	// mostly wait on the network, so this is well above the CPU count.
	CheckConcurrency = define(spec[int]{Name: "check_concurrency", Env: "CHECK_CONCURRENCY", Default: 32, Check: checkConcurrency})
)

// Web push.
var (
	// VAPIDPrivateKey signs every web push (RFC 8292): a P-256 private key,
	// base64url without padding. serve generates one on first start. The
	// public key, which browsers subscribe with, is derived from it, so the
	// two can't drift apart. A new key cuts off every subscribed device.
	VAPIDPrivateKey = define(spec[string]{Name: "vapid_private_key", Env: "VAPID_PRIVATE_KEY", Secret: true, Check: vapidKey})
)

// Instance identity.
var (
	// InstanceKey is the instance's Ed25519 private key (its 32-byte seed),
	// base64url without padding. serve generates one on first start, and an
	// export carries it. Agents keep the public key and follow a move only
	// when it is signed with this key, so a new key cuts every agent off
	// from following the next move.
	InstanceKey = define(spec[string]{Name: "instance_key", Env: "INSTANCE_KEY", Secret: true, Check: instanceKey})
)

// Data retention. Housekeeping jobs prune what is older.
var (
	// RetentionRawDays is how long every single check result is kept. The
	// 24-hour stats need a day of them; the minimum of 3 days leaves room
	// for results that are recorded late to be rolled up.
	RetentionRawDays = define(spec[int]{Name: "retention_raw_days", Env: "RETENTION_RAW_DAYS", Default: 14, Check: daysBetween(3, 365)})
	// RetentionRollupDays is how long the hourly and daily rollups are
	// kept. The 90-day stats need at least 90 days of them.
	RetentionRollupDays = define(spec[int]{Name: "retention_rollup_days", Env: "RETENTION_ROLLUP_DAYS", Default: 400, Check: daysBetween(90, 3650)})
)

// Scheduled exports: a full export file written on a schedule into the
// export directory, next to the nightly database dumps (see package
// transfer).
var (
	// ExportSchedule is how often a scheduled export is written.
	ExportSchedule = define(spec[string]{Name: "export_schedule", Env: "EXPORT_SCHEDULE", Default: "off", Options: []string{"off", "daily", "weekly"}})
	// ExportTime is when it is written, HH:MM in time_zone.
	ExportTime = define(spec[string]{Name: "export_time", Env: "EXPORT_TIME", Default: "04:00", Check: clockTime})
	// ExportKeep is how many scheduled export files are kept on the server.
	// Copies in the offsite bucket are never removed.
	ExportKeep = define(spec[int]{Name: "export_keep", Env: "EXPORT_KEEP", Default: 7, Check: between(1, 365)})
	// ExportIncludeHistory puts the history in scheduled exports, as the
	// export on the transfer page does by default.
	ExportIncludeHistory = define(spec[bool]{Name: "export_include_history", Env: "EXPORT_INCLUDE_HISTORY", Default: true})
	// ExportPassphrase encrypts every scheduled export. Required while the
	// schedule is on; keep it in the password manager next to .env.
	ExportPassphrase = define(spec[string]{Name: "export_passphrase", Env: "EXPORT_PASSPHRASE", Secret: true, Check: exportPassphrase})
)

// MinExportPassphrase is the shortest export passphrase, in characters. It
// matches transfer.MinPassphrase, which imports this package.
const MinExportPassphrase = 12

func siteName(s string) error {
	switch n := utf8.RuneCountInString(strings.TrimSpace(s)); {
	case n == 0:
		return errors.New("can't be empty")
	case n > 100:
		return errors.New("is longer than 100 characters")
	}
	return nil
}

func httpURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be a full http:// or https:// address")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("must not have a user, query or fragment")
	}
	return nil
}

func timeZone(s string) error {
	if s == "" || s == "Local" {
		return errors.New("must be an IANA time zone such as Europe/Amsterdam")
	}
	if _, err := time.LoadLocation(s); err != nil {
		return errors.New("must be an IANA time zone such as Europe/Amsterdam")
	}
	return nil
}

// hostName accepts a host name or IP address without a port, or nothing.
func hostName(s string) error {
	if s == "" || net.ParseIP(s) != nil {
		return nil
	}
	valid := len(s) <= 253 && !strings.HasPrefix(s, ".") && !strings.HasPrefix(s, "-")
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '.' && r != '-' && r != '_' {
			valid = false
		}
	}
	if !valid {
		return errors.New("must be a host name such as smtp.example.com, without a port")
	}
	return nil
}

func portNumber(n int) error {
	if n < 1 || n > 65535 {
		return errors.New("must be between 1 and 65535")
	}
	return nil
}

func checkConcurrency(n int) error {
	if n < 1 || n > 1000 {
		return errors.New("must be between 1 and 1000")
	}
	return nil
}

// emailAddress accepts a bare address such as status@example.com, or nothing.
func emailAddress(s string) error {
	if s == "" {
		return nil
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || a.Name != "" {
		return errors.New("must be an email address such as status@example.com, without a name")
	}
	return nil
}

// vapidKey accepts a P-256 private key as base64url without padding, or
// nothing (not generated yet).
func vapidKey(s string) error {
	if s == "" {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		_, err = ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	}
	if err != nil {
		return errors.New("must be a P-256 private key, base64url without padding")
	}
	return nil
}

// instanceKey accepts an Ed25519 seed as base64url without padding, or
// nothing (not generated yet).
func instanceKey(s string) error {
	if s == "" {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(raw) != ed25519.SeedSize {
		return errors.New("must be a 32-byte Ed25519 seed, base64url without padding")
	}
	return nil
}

func daysBetween(lo, hi int) func(int) error {
	return func(n int) error {
		if n < lo || n > hi {
			return fmt.Errorf("must be between %d and %d days", lo, hi)
		}
		return nil
	}
}

// clockTime takes a time of day as HH:MM, 24-hour.
func clockTime(s string) error {
	if _, err := time.Parse("15:04", s); err != nil || len(s) != 5 {
		return errors.New("must be a time such as 04:00 (HH:MM, 24-hour)")
	}
	return nil
}

func between(lo, hi int) func(int) error {
	return func(n int) error {
		if n < lo || n > hi {
			return fmt.Errorf("must be between %d and %d", lo, hi)
		}
		return nil
	}
}

// exportPassphrase takes no passphrase (the schedule is then off) or one of
// at least MinExportPassphrase characters.
func exportPassphrase(s string) error {
	if s != "" && utf8.RuneCountInString(s) < MinExportPassphrase {
		return fmt.Errorf("must be at least %d characters", MinExportPassphrase)
	}
	return nil
}
