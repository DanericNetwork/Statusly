package transfer

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
)

// ErrPassphrase means the passphrase is too short.
var ErrPassphrase = fmt.Errorf("the passphrase must be at least %d characters", MinPassphrase)

// Source is what an export reads besides the database.
type Source struct {
	// Box holds APP_SECRET_KEY, to decrypt the stored secrets.
	Box *crypt.Box
	// Checks holds every monitor type, so their secret settings are known.
	Checks *check.Registry
	// Notifiers holds every notification channel type, likewise.
	Notifiers *notify.Registry
	// Getenv reads the environment, for the settings set there.
	Getenv func(string) string
	// Version is the binary's version.
	Version string
}

// ExportOptions are the choices of one export.
type ExportOptions struct {
	// Passphrase encrypts the file. It must be at least MinPassphrase
	// characters.
	Passphrase string
	// History includes the history tables.
	History bool
}

// Export writes an export file of the database to w and returns its
// manifest. It reads every table in one read-only snapshot and holds at
// most one data part in memory. On an error, what it wrote to w is not a
// usable file.
func Export(ctx context.Context, pool *pgxpool.Pool, src Source, opts ExportOptions, w io.Writer) (*Manifest, error) {
	if utf8.RuneCountInString(opts.Passphrase) < MinPassphrase {
		return nil, ErrPassphrase
	}
	env, err := settings.EnvValues(src.Getenv)
	if err != nil {
		return nil, err
	}

	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	// COPY writes values as text in the session's formats: fix them, so a
	// file reads the same wherever it was made.
	if _, err := tx.Exec(ctx, `SET LOCAL TimeZone = 'UTC'; SET LOCAL DateStyle = 'ISO, YMD';
		SET LOCAL IntervalStyle = 'postgres'; SET LOCAL bytea_output = 'hex'; SET LOCAL extra_float_digits = 1`); err != nil {
		return nil, fmt.Errorf("set the session formats: %w", err)
	}

	m := &Manifest{Format: Format, FormatVersion: FormatVersion, AppVersion: src.Version, History: opts.History}
	if err := readHeader(ctx, tx, m); err != nil {
		return nil, err
	}
	if err := checkTables(ctx, tx); err != nil {
		return nil, err
	}
	envSettings, secrets, err := readSecrets(ctx, tx, src, env)
	if err != nil {
		return nil, err
	}
	m.PublicURL, err = publicURL(ctx, tx, env)
	if err != nil {
		return nil, err
	}

	recipient, err := age.NewScryptRecipient(opts.Passphrase)
	if err != nil {
		return nil, err
	}
	recipient.SetWorkFactor(ScryptWorkFactor)
	enc, err := age.Encrypt(w, recipient)
	if err != nil {
		return nil, fmt.Errorf("encrypt: %w", err)
	}
	a := &archive{tw: tar.NewWriter(enc), modTime: m.CreatedAt}

	for _, t := range Tables {
		if t.History && !opts.History {
			continue
		}
		td, err := a.copyTable(ctx, tx, t)
		if err != nil {
			return nil, err
		}
		m.Tables = append(m.Tables, td)
	}
	if err := a.writeJSON(EnvSettingsName, envSettings); err != nil {
		return nil, err
	}
	if err := a.writeJSON(SecretsName, secrets); err != nil {
		return nil, err
	}
	m.Entries = a.entries
	if err := a.writeJSON(ManifestName, m); err != nil {
		return nil, err
	}
	if err := a.tw.Close(); err != nil {
		return nil, fmt.Errorf("write the archive: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("encrypt: %w", err)
	}
	return m, nil
}

// readHeader fills in what the manifest says about the instance. It refuses
// a schema that isn't this binary's newest, so a file always matches the
// version that wrote it.
func readHeader(ctx context.Context, tx pgx.Tx, m *Manifest) error {
	s, err := database.ReadSchema(ctx, tx)
	if err != nil {
		return err
	}
	if !s.UpToDate() {
		return fmt.Errorf("the database is at version %d, but this binary's newest migration is %d: export with the release that matches it",
			s.Current, s.Newest)
	}
	m.SchemaVersion = s.Current
	err = tx.QueryRow(ctx, `SELECT id::text, now(), moving_since IS NOT NULL FROM instance`).Scan(&m.InstanceID, &m.CreatedAt, &m.Final)
	if err != nil {
		return fmt.Errorf("read the instance id: %w", err)
	}
	m.CreatedAt = m.CreatedAt.UTC()
	return nil
}

// checkTables refuses a database with a table that is neither in Tables nor
// in Excluded, so a new table is never silently left behind.
func checkTables(ctx context.Context, tx pgx.Tx) error {
	names, err := SchemaTables(ctx, tx)
	if err != nil {
		return err
	}
	if unlisted := Unlisted(names); len(unlisted) > 0 {
		return fmt.Errorf("tables not listed in internal/transfer: %s", strings.Join(unlisted, ", "))
	}
	return nil
}

// SchemaTables lists the tables of the database's current schema.
func SchemaTables(ctx context.Context, q database.Querier) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT table_name FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_type = 'BASE TABLE' ORDER BY table_name`)
	if err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}
	return names, nil
}

// Unlisted returns the names that are neither in Tables nor in Excluded.
func Unlisted(names []string) []string {
	var out []string
	for _, n := range names {
		_, excluded := Excluded[n]
		listed := slices.ContainsFunc(Tables, func(t Table) bool { return t.Name == n })
		if !listed && !excluded {
			out = append(out, n)
		}
	}
	return out
}

// readSecrets decrypts every stored secret, and collects the settings set
// through the environment. public_url is left out: it is one of the three
// values each server sets for itself, with POSTGRES_PASSWORD and
// APP_SECRET_KEY.
func readSecrets(ctx context.Context, tx pgx.Tx, src Source, env []settings.EnvValue) (map[string]json.RawMessage, Secrets, error) {
	envSettings := map[string]json.RawMessage{}
	s := Secrets{
		Settings: map[string]json.RawMessage{}, Monitors: []MonitorSecrets{}, Channels: []ChannelSecrets{},
		StatusPagePasswords: []StatusPagePasswordSecret{},
	}

	rows, err := tx.Query(ctx, `SELECT key, value FROM settings WHERE encrypted ORDER BY key`)
	if err != nil {
		return nil, s, fmt.Errorf("read settings: %w", err)
	}
	var key string
	var value []byte
	_, err = pgx.ForEachRow(rows, []any{&key, &value}, func() error {
		var ct string
		if err := json.Unmarshal(value, &ct); err != nil {
			return fmt.Errorf("setting %s: not an encrypted value", key)
		}
		plain, err := src.Box.Decrypt(ct, settings.SecretContext(key))
		if err != nil {
			return fmt.Errorf("setting %s: %w", key, err)
		}
		s.Settings[key] = plain
		return nil
	})
	if err != nil {
		return nil, s, secretsError(err)
	}

	for _, v := range env {
		if v.Key == settings.PublicURL.Name() {
			continue
		}
		raw, err := json.Marshal(v.Value)
		if err != nil {
			return nil, s, err
		}
		if v.Secret {
			s.Settings[v.Key] = raw
		} else {
			envSettings[v.Key] = raw
		}
	}

	if s.Monitors, err = monitorSecrets(ctx, tx, src); err != nil {
		return nil, s, secretsError(err)
	}
	if s.Channels, err = channelSecrets(ctx, tx, src); err != nil {
		return nil, s, secretsError(err)
	}
	if s.StatusPagePasswords, err = statusPagePasswords(ctx, tx, src); err != nil {
		return nil, s, secretsError(err)
	}
	return envSettings, s, nil
}

// secretsError points a secret that won't open at check-db, which lists
// every one.
func secretsError(err error) error {
	if errors.Is(err, crypt.ErrDecrypt) {
		return fmt.Errorf("%w (\"statusly check-db\" lists every secret that won't open)", err)
	}
	return err
}

func monitorSecrets(ctx context.Context, tx pgx.Tx, src Source) ([]MonitorSecrets, error) {
	rows, err := tx.Query(ctx, `SELECT id, type, config, push_token FROM monitors ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("read monitors: %w", err)
	}
	out := []MonitorSecrets{}
	var id int64
	var typ string
	var config json.RawMessage
	var pushToken *string
	_, err = pgx.ForEachRow(rows, []any{&id, &typ, &config, &pushToken}, func() error {
		ms := MonitorSecrets{ID: id}
		if pushToken != nil {
			plain, err := src.Box.Decrypt(*pushToken, monitor.PushTokenContext)
			if err != nil {
				return fmt.Errorf("monitor %d: push token: %w", id, err)
			}
			ms.PushToken = string(plain)
		}
		ck, ok := src.Checks.Lookup(typ)
		if !ok {
			return fmt.Errorf("monitor %d: unknown type %q, so its secrets can't be read", id, typ)
		}
		var paths []string
		if h, ok := ck.(check.SecretHolder); ok {
			paths = h.Secrets()
		}
		cs := crypt.ConfigSecrets{Box: src.Box, Context: monitor.ConfigSecretContext, Paths: paths}
		var err error
		if ms.Config, err = cs.Plain(config); err != nil {
			return fmt.Errorf("monitor %d: %w", id, err)
		}
		if ms.PushToken != "" || ms.Config != nil {
			out = append(out, ms)
		}
		return nil
	})
	return out, err
}

