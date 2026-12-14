package transfer

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/httpcheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/pushcheck"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/discord"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/setup"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
)

const testPassphrase = "correct horse battery staple"

func newBox(t *testing.T) *crypt.Box {
	t.Helper()
	box, err := crypt.New(bytes.Repeat([]byte{3}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func source(box *crypt.Box, env map[string]string) Source {
	checks := check.NewRegistry()
	checks.Register(httpcheck.Type, httpcheck.New("test"))
	checks.Register(pushcheck.Type, pushcheck.New())
	notifiers := notify.NewRegistry()
	notifiers.Register(discord.Type, discord.New("test"))
	return Source{Box: box, Checks: checks, Notifiers: notifiers, Getenv: func(k string) string { return env[k] }, Version: "1.2.3"}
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

// seed stores a user with a session, one secret of every kind, a setup
// token and some history.
func seed(t *testing.T, pool *pgxpool.Pool, box *crypt.Box) {
	t.Helper()
	exec(t, pool, `INSERT INTO users (email, password_hash, role) VALUES ('ada@example.com', 'hash', 'admin')`)
	hash := sha256.Sum256([]byte("session"))
	exec(t, pool, `INSERT INTO sessions (token_hash, user_id, expires_at) SELECT $1, id, now() + interval '1 day' FROM users WHERE email = 'ada@example.com'`, hash[:])

	setting, _ := json.Marshal(encrypt(t, box, `"hunter2"`, settings.SecretContext("smtp_password")))
	exec(t, pool, `INSERT INTO settings (key, value, encrypted) VALUES ('smtp_password', $1, true)`, setting)
	exec(t, pool, `INSERT INTO settings (key, value) VALUES ('public_url', '"https://old.example.com"'), ('time_zone', '"UTC"')`)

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

	pushHash := sha256.Sum256([]byte("token"))
	exec(t, pool, `INSERT INTO monitors (name, type, config, interval_seconds, timeout_seconds, retries,
		status_since, created_at, updated_at, push_token, push_token_hash)
		VALUES ('Cron', 'push', '{}', 60, 10, 0, now(), now(), now(), $1, $2)`,
		encrypt(t, box, "token", monitor.PushTokenContext), pushHash[:])

	exec(t, pool, `INSERT INTO setup_state (token_ciphertext, setup_completed_at) VALUES ($1, now())`,
		encrypt(t, box, "setup", setup.TokenContext))

	exec(t, pool, `INSERT INTO status_pages (slug, title, style, theme, show_uptime, show_response_times,
		history_days, published, noindex, password_protected, created_at, updated_at)
		VALUES ('acme', 'Acme', 'bars', 'auto', true, false, 90, true, false, true, now(), now())`)
	exec(t, pool, `INSERT INTO status_page_passwords (status_page_id, label, password, created_at)
		SELECT id, 'Customers', $1, now() FROM status_pages WHERE slug = 'acme'`,
		encrypt(t, box, "open sesame", statuspage.PasswordContext))

	exec(t, pool, `INSERT INTO check_results (monitor_id, checked_at, status, latency_ms, source)
		SELECT m.id, now() - g * interval '1 minute', 'up', 12, 'master'
		FROM monitors m, generate_series(1, 5) g WHERE m.name = 'Site'`)
}

// opened is an export file, decrypted and read.
type opened struct {
	manifest Manifest
	entries  map[string][]byte
	order    []string
}

func (o opened) table(t *testing.T, name string) [][]string {
	t.Helper()
	var td *TableData
	for i := range o.manifest.Tables {
		if o.manifest.Tables[i].Name == name {
			td = &o.manifest.Tables[i]
		}
	}
	if td == nil {
		t.Fatalf("table %s is not in the export", name)
	}
	var all []byte
	for _, p := range td.Parts {
		all = append(all, o.entries[p]...)
	}
	records, err := csv.NewReader(bytes.NewReader(all)).ReadAll()
	if err != nil {
		t.Fatalf("table %s: %v", name, err)
	}
	return records
}

func open(t *testing.T, file []byte, passphrase string) opened {
	t.Helper()
	id, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		t.Fatal(err)
	}
	r, err := age.Decrypt(bytes.NewReader(file), id)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	o := opened{entries: map[string][]byte{}}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		o.entries[h.Name] = data
		o.order = append(o.order, h.Name)
	}
	if err := json.Unmarshal(o.entries[ManifestName], &o.manifest); err != nil {
		t.Fatalf("manifest: %v", err)
	}
	return o
}

func export(t *testing.T, pool *pgxpool.Pool, src Source, history bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	if _, err := Export(t.Context(), pool, src, ExportOptions{Passphrase: testPassphrase, History: history}, &buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestEveryTableIsListed fails when a migration adds a table that is
// neither exported nor excluded in tables.go.
func TestEveryTableIsListed(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	names, err := SchemaTables(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	if unlisted := Unlisted(names); len(unlisted) > 0 {
		t.Errorf("add these tables to Tables or Excluded in internal/transfer/tables.go: %v", unlisted)
	}
	for _, tb := range Tables {
		if !slices.Contains(names, tb.Name) {
			t.Errorf("Tables lists %s, which the schema doesn't have", tb.Name)
		}
		if _, ok := Excluded[tb.Name]; ok {
			t.Errorf("%s is both exported and excluded", tb.Name)
		}
	}
	for name := range Excluded {
		if !slices.Contains(names, name) {
			t.Errorf("Excluded lists %s, which the schema doesn't have", name)
		}
	}
}

func TestUnlisted(t *testing.T) {
	got := Unlisted([]string{"users", "sessions", "brand_new"})
	if !slices.Equal(got, []string{"brand_new"}) {
		t.Errorf("Unlisted = %v, want [brand_new]", got)
	}
}

func TestExportRefusesAnUnlistedTable(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	exec(t, pool, `CREATE TABLE brand_new (id int)`)
	_, err := Export(t.Context(), pool, source(newBox(t), nil), ExportOptions{Passphrase: testPassphrase}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "brand_new") {
		t.Fatalf("err = %v, want one that names brand_new", err)
	}
}

func TestExport(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	box := newBox(t)
	seed(t, pool, box)
	env := map[string]string{
		"SITE_NAME":         "Acme Status",
		"PUBLIC_URL":        "https://status.example.com",
		"VAPID_PRIVATE_KEY": "",
		"SMTP_USERNAME":     "mailer",
	}
	o := open(t, export(t, pool, source(box, env), true), testPassphrase)
	m := o.manifest

	t.Run("manifest", func(t *testing.T) {
		if m.Format != Format || m.FormatVersion != FormatVersion || m.AppVersion != "1.2.3" || !m.History {
			t.Errorf("manifest header = %+v", m)
		}
		if m.SchemaVersion < 24 || m.InstanceID == "" || m.CreatedAt.IsZero() {
			t.Errorf("schema %d, instance %q, created %v", m.SchemaVersion, m.InstanceID, m.CreatedAt)
		}
		var id string
		if err := pool.QueryRow(t.Context(), `SELECT id::text FROM instance`).Scan(&id); err != nil || id != m.InstanceID {
			t.Errorf("instance id %q, want %q (%v)", m.InstanceID, id, err)
		}
		if m.PublicURL != "https://status.example.com" {
			t.Errorf("public_url = %q, want the environment's", m.PublicURL)
		}
		if last := o.order[len(o.order)-1]; last != ManifestName {
			t.Errorf("last entry %s, want the manifest", last)
		}
		if len(m.Entries) != len(o.order)-1 {
			t.Errorf("manifest lists %d entries, the archive has %d before it", len(m.Entries), len(o.order)-1)
		}
		for _, e := range m.Entries {
			sum := sha256.Sum256(o.entries[e.Name])
			if hex.EncodeToString(sum[:]) != e.SHA256 || int64(len(o.entries[e.Name])) != e.Size {
				t.Errorf("%s: hash or size doesn't match", e.Name)
			}
		}
		var names []string
		for _, td := range m.Tables {
			names = append(names, td.Name)
		}
		var want []string
		for _, tb := range Tables {
			want = append(want, tb.Name)
		}
		if !slices.Equal(names, want) {
			t.Errorf("tables %v, want %v", names, want)
		}
	})

	t.Run("left out", func(t *testing.T) {
		for name := range o.entries {
			for excluded := range Excluded {
				if strings.HasPrefix(name, dataDir+excluded+"/") {
					t.Errorf("%s is in the export", name)
				}
			}
		}
		setupState := o.table(t, "setup_state")
		if slices.Contains(setupState[0], "token_ciphertext") || len(setupState) != 2 {
			t.Errorf("setup_state = %v, want one row without the token", setupState)
		}
	})

	t.Run("tables", func(t *testing.T) {
		users := o.table(t, "users")
		if len(users) != 2 || !slices.Contains(users[1], "ada@example.com") {
			t.Errorf("users = %v", users)
		}
		if got := o.table(t, "check_results"); len(got) != 6 {
			t.Errorf("check_results has %d lines, want a header and 5 rows", len(got))
		}
		for _, td := range m.Tables {
			if td.Name == "monitors" && td.Rows != 2 {
				t.Errorf("monitors rows = %d, want 2", td.Rows)
			}
		}
	})

	t.Run("secrets", func(t *testing.T) {
		var s Secrets
		if err := json.Unmarshal(o.entries[SecretsName], &s); err != nil {
			t.Fatal(err)
		}
		if string(s.Settings["smtp_password"]) != `"hunter2"` {
			t.Errorf("smtp_password = %s", s.Settings["smtp_password"])
		}
		if len(s.Monitors) != 2 || s.Monitors[0].Config["basic_auth.password"] != "pw" || s.Monitors[1].PushToken != "token" {
			t.Errorf("monitors = %+v", s.Monitors)
		}
		if len(s.Channels) != 1 || s.Channels[0].Config["url"] != "https://discord.com/api/webhooks/1/x" {
			t.Errorf("channels = %+v", s.Channels)
		}
		if len(s.StatusPagePasswords) != 1 || s.StatusPagePasswords[0].Password != "open sesame" {
			t.Errorf("status page passwords = %+v", s.StatusPagePasswords)
		}
	})

	t.Run("environment settings", func(t *testing.T) {
		var got map[string]any
		if err := json.Unmarshal(o.entries[EnvSettingsName], &got); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"site_name": "Acme Status", "smtp_username": "mailer"}
		if len(got) != len(want) || got["site_name"] != want["site_name"] || got["smtp_username"] != want["smtp_username"] {
			t.Errorf("settings_env = %v, want %v (public_url left out)", got, want)
		}
	})
}

func TestExportWithoutHistory(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	box := newBox(t)
	seed(t, pool, box)
	o := open(t, export(t, pool, source(box, nil), false), testPassphrase)
	if o.manifest.History {
		t.Error("manifest says history is in it")
	}
	for _, td := range o.manifest.Tables {
		if td.History {
			t.Errorf("%s is in an export without history", td.Name)
		}
	}
	if o.manifest.PublicURL != "https://old.example.com" {
		t.Errorf("public_url = %q, want the stored one", o.manifest.PublicURL)
	}
}

func TestExportSplitsBigTables(t *testing.T) {
	old := partSize
	partSize = 1 << 10
	t.Cleanup(func() { partSize = old })

	pool := dbtest.EmptyDB(t)
	box := newBox(t)
	seed(t, pool, box)
	exec(t, pool, `INSERT INTO check_results (monitor_id, checked_at, status, message, source)
		SELECT id, now() - g * interval '1 minute', 'down', 'line one
line two, "quoted"', 'master' FROM monitors, generate_series(1, 200) g`)
	o := open(t, export(t, pool, source(box, nil), true), testPassphrase)
	for _, td := range o.manifest.Tables {
		if td.Name != "check_results" {
			continue
		}
		if len(td.Parts) < 2 {
			t.Fatalf("check_results has %d parts, want several", len(td.Parts))
		}
		for _, p := range td.Parts {
			if len(o.entries[p]) > partSize {
				t.Errorf("%s is %d bytes, over %d", p, len(o.entries[p]), partSize)
			}
		}
	}
	if got := o.table(t, "check_results"); len(got) != 1+5+400 {
		t.Errorf("check_results has %d records, want 406", len(got))
	}
}

func TestExportNeedsThePassphrase(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	box := newBox(t)
	seed(t, pool, box)
	file := export(t, pool, source(box, nil), true)

	for _, secret := range []string{"ada@example.com", "hunter2", "discord.com", "Site", "users"} {
		if bytes.Contains(file, []byte(secret)) {
			t.Errorf("the file shows %q without the passphrase", secret)
		}
	}
	id, _ := age.NewScryptIdentity("not the passphrase at all")
	if _, err := age.Decrypt(bytes.NewReader(file), id); err == nil {
		t.Error("a wrong passphrase opened the file")
	}
}

func TestExportRefusesAShortPassphrase(t *testing.T) {
	_, err := Export(t.Context(), nil, Source{}, ExportOptions{Passphrase: "short"}, io.Discard)
	if !errors.Is(err, ErrPassphrase) {
		t.Fatalf("err = %v, want ErrPassphrase", err)
	}
}

func TestExportRefusesSecretsItCantOpen(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	seed(t, pool, newBox(t))
	other, _ := crypt.New(bytes.Repeat([]byte{9}, crypt.KeySize))
	_, err := Export(t.Context(), pool, source(other, nil), ExportOptions{Passphrase: testPassphrase}, io.Discard)
	if !errors.Is(err, crypt.ErrDecrypt) || !strings.Contains(err.Error(), "check-db") {
		t.Fatalf("err = %v, want a decrypt error that points at check-db", err)
	}
}

// countingWriter counts what passes and keeps nothing.
type countingWriter struct{ n atomic.Int64 }

func (c *countingWriter) Write(b []byte) (int, error) {
	c.n.Add(int64(len(b)))
	return len(b), nil
}

// TestExportMemoryStaysFlat exports a year of results of one monitor
// (one a minute) and checks that the heap stays far below the size of
// the file: an export streams, it never holds a table in memory. The
// backend's memory limit is 512 MiB.
func TestExportMemoryStaysFlat(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds a year of history")
	}
	pool := dbtest.EmptyDB(t)
	box := newBox(t)
	seed(t, pool, box)
	exec(t, pool, `INSERT INTO check_results (monitor_id, checked_at, status, latency_ms, message, source)
		SELECT m.id, now() - g * interval '1 minute', 'up', 40, repeat('x', 360), 'master'
		FROM monitors m, generate_series(1, 525600) g WHERE m.name = 'Site'`)

	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)

	var peak atomic.Uint64
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		var ms runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				runtime.ReadMemStats(&ms)
				if ms.HeapAlloc > peak.Load() {
					peak.Store(ms.HeapAlloc)
				}
			}
		}
	})
	out := &countingWriter{}
	_, err := Export(t.Context(), pool, source(box, nil), ExportOptions{Passphrase: testPassphrase, History: true}, out)
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}

	// scrypt alone takes 64 MiB; a data part 8 MiB and its garbage more.
	const limit = 96 << 20
	grew := int64(peak.Load()) - int64(base.HeapAlloc)
	t.Logf("file %d MiB, heap grew %d MiB", out.n.Load()>>20, grew>>20)
	if out.n.Load() < 2*limit {
		t.Fatalf("the file is only %d bytes: seed more, so the test means something", out.n.Load())
	}
	if grew > limit {
		t.Errorf("the heap grew by %d MiB during the export, want under %d MiB", grew>>20, limit>>20)
	}
}
