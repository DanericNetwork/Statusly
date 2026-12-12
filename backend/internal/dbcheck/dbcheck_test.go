package dbcheck_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/httpcheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/pushcheck"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbcheck"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/discord"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/setup"
)

func newBox(t *testing.T, fill byte) *crypt.Box {
	t.Helper()
	box, err := crypt.New(bytes.Repeat([]byte{fill}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func options(box *crypt.Box) dbcheck.Options {
	checks := check.NewRegistry()
	checks.Register(httpcheck.Type, httpcheck.New("test"))
	checks.Register(pushcheck.Type, pushcheck.New())
	notifiers := notify.NewRegistry()
	notifiers.Register(discord.Type, discord.New("test"))
	return dbcheck.Options{Box: box, Checks: checks, Notifiers: notifiers}
}

func encrypt(t *testing.T, box *crypt.Box, plain, context string) string {
	t.Helper()
	ct, err := box.Encrypt([]byte(plain), context)
	if err != nil {
		t.Fatal(err)
	}
	return ct
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// seed stores one secret of every kind, encrypted with box.
func seed(t *testing.T, pool *pgxpool.Pool, box *crypt.Box) {
	t.Helper()
	exec(t, pool, `INSERT INTO secret_key_check (ciphertext) VALUES ($1)`,
		encrypt(t, box, settings.KeyCheckText, settings.KeyCheckContext))

	setting, _ := json.Marshal(encrypt(t, box, `"hunter2"`, settings.SecretContext("smtp_password")))
	exec(t, pool, `INSERT INTO settings (key, value, encrypted) VALUES ('smtp_password', $1, true)`, setting)

	channel, _ := json.Marshal(map[string]string{
		"url": encrypt(t, box, "https://discord.com/api/webhooks/1/x", notification.SecretContext+"url"),
	})
	exec(t, pool, `INSERT INTO notification_channels (name, type, config, created_at, updated_at)
		VALUES ('Ops', 'discord', $1, now(), now())`, channel)

	httpConfig, _ := json.Marshal(map[string]any{
		"url":        "https://example.com",
		"basic_auth": map[string]string{"username": "u", "password": encrypt(t, box, "pw", monitor.ConfigSecretContext+"basic_auth.password")},
	})
	exec(t, pool, `INSERT INTO monitors (name, type, config, interval_seconds, timeout_seconds, retries,
		status_since, created_at, updated_at) VALUES ('Site', 'http', $1, 60, 10, 0, now(), now(), now())`, httpConfig)

	hash := sha256.Sum256([]byte("token"))
	exec(t, pool, `INSERT INTO monitors (name, type, config, interval_seconds, timeout_seconds, retries,
		status_since, created_at, updated_at, push_token, push_token_hash)
		VALUES ('Cron', 'push', '{}', 60, 10, 0, now(), now(), now(), $1, $2)`,
		encrypt(t, box, "token", monitor.PushTokenContext), hash[:])

	exec(t, pool, `INSERT INTO setup_state (token_ciphertext) VALUES ($1)`,
		encrypt(t, box, "setup", setup.TokenContext))
}

func failed(report dbcheck.Report) map[string]string {
	out := map[string]string{}
	for _, r := range report {
		if !r.OK() {
			out[r.Name] = strings.Join(r.Problems, "; ")
		}
	}
	return out
}

func TestRunPasses(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	box := newBox(t, 1)
	seed(t, pool, box)

	report, err := dbcheck.Run(t.Context(), pool, options(box))
	if err != nil {
		t.Fatal(err)
	}
	if f := failed(report); len(f) > 0 {
		t.Fatalf("failed checks: %v", f)
	}
	var out bytes.Buffer
	if err := report.Write(&out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ok    schema: version ",
		"ok    settings: 1 encrypted setting opens",
		"ok    notification channels: 1 channel checked",
		"ok    monitors: 2 monitors checked",
		"ok    setup token: opens",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
}

func TestRunWrongKey(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	seed(t, pool, newBox(t, 1))

	report, err := dbcheck.Run(t.Context(), pool, options(newBox(t, 2)))
	if err != nil {
		t.Fatal(err)
	}
	f := failed(report)
	for _, name := range []string{"key check", "settings", "notification channels", "monitors", "setup token"} {
		if !strings.Contains(f[name], crypt.ErrDecrypt.Error()) {
			t.Errorf("%s: got %q, want a decrypt error", name, f[name])
		}
	}
	if !strings.Contains(f["monitors"], "push token") || !strings.Contains(f["monitors"], "basic_auth.password") {
		t.Errorf("monitors: got %q, want both secrets named", f["monitors"])
	}
	if _, ok := f["schema"]; ok {
		t.Errorf("schema failed: %s", f["schema"])
	}
}

func TestRunUnknownType(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	box := newBox(t, 1)
	seed(t, pool, box)
	exec(t, pool, `INSERT INTO notification_channels (name, type, config, created_at, updated_at)
		VALUES ('New', 'pigeon', '{}', now(), now())`)

	report, err := dbcheck.Run(t.Context(), pool, options(box))
	if err != nil {
		t.Fatal(err)
	}
	if got := failed(report)["notification channels"]; !strings.Contains(got, `unknown type "pigeon"`) {
		t.Errorf("got %q", got)
	}
}

func TestRunSchemaBehind(t *testing.T) {
	pool := dbtest.UnmigratedDB(t)

	report, err := dbcheck.Run(t.Context(), pool, options(newBox(t, 1)))
	if err != nil {
		t.Fatal(err)
	}
	f := failed(report)
	if !strings.Contains(f["schema"], "version 0, but the newest migration is") {
		t.Errorf("schema: got %q", f["schema"])
	}
	if !strings.Contains(f["secrets"], "not checked") {
		t.Errorf("secrets: got %q", f["secrets"])
	}
	// Reading the version must not create goose's table.
	var exists bool
	if err := pool.QueryRow(t.Context(), `SELECT to_regclass('goose_db_version') IS NOT NULL`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Error("check-db created goose_db_version")
	}
}

func TestRunSchemaAhead(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	exec(t, pool, `INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, true)`)

	report, err := dbcheck.Run(t.Context(), pool, options(newBox(t, 1)))
	if err != nil {
		t.Fatal(err)
	}
	if got := failed(report)["schema"]; !strings.Contains(got, "version 99999 is newer") {
		t.Errorf("schema: got %q", got)
	}
}

func TestRunChangesNothing(t *testing.T) {
	pool := dbtest.EmptyDB(t)

	report, err := dbcheck.Run(t.Context(), pool, options(newBox(t, 1)))
	if err != nil {
		t.Fatal(err)
	}
	// serve would store the key check here; check-db only reports it.
	if got := failed(report)["key check"]; !strings.Contains(got, "none stored") {
		t.Errorf("key check: got %q", got)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM secret_key_check`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("secret_key_check has %d rows, want 0", n)
	}
}