func channelSecrets(ctx context.Context, tx pgx.Tx, src Source) ([]ChannelSecrets, error) {
	rows, err := tx.Query(ctx, `SELECT id, type, config FROM notification_channels ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("read notification channels: %w", err)
	}
	out := []ChannelSecrets{}
	var id int64
	var typ string
	var config json.RawMessage
	_, err = pgx.ForEachRow(rows, []any{&id, &typ, &config}, func() error {
		nt, ok := src.Notifiers.Lookup(typ)
		if !ok {
			return fmt.Errorf("notification channel %d: unknown type %q, so its secrets can't be read", id, typ)
		}
		var paths []string
		if h, ok := nt.(notify.SecretHolder); ok {
			paths = h.Secrets()
		}
		cs := crypt.ConfigSecrets{Box: src.Box, Context: notification.SecretContext, Paths: paths}
		plain, err := cs.Plain(config)
		if err != nil {
			return fmt.Errorf("notification channel %d: %w", id, err)
		}
		if plain != nil {
			out = append(out, ChannelSecrets{ID: id, Config: plain})
		}
		return nil
	})
	return out, err
}

func statusPagePasswords(ctx context.Context, tx pgx.Tx, src Source) ([]StatusPagePasswordSecret, error) {
	rows, err := tx.Query(ctx, `SELECT id, password FROM status_page_passwords ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("read status page passwords: %w", err)
	}
	out := []StatusPagePasswordSecret{}
	var id int64
	var sealed string
	_, err = pgx.ForEachRow(rows, []any{&id, &sealed}, func() error {
		plain, err := src.Box.Decrypt(sealed, statuspage.PasswordContext)
		if err != nil {
			return fmt.Errorf("status page password %d: %w", id, err)
		}
		out = append(out, StatusPagePasswordSecret{ID: id, Password: string(plain)})
		return nil
	})
	return out, err
}

