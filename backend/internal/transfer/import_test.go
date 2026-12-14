package transfer

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"filippo.io/age"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbcheck"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/setup"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
)

// otherBox is the key of the server an export is restored onto.
func otherBox(t *testing.T) *crypt.Box {
	t.Helper()
	box, err := crypt.New(bytes.Repeat([]byte{7}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

// freshInstall makes a database look like serve's first start: a key
// check, a web push key and a setup token, all under box.
func freshInstall(t *testing.T, pool *pgxpool.Pool, box *crypt.Box) {
	t.Helper()
	exec(t, pool, `INSERT INTO secret_key_check (ciphertext) VALUES ($1)`, encrypt(t, box, settings.KeyCheckText, settings.KeyCheckContext))
	vapid, _ := json.Marshal(encrypt(t, box, `"fresh-key"`, settings.SecretContext("vapid_private_key")))
	exec(t, pool, `INSERT INTO settings (key, value, encrypted) VALUES ('vapid_private_key', $1, true)`, vapid)
	exec(t, pool, `INSERT INTO setup_state (token_ciphertext) VALUES ($1)`, encrypt(t, box, "fresh-token", setup.TokenContext))
}

// exported seeds a source database and exports it.
func exported(t *testing.T, env map[string]string) []byte {
	t.Helper()
	pool := dbtest.EmptyDB(t)
	box := newBox(t)
	seed(t, pool, box)
	return export(t, pool, source(box, env), true)
}

func verify(t *testing.T, file []byte) *Contents {
	t.Helper()
	c, err := Verify(bytes.NewReader(file), testPassphrase)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	return c
}

func restore(t *testing.T, pool *pgxpool.Pool, box *crypt.Box, file []byte, opts RestoreOptions) error {
	t.Helper()
	opts.Passphrase = testPassphrase
	return Restore(t.Context(), pool, source(box, nil), verify(t, file), bytes.NewReader(file), opts)
}

func count(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRestore(t *testing.T) {
	file := exported(t, map[string]string{"SITE_NAME": "Acme Status", "PUBLIC_URL": "https://old.example.com"})

	pool := dbtest.EmptyDB(t)
	box := otherBox(t)
	freshInstall(t, pool, box)
	var instance string
	if err := pool.QueryRow(t.Context(), `SELECT id::text FROM instance`).Scan(&instance); err != nil {
		t.Fatal(err)
	}
	var steps []Step
	err := restore(t, pool, box, file, RestoreOptions{Progress: func(p Progress) {
		if len(steps) == 0 || steps[len(steps)-1] != p.Step {
			steps = append(steps, p.Step)
		}
	}})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	ctx := t.Context()

	t.Run("data", func(t *testing.T) {
		for table, want := range map[string]int{"users": 1, "monitors": 2, "notification_channels": 1, "check_results": 5, "sessions": 0} {
			if got := count(t, pool, table); got != want {
				t.Errorf("%s has %d rows, want %d", table, got, want)
			}
		}
	})

	t.Run("secrets open under the new key", func(t *testing.T) {
		var raw []byte
		if err := pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = 'smtp_password' AND encrypted`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var ct string
		_ = json.Unmarshal(raw, &ct)
		if plain, err := box.Decrypt(ct, settings.SecretContext("smtp_password")); err != nil || string(plain) != `"hunter2"` {
			t.Errorf("smtp_password = %q, %v", plain, err)
		}

		var config json.RawMessage
		if err := pool.QueryRow(ctx, `SELECT config FROM notification_channels`).Scan(&config); err != nil {
			t.Fatal(err)
		}
		open, err := crypt.ConfigSecrets{Box: box, Context: notification.SecretContext, Paths: []string{"url"}}.Open(config)
		if err != nil || !bytes.Contains(open, []byte("discord.com/api/webhooks/1/x")) {
			t.Errorf("channel config = %s, %v", open, err)
		}

		if err := pool.QueryRow(ctx, `SELECT config FROM monitors WHERE name = 'Site'`).Scan(&config); err != nil {
			t.Fatal(err)
		}
		open, err = crypt.ConfigSecrets{Box: box, Context: monitor.ConfigSecretContext, Paths: []string{"basic_auth.password"}}.Open(config)
		if err != nil || !bytes.Contains(open, []byte(`"password":"pw"`)) {
			t.Errorf("monitor config = %s, %v", open, err)
		}

		var token string
		if err := pool.QueryRow(ctx, `SELECT push_token FROM monitors WHERE name = 'Cron'`).Scan(&token); err != nil {
			t.Fatal(err)
		}
		if plain, err := box.Decrypt(token, monitor.PushTokenContext); err != nil || string(plain) != "token" {
			t.Errorf("push token = %q, %v", plain, err)
		}

		var password string
		if err := pool.QueryRow(ctx, `SELECT password FROM status_page_passwords`).Scan(&password); err != nil {
			t.Fatal(err)
		}
		if plain, err := box.Decrypt(password, statuspage.PasswordContext); err != nil || string(plain) != "open sesame" {
			t.Errorf("status page password = %q, %v", plain, err)
		}
	})

	t.Run("settings", func(t *testing.T) {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM settings WHERE key = 'public_url'`).Scan(&n); err != nil || n != 0 {
			t.Errorf("public_url rows = %d, %v; want none", n, err)
		}
		var site string
		if err := pool.QueryRow(ctx, `SELECT value #>> '{}' FROM settings WHERE key = 'site_name'`).Scan(&site); err != nil || site != "Acme Status" {
			t.Errorf("site_name = %q, %v; want the source's environment value", site, err)
		}
		// The source had no web push key: the fresh one is gone with the
		// rest of the fresh install's settings.
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM settings WHERE key = 'vapid_private_key'`).Scan(&n); err != nil || n != 0 {
			t.Errorf("vapid_private_key rows = %d, %v", n, err)
		}
	})

	t.Run("setup finished", func(t *testing.T) {
		var done bool
		var token *string
		if err := pool.QueryRow(ctx, `SELECT setup_completed_at IS NOT NULL, token_ciphertext FROM setup_state`).Scan(&done, &token); err != nil {
			t.Fatal(err)
		}
		if !done || token != nil {
			t.Errorf("setup done = %v, token = %v", done, token)
		}
	})

	t.Run("instance takes over the source's id", func(t *testing.T) {
		want := verify(t, file).Manifest.InstanceID
		var got string
		var restored bool
		if err := pool.QueryRow(ctx, `SELECT id::text, restored_at IS NOT NULL FROM instance`).Scan(&got, &restored); err != nil ||
			got != want || got == instance || !restored {
			t.Errorf("instance id = %s (restored %v), %v; want %s, not %s", got, restored, err, want, instance)
		}
	})

	t.Run("sequences continue", func(t *testing.T) {
		exec(t, pool, `INSERT INTO users (email, password_hash, role) VALUES ('new@example.com', 'hash', 'member')`)
	})

	t.Run("check-db passes", func(t *testing.T) {
		src := source(box, nil)
		rep, err := dbcheck.Run(ctx, pool, dbcheck.Options{Box: box, Checks: src.Checks, Notifiers: src.Notifiers})
		if err != nil || rep.Failed() > 0 {
			var b bytes.Buffer
			_ = rep.Write(&b)
			t.Errorf("check-db: %v\n%s", err, b.String())
		}
	})

	t.Run("steps", func(t *testing.T) {
		want := []Step{StepPrepare, StepCopy, StepSecrets, StepCheck, StepFinish}
		if len(steps) != len(want) {
			t.Fatalf("steps = %v, want %v", steps, want)
		}
		for i := range want {
			if steps[i] != want[i] {
				t.Errorf("steps = %v, want %v", steps, want)
			}
		}
	})
}

// TestRestoreIntoAnUnmigratedDatabase is the import command on a database
// serve never started on: it migrates first and stores the key check.
func TestRestoreIntoAnUnmigratedDatabase(t *testing.T) {
	file := exported(t, nil)
	pool := dbtest.UnmigratedDB(t)
	box := otherBox(t)
	if err := restore(t, pool, box, file, RestoreOptions{}); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := count(t, pool, "monitors"); got != 2 {
		t.Errorf("monitors = %d, want 2", got)
	}
	var ct string
	if err := pool.QueryRow(t.Context(), `SELECT ciphertext FROM secret_key_check`).Scan(&ct); err != nil {
		t.Fatal(err)
	}
	if _, err := box.Decrypt(ct, settings.KeyCheckContext); err != nil {
		t.Errorf("key check: %v", err)
	}
}

func TestRestoreRefusesADatabaseWithData(t *testing.T) {
	file := exported(t, nil)
	pool := dbtest.EmptyDB(t)
	box := otherBox(t)
	freshInstall(t, pool, box)
	exec(t, pool, `INSERT INTO users (email, password_hash, role) VALUES ('ada@example.com', 'hash', 'admin')`)
	if err := restore(t, pool, box, file, RestoreOptions{}); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("Restore = %v, want ErrNotEmpty", err)
	}
	if got := count(t, pool, "users"); got != 1 {
		t.Errorf("users = %d, want the one there was", got)
	}
}

func TestHasData(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	freshInstall(t, pool, otherBox(t))
	if has, err := HasData(t.Context(), pool); err != nil || has {
		t.Fatalf("fresh install: HasData = %v, %v", has, err)
	}
	exec(t, pool, `UPDATE setup_state SET setup_completed_at = now()`)
	if has, err := HasData(t.Context(), pool); err != nil || !has {
		t.Fatalf("finished setup: HasData = %v, %v", has, err)
	}
	if has, err := HasData(t.Context(), dbtest.UnmigratedDB(t)); err != nil || has {
		t.Fatalf("no tables: HasData = %v, %v", has, err)
	}
}

func TestVerifyRefusesAWrongPassphrase(t *testing.T) {
	file := exported(t, nil)
	if _, err := Verify(bytes.NewReader(file), "not the passphrase"); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("Verify = %v, want ErrWrongPassphrase", err)
	}
}

func TestVerifyRefusesADamagedFile(t *testing.T) {
	file := exported(t, nil)
	flipped := bytes.Clone(file)
	flipped[len(flipped)/2] ^= 0xff
	tests := map[string][]byte{
		"a flipped byte": flipped,
		"cut short":      file[:len(file)-100],
		"not an export":  []byte("hello"),
		"an age file only": func() []byte {
			var b bytes.Buffer
			r, _ := age.NewScryptRecipient(testPassphrase)
			r.SetWorkFactor(10)
			w, _ := age.Encrypt(&b, r)
			_, _ = w.Write([]byte("not a tar"))
			_ = w.Close()
			return b.Bytes()
		}(),
	}
	for name, f := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Verify(bytes.NewReader(f), testPassphrase); !errors.Is(err, ErrDamaged) {
				t.Fatalf("Verify = %v, want ErrDamaged", err)
			}
		})
	}
}

// rewrite decrypts an export, lets change edit its manifest and entries,
// and encrypts it again.
func rewrite(t *testing.T, file []byte, change func(m *Manifest, entries map[string][]byte)) []byte {
	t.Helper()
	o := open(t, file, testPassphrase)
	change(&o.manifest, o.entries)
	raw, err := json.Marshal(o.manifest)
	if err != nil {
		t.Fatal(err)
	}
	o.entries[ManifestName] = raw
	var b bytes.Buffer
	r, _ := age.NewScryptRecipient(testPassphrase)
	r.SetWorkFactor(10)
	w, err := age.Encrypt(&b, r)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(w)
	for _, name := range o.order {
		data := o.entries[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write(data)
	}
	_ = tw.Close()
	_ = w.Close()
	return b.Bytes()
}

func TestVerifyRefusesANewerExport(t *testing.T) {
	file := exported(t, nil)
	for name, change := range map[string]func(m *Manifest, _ map[string][]byte){
		"schema": func(m *Manifest, _ map[string][]byte) { m.SchemaVersion += 1000; m.AppVersion = "v9.9.0" },
		"format": func(m *Manifest, _ map[string][]byte) { m.FormatVersion++; m.AppVersion = "v9.9.0" },
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Verify(bytes.NewReader(rewrite(t, file, change)), testPassphrase)
			var tooNew *TooNewError
			if !errors.As(err, &tooNew) || tooNew.AppVersion != "v9.9.0" {
				t.Fatalf("Verify = %v, want a TooNewError for v9.9.0", err)
			}
		})
	}
}

func TestVerifyRefusesAnEntryThatDoesntMatch(t *testing.T) {
	file := exported(t, nil)
	changed := rewrite(t, file, func(_ *Manifest, entries map[string][]byte) {
		entries[SecretsName] = []byte(`{"settings":{}}`)
	})
	if _, err := Verify(bytes.NewReader(changed), testPassphrase); !errors.Is(err, ErrDamaged) {
		t.Fatalf("Verify = %v, want ErrDamaged", err)
	}
}

// assertEmptyAgain checks a failed restore left the fresh install as it
// was: no data, its own settings and its setup token.
func assertEmptyAgain(t *testing.T, pool *pgxpool.Pool, box *crypt.Box) {
	t.Helper()
	if has, err := HasData(context.WithoutCancel(t.Context()), pool); err != nil || has {
		t.Fatalf("HasData after a failed restore = %v, %v", has, err)
	}
	for _, table := range []string{"users", "monitors", "check_results"} {
		if got := count(t, pool, table); got != 0 {
			t.Errorf("%s has %d rows after a failed restore", table, got)
		}
	}
	var raw []byte
	if err := pool.QueryRow(t.Context(), `SELECT value FROM settings WHERE key = 'vapid_private_key'`).Scan(&raw); err != nil {
		t.Fatalf("the fresh install's web push key: %v", err)
	}
	var token string
	if err := pool.QueryRow(t.Context(), `SELECT token_ciphertext FROM setup_state WHERE setup_completed_at IS NULL`).Scan(&token); err != nil {
		t.Fatalf("setup token: %v", err)
	}
	if plain, err := box.Decrypt(token, setup.TokenContext); err != nil || string(plain) != "fresh-token" {
		t.Errorf("setup token = %q, %v", plain, err)
	}
}

func TestRestoreFailingBeforeTheCommitWritesNothing(t *testing.T) {
	file := exported(t, nil)
	pool := dbtest.EmptyDB(t)
	box := otherBox(t)
	freshInstall(t, pool, box)

	c := verify(t, file)
	delete(c.Secrets.Settings, "smtp_password")
	err := Restore(t.Context(), pool, source(box, nil), c, bytes.NewReader(file), RestoreOptions{Passphrase: testPassphrase})
	if !errors.Is(err, ErrDamaged) {
		t.Fatalf("Restore = %v, want ErrDamaged", err)
	}
	assertEmptyAgain(t, pool, box)
}

func TestRestoreFailingAfterTheCommitEmptiesTheDatabase(t *testing.T) {
	file := exported(t, nil)
	pool := dbtest.EmptyDB(t)
	box := otherBox(t)
	freshInstall(t, pool, box)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := verify(t, file)
	err := Restore(ctx, pool, source(box, nil), c, bytes.NewReader(file), RestoreOptions{
		Passphrase: testPassphrase,
		// The tables are in by now: stop it there.
		Progress: func(p Progress) {
			if p.Step == StepCheck {
				cancel()
			}
		},
	})
	if err == nil {
		t.Fatal("Restore passed after its context ended")
	}
	assertEmptyAgain(t, pool, box)

	// And it can be retried.
	if err := Restore(t.Context(), pool, source(box, nil), c, bytes.NewReader(file), RestoreOptions{Passphrase: testPassphrase}); err != nil {
		t.Fatalf("Restore again: %v", err)
	}
	if got := count(t, pool, "monitors"); got != 2 {
		t.Errorf("monitors = %d, want 2", got)
	}
}

func TestRestoreReadsSplitTables(t *testing.T) {
	old := partSize
	partSize = 64
	t.Cleanup(func() { partSize = old })
	file := exported(t, nil)
	pool := dbtest.EmptyDB(t)
	box := otherBox(t)
	freshInstall(t, pool, box)
	if err := restore(t, pool, box, file, RestoreOptions{}); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := count(t, pool, "check_results"); got != 5 {
		t.Errorf("check_results = %d, want 5", got)
	}
}

var _ io.Reader = (*partsReader)(nil)
