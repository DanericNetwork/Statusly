package main

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"filippo.io/age"

	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
)

// TestExportCommand writes a file the passphrase opens, and leaves no
// .partial file behind.
func TestExportCommand(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	u, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + pool.Config().ConnConfig.Database
	password, _ := u.User.Password()
	u.User = url.User(u.User.Username())
	out := filepath.Join(t.TempDir(), "instance.statusly")
	vars := map[string]string{
		"DATABASE_URL":               u.String(),
		"PGPASSWORD":                 password,
		"APP_SECRET_KEY":             base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)),
		"STATUSLY_EXPORT_PASSPHRASE": "correct horse battery staple",
	}
	var stderr bytes.Buffer
	if code := run([]string{"export", "--out", out, "--no-history"}, env(vars), io.Discard, &stderr); code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	if _, err := os.Stat(out + ".partial"); !os.IsNotExist(err) {
		t.Errorf("the .partial file is still there (%v)", err)
	}
	fi, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	id, _ := age.NewScryptIdentity(vars["STATUSLY_EXPORT_PASSPHRASE"])
	r, err := age.Decrypt(f, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		t.Fatal(err)
	}
}