// publicURL is the instance's public_url: from the environment, else the
// settings table.
func publicURL(ctx context.Context, tx pgx.Tx, env []settings.EnvValue) (string, error) {
	for _, v := range env {
		if v.Key == settings.PublicURL.Name() {
			s, _ := v.Value.(string)
			return s, nil
		}
	}
	var raw []byte
	err := tx.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, settings.PublicURL.Name()).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read public_url: %w", err)
	}
	var s string
	_ = json.Unmarshal(raw, &s)
	return s, nil
}

// archive writes the tar entries and records each one's size and hash.
type archive struct {
	tw      *tar.Writer
	modTime time.Time
	entries []Entry
	// part is the one data part buffer, shared by every table.
	part bytes.Buffer
}

func (a *archive) write(name string, data []byte) error {
	err := a.tw.WriteHeader(&tar.Header{
		Typeflag: tar.TypeReg,
		Name:     name,
		Size:     int64(len(data)),
		Mode:     0o600,
		ModTime:  a.modTime,
		Format:   tar.FormatPAX,
	})
	if err == nil {
		_, err = a.tw.Write(data)
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	sum := sha256.Sum256(data)
	a.entries = append(a.entries, Entry{Name: name, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])})
	return nil
}

func (a *archive) writeJSON(name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return a.write(name, append(data, '\n'))
}

// copyTable streams one table into parts of at most PartSize bytes.
func (a *archive) copyTable(ctx context.Context, tx pgx.Tx, t Table) (TableData, error) {
	td := TableData{Name: t.Name, History: t.History}
	rows, err := tx.Query(ctx, `SELECT column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 ORDER BY ordinal_position`, t.Name)
	if err != nil {
		return td, fmt.Errorf("read the columns of %s: %w", t.Name, err)
	}
	cols, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return td, fmt.Errorf("read the columns of %s: %w", t.Name, err)
	}
	if len(cols) == 0 {
		return td, fmt.Errorf("table %s is listed in internal/transfer but not in the database", t.Name)
	}
	idents := make([]string, 0, len(cols))
	for _, c := range cols {
		if slices.Contains(t.Omit, c) {
			continue
		}
		td.Columns = append(td.Columns, c)
		idents = append(idents, pgx.Identifier{c}.Sanitize())
	}

	sql := fmt.Sprintf("COPY (SELECT %s FROM %s) TO STDOUT WITH (FORMAT csv, HEADER true)",
		strings.Join(idents, ", "), pgx.Identifier{t.Name}.Sanitize())
	a.part.Reset()
	pw := &partWriter{a: a, buf: &a.part, prefix: dataDir + t.Name + "/"}
	tag, err := tx.Conn().PgConn().CopyTo(ctx, pw, sql)
	if err != nil {
		return td, fmt.Errorf("copy %s: %w", t.Name, err)
	}
	if err := pw.close(); err != nil {
		return td, err
	}
	td.Rows = tag.RowsAffected()
	td.Parts = pw.parts
	return td, nil
}

// partSize is PartSize, smaller in tests.
var partSize = PartSize

// partWriter collects a COPY stream and writes it as parts of PartSize.
type partWriter struct {
	a      *archive
	prefix string
	buf    *bytes.Buffer
	parts  []string
	err    error
}

func (p *partWriter) Write(b []byte) (int, error) {
	if p.err != nil {
		return 0, p.err
	}
	n := len(b)
	if p.buf.Cap() < partSize {
		p.buf.Grow(partSize)
	}
	for len(b) > 0 {
		take := min(partSize-p.buf.Len(), len(b))
		p.buf.Write(b[:take])
		b = b[take:]
		if p.buf.Len() == partSize {
			if p.err = p.flush(); p.err != nil {
				return 0, p.err
			}
		}
	}
	return n, nil
}

func (p *partWriter) flush() error {
	name := fmt.Sprintf("%s%06d.csv", p.prefix, len(p.parts)+1)
	if err := p.a.write(name, p.buf.Bytes()); err != nil {
		return err
	}
	p.parts = append(p.parts, name)
	p.buf.Reset()
	return nil
}

// close writes the last part. A table always has at least one, with its
// header line.
func (p *partWriter) close() error {
	if p.err != nil {
		return p.err
	}
	if p.buf.Len() > 0 || len(p.parts) == 0 {
		return p.flush()
	}
	return nil
}
