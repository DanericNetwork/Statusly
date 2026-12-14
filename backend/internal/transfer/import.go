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
	"hash"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/dbcheck"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
)

var (
	// ErrWrongPassphrase means the passphrase doesn't open the file.
	ErrWrongPassphrase = errors.New("the passphrase is wrong")
	// ErrDamaged means the file is damaged, cut short or not an export.
	ErrDamaged = errors.New("the file is damaged or not a Statusly export")
	// ErrNotEmpty means the database already has data. A restore only runs
	// on a fresh install, so it never overwrites anything.
	ErrNotEmpty = errors.New("this server already has data: a restore only runs on a fresh install")
	// ErrRestoreRunning means another restore holds the database.
	ErrRestoreRunning = errors.New("another restore is running")
)

// TooNewError means the export comes from a newer Statusly than this
// binary, which can't read its schema.
type TooNewError struct {
	// AppVersion is the version that wrote the export.
	AppVersion string
}

func (e *TooNewError) Error() string {
	return fmt.Sprintf("this export comes from a newer Statusly (%s): update this server to %s first", e.AppVersion, e.AppVersion)
}

// maxJSONEntry bounds the manifest, secrets.json and settings_env.json,
// which a restore holds in memory.
const maxJSONEntry = 64 << 20

// restoreLock is the advisory lock a restore holds while it loads, so two
// never run at once: "statusly" in ASCII.
const restoreLock = 0x7374617475736c79

// identifier is a table or column name a restore accepts. They go into SQL,
// quoted, but a file with anything else is not one an export wrote.
var identifier = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

func damaged(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrDamaged, fmt.Sprintf(format, args...))
}

// Contents is what Verify read from an export: everything but the data,
// which Restore streams from the file.
type Contents struct {
	Manifest    Manifest
	Secrets     Secrets
	EnvSettings map[string]json.RawMessage
	// Size is the size of the encrypted file, in bytes.
	Size int64
}

// Rows counts the rows of every table.
func (c *Contents) Rows() int64 {
	var n int64
	for _, t := range c.Manifest.Tables {
		n += t.Rows
	}
	return n
}

// decrypt opens an export with its passphrase. It accepts no more scrypt
// work than an export uses, so a crafted file can't make it take more
// memory than an export does.
func decrypt(r io.Reader, passphrase string) (io.Reader, error) {
	id, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	id.SetMaxWorkFactor(ScryptWorkFactor)
	dr, err := age.Decrypt(r, id)
	if errors.Is(err, age.ErrIncorrectIdentity) {
		return nil, ErrWrongPassphrase
	}
	if err != nil {
		return nil, damaged("%v", err)
	}
	return dr, nil
}

// countingReader counts the bytes read through it.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// Verify reads a whole export and checks it: the passphrase, every entry
// against the manifest, and that this binary can restore it. It writes
// nothing, so a wrong passphrase or a damaged file fails before a restore
// changes anything. Errors: ErrWrongPassphrase, ErrDamaged and *TooNewError.
func Verify(r io.Reader, passphrase string) (*Contents, error) {
	cr := &countingReader{r: r}
	dr, err := decrypt(cr, passphrase)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(dr)
	seen := map[string]Entry{}
	var order []string
	small := map[string][]byte{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, damaged("%v", err)
		}
		if h.Typeflag != tar.TypeReg {
			return nil, damaged("entry %s is not a file", h.Name)
		}
		if _, dup := seen[h.Name]; dup {
			return nil, damaged("entry %s appears twice", h.Name)
		}
		sum := sha256.New()
		var dst io.Writer = sum
		var buf *bytes.Buffer
		switch h.Name {
		case ManifestName, SecretsName, EnvSettingsName:
			if h.Size > maxJSONEntry {
				return nil, damaged("entry %s is too big", h.Name)
			}
			buf = &bytes.Buffer{}
			dst = io.MultiWriter(sum, buf)
		}
		n, err := io.Copy(dst, tr) //nolint:gosec // no decompression: the file is as big as what it holds

		if err != nil {
			return nil, damaged("entry %s: %v", h.Name, err)
		}
		seen[h.Name] = Entry{Name: h.Name, Size: n, SHA256: hex.EncodeToString(sum.Sum(nil))}
		order = append(order, h.Name)
		if buf != nil {
			small[h.Name] = buf.Bytes()
		}
	}
	// Read to the end, so age checks the file isn't cut short.
	if _, err := io.Copy(io.Discard, dr); err != nil {
		return nil, damaged("%v", err)
	}

	c := &Contents{Size: cr.n}
	raw, ok := small[ManifestName]
	if !ok {
		return nil, damaged("there is no %s", ManifestName)
	}
	if err := json.Unmarshal(raw, &c.Manifest); err != nil {
		return nil, damaged("%s: %v", ManifestName, err)
	}
	m := &c.Manifest
	if m.Format != Format {
		return nil, damaged("format %q", m.Format)
	}
	if m.FormatVersion > FormatVersion {
		return nil, &TooNewError{AppVersion: m.AppVersion}
	}
	if err := checkSchemaVersion(m); err != nil {
		return nil, err
	}
	if err := checkEntries(m, seen, order); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(small[SecretsName], &c.Secrets); err != nil {
		return nil, damaged("%s: %v", SecretsName, err)
	}
	if err := json.Unmarshal(small[EnvSettingsName], &c.EnvSettings); err != nil {
		return nil, damaged("%s: %v", EnvSettingsName, err)
	}
	return c, nil
}

// checkSchemaVersion refuses an export from a schema this binary doesn't
// have: a newer one, or one older than the first export.
func checkSchemaVersion(m *Manifest) error {
	known, err := database.Versions()
	if err != nil {
		return err
	}
	if m.SchemaVersion > known[len(known)-1] {
		return &TooNewError{AppVersion: m.AppVersion}
	}
	if !slices.Contains(known, m.SchemaVersion) {
		return damaged("schema version %d", m.SchemaVersion)
	}
	return nil
}

// checkEntries matches the archive against the manifest: the same entries
// in the same order, each with its size and hash, the manifest last, and
// the data parts in the order Restore reads them.
func checkEntries(m *Manifest, seen map[string]Entry, order []string) error {
	if len(order) != len(m.Entries)+1 || order[len(order)-1] != ManifestName {
		return damaged("the entries don't match the manifest")
	}
	for i, e := range m.Entries {
		if order[i] != e.Name || seen[e.Name] != e {
			return damaged("entry %s doesn't match the manifest", e.Name)
		}
	}
	for _, name := range []string{SecretsName, EnvSettingsName} {
		if _, ok := seen[name]; !ok {
			return damaged("there is no %s", name)
		}
	}
	var parts []string
	tables := map[string]bool{}
	for _, t := range m.Tables {
		if !identifier.MatchString(t.Name) || tables[t.Name] {
			return damaged("table %q", t.Name)
		}
		tables[t.Name] = true
		if len(t.Columns) == 0 || len(t.Parts) == 0 {
			return damaged("table %s has no columns or no data", t.Name)
		}
		for _, c := range t.Columns {
			if !identifier.MatchString(c) {
				return damaged("table %s: column %q", t.Name, c)
			}
		}
		parts = append(parts, t.Parts...)
	}
	var data []string
	for _, name := range order {
		if strings.HasPrefix(name, dataDir) {
			data = append(data, name)
		}
	}
	if !slices.Equal(parts, data) {
		return damaged("the data parts don't match the manifest")
	}
	return nil
}

// HasData reports whether the database holds anything a restore would
// overwrite: a row in any exported table besides the settings and the
// setup state, or a finished setup. A fresh install has its own settings
// (such as its web push key) and its setup state; a restore replaces them.
func HasData(ctx context.Context, q database.Querier) (bool, error) {
	names, err := SchemaTables(ctx, q)
	if err != nil {
		return false, err
	}
	var checks []string
	for _, t := range Tables {
		if !slices.Contains(names, t.Name) || t.Name == "settings" {
			continue
		}
		where := ""
		if t.Name == "setup_state" {
			where = " WHERE setup_completed_at IS NOT NULL"
		}
		checks = append(checks, fmt.Sprintf("EXISTS (SELECT 1 FROM %s%s)", pgx.Identifier{t.Name}.Sanitize(), where))
	}
	if len(checks) == 0 {
		return false, nil
	}
	var has bool
	if err := q.QueryRow(ctx, "SELECT "+strings.Join(checks, " OR ")).Scan(&has); err != nil {
		return false, fmt.Errorf("check for data: %w", err)
	}
	return has, nil
}

// Step is a stage of a restore.
type Step string

// The stages of a restore, in order.
const (
	// StepPrepare checks the database is empty and migrates it to the
	// export's schema.
	StepPrepare Step = "prepare"
	// StepCopy loads the tables.
	StepCopy Step = "copy"
	// StepSecrets encrypts every secret under this server's key.
	StepSecrets Step = "secrets"
	// StepMigrate brings the data up to this binary's schema.
	StepMigrate Step = "migrate"
	// StepCheck runs the check-db checks.
	StepCheck Step = "check"
	// StepFinish marks setup finished.
	StepFinish Step = "finish"
)

// Progress says where a restore is.
type Progress struct {
	Step Step `json:"step"`
	// Table is the table being loaded, in StepCopy.
	Table string `json:"table,omitempty"`
	// TablesDone and Tables count the tables loaded so far, and in all.
	TablesDone int `json:"tables_done"`
	Tables     int `json:"tables"`
}

// RestoreOptions holds what a restore needs besides the file.
type RestoreOptions struct {
	Passphrase string
	// Progress, if set, hears of every step and table.
	Progress func(Progress)
	Logger   *slog.Logger
}

// saved is what a restore keeps of a fresh install, to put back when it
// fails: its settings and its setup token.
type saved struct {
	token    *string
	settings []savedSetting
}

type savedSetting struct {
	key       string
	value     []byte
	encrypted bool
}

func save(ctx context.Context, pool *pgxpool.Pool) (saved, error) {
	var s saved
	names, err := SchemaTables(ctx, pool)
	if err != nil {
		return s, err
	}
	if slices.Contains(names, "setup_state") {
		err := pool.QueryRow(ctx, `SELECT token_ciphertext FROM setup_state WHERE id`).Scan(&s.token)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return s, fmt.Errorf("read the setup state: %w", err)
		}
	}
	if slices.Contains(names, "settings") {
		rows, err := pool.Query(ctx, `SELECT key, value, encrypted FROM settings ORDER BY key`)
		if err != nil {
			return s, fmt.Errorf("read settings: %w", err)
		}
		var row savedSetting
		_, err = pgx.ForEachRow(rows, []any{&row.key, &row.value, &row.encrypted}, func() error {
			s.settings = append(s.settings, savedSetting{key: row.key, value: slices.Clone(row.value), encrypted: row.encrypted})
			return nil
		})
		if err != nil {
			return s, fmt.Errorf("read settings: %w", err)
		}
	}
	return s, nil
}

// Restore loads an export that Verify checked into this server's empty
// database. r reads the same file again from the start.
//
// It migrates the database to the export's schema, loads every table in one
// transaction, encrypts every secret under this server's APP_SECRET_KEY,
// migrates to the newest schema, runs the check-db checks and marks setup
// finished. A failure at any point leaves the database empty again, with
// the install's own settings and setup token, so the restore can be
// retried. The server's own environment wins over the export's settings as
// it always does, and public_url comes from this server only.
func Restore(ctx context.Context, pool *pgxpool.Pool, src Source, c *Contents, r io.Reader, opts RestoreOptions) (err error) {
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	report := func(p Progress) {
		if opts.Progress != nil {
			opts.Progress(p)
		}
	}
	m := &c.Manifest

	report(Progress{Step: StepPrepare, Tables: len(m.Tables)})
	if has, err := HasData(ctx, pool); err != nil {
		return err
	} else if has {
		return ErrNotEmpty
	}
	before, err := save(ctx, pool)
	if err != nil {
		return err
	}
	schema, err := database.ReadSchema(ctx, pool)
	if err != nil {
		return err
	}

	moved, committed := false, false
	defer func() {
		if err == nil {
			return
		}
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		if committed {
			if werr := wipe(cctx, pool, before); werr != nil {
				err = errors.Join(err, fmt.Errorf("empty the database again: %w", werr))
			}
		}
		if moved || committed {
			if merr := database.Migrate(cctx, pool, log); merr != nil {
				err = errors.Join(err, merr)
			}
		}
	}()

	if schema.Current != m.SchemaVersion {
		moved = true
		if err := database.MigrateTo(ctx, pool, log, m.SchemaVersion); err != nil {
			return err
		}
	}

	completedAt, err := load(ctx, pool, src, c, r, opts.Passphrase, before, report)
	if err != nil {
		return err
	}
	committed = true

	if m.SchemaVersion < schema.Newest {
		report(Progress{Step: StepMigrate, Tables: len(m.Tables), TablesDone: len(m.Tables)})
		if err := database.Migrate(ctx, pool, log); err != nil {
			return err
		}
	}

	report(Progress{Step: StepCheck, Tables: len(m.Tables), TablesDone: len(m.Tables)})
	rep, err := dbcheck.Run(ctx, pool, dbcheck.Options{Box: src.Box, Checks: src.Checks, Notifiers: src.Notifiers})
	if err != nil {
		return err
	}
	if rep.Failed() > 0 {
		var problems []string
		for _, res := range rep {
			for _, p := range res.Problems {
				problems = append(problems, res.Name+": "+p)
			}
		}
		return fmt.Errorf("the restored database fails check-db: %s", strings.Join(problems, "; "))
	}

	report(Progress{Step: StepFinish, Tables: len(m.Tables), TablesDone: len(m.Tables)})
	return finish(ctx, pool, completedAt)
}

// load copies every table and encrypts the secrets, in one transaction. It
// returns when the source finished its setup, so finish keeps that date.
func load(ctx context.Context, pool *pgxpool.Pool, src Source, c *Contents, r io.Reader, passphrase string,
	before saved, report func(Progress)) (*time.Time, error) {
	m := &c.Manifest
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	var locked bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, int64(restoreLock)).Scan(&locked); err != nil {
		return nil, fmt.Errorf("take the restore lock: %w", err)
	}
	if !locked {
		return nil, ErrRestoreRunning
	}
	// Checked again under the lock: nothing may have arrived meanwhile.
	if has, err := HasData(ctx, tx); err != nil {
		return nil, err
	} else if has {
		return nil, ErrNotEmpty
	}
	// COPY reads values in the session's formats: the ones Export wrote.
	if _, err := tx.Exec(ctx, `SET LOCAL TimeZone = 'UTC'; SET LOCAL DateStyle = 'ISO, YMD';
		SET LOCAL IntervalStyle = 'postgres'`); err != nil {
		return nil, fmt.Errorf("set the session formats: %w", err)
	}

	extra := make([]string, len(m.Tables))
	for i, t := range m.Tables {
		extra[i] = t.Name
	}
	if err := truncate(ctx, tx, extra); err != nil {
		return nil, err
	}

	dr, err := decrypt(r, passphrase)
	if err != nil {
		return nil, err
	}
	entries := make(map[string]Entry, len(m.Entries))
	for _, e := range m.Entries {
		entries[e.Name] = e
	}
	ar := &archiveReader{tr: tar.NewReader(dr), entries: entries}
	for i, t := range m.Tables {
		report(Progress{Step: StepCopy, Table: t.Name, TablesDone: i, Tables: len(m.Tables)})
		if err := copyIn(ctx, tx, ar, t); err != nil {
			return nil, err
		}
	}

	report(Progress{Step: StepSecrets, TablesDone: len(m.Tables), Tables: len(m.Tables)})
	if err := reseal(ctx, tx, src, c); err != nil {
		return nil, err
	}

	// The setup state stays unfinished until the checks pass, with this
	// install's token, so the wizard keeps working if they don't.
	var completedAt *time.Time
	err = tx.QueryRow(ctx, `SELECT setup_completed_at FROM setup_state WHERE id`).Scan(&completedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		_, err = tx.Exec(ctx, `INSERT INTO setup_state (token_ciphertext) VALUES ($1)`, before.token)
	case err == nil:
		_, err = tx.Exec(ctx, `UPDATE setup_state SET setup_completed_at = NULL, token_ciphertext = $1 WHERE id`, before.token)
	}
	if err != nil {
		return nil, fmt.Errorf("store the setup state: %w", err)
	}
	// The restored server is the same instance: agents check the id (and
	// the instance key, a secret setting) before they follow a move here.
	// An export too old to name one leaves this server's id.
	if _, err := tx.Exec(ctx, `UPDATE instance SET id = COALESCE(NULLIF($1, '')::uuid, id), restored_at = now()`, m.InstanceID); err != nil {
		return nil, fmt.Errorf("store the instance id: %w", err)
	}
	// A database serve never started on has no key check yet.
	ct, err := src.Box.Encrypt([]byte(settings.KeyCheckText), settings.KeyCheckContext)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO secret_key_check (ciphertext) VALUES ($1) ON CONFLICT (id) DO NOTHING`, ct); err != nil {
		return nil, fmt.Errorf("store the key check: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return completedAt, nil
}

// copyIn loads one table from its parts and moves its sequences past the
// rows it loaded.
func copyIn(ctx context.Context, tx pgx.Tx, ar *archiveReader, t TableData) error {
	table := pgx.Identifier{t.Name}.Sanitize()
	cols := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		cols[i] = pgx.Identifier{c}.Sanitize()
	}
	sql := fmt.Sprintf("COPY %s (%s) FROM STDIN WITH (FORMAT csv, HEADER true)", table, strings.Join(cols, ", "))
	tag, err := tx.Conn().PgConn().CopyFrom(ctx, &partsReader{a: ar, parts: t.Parts}, sql)
	if err != nil {
		return fmt.Errorf("load %s: %w", t.Name, err)
	}
	if tag.RowsAffected() != t.Rows {
		return damaged("table %s has %d rows, the manifest says %d", t.Name, tag.RowsAffected(), t.Rows)
	}

	rows, err := tx.Query(ctx, `SELECT a.attname, s.seq FROM pg_attribute a,
		LATERAL (SELECT pg_get_serial_sequence($1::text, a.attname) AS seq) s
		WHERE a.attrelid = $1::text::regclass AND a.attnum > 0 AND NOT a.attisdropped AND s.seq IS NOT NULL`, table)
	if err != nil {
		return fmt.Errorf("find the sequences of %s: %w", t.Name, err)
	}
	type sequence struct{ col, seq string }
	seqs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (sequence, error) {
		var s sequence
		return s, row.Scan(&s.col, &s.seq)
	})
	if err != nil {
		return fmt.Errorf("find the sequences of %s: %w", t.Name, err)
	}
	for _, s := range seqs {
		q := fmt.Sprintf(`SELECT setval($1, COALESCE((SELECT max(%s) FROM %s), 0) + 1, false)`, pgx.Identifier{s.col}.Sanitize(), table)
		if _, err := tx.Exec(ctx, q, s.seq); err != nil {
			return fmt.Errorf("reset the sequence of %s.%s: %w", t.Name, s.col, err)
		}
	}
	return nil
}

// reseal encrypts every secret under this server's key: settings, monitor
// configs and push tokens, and notification channel configs. It also
// stores the settings the source set through its environment as this
// server's own, and drops public_url, which each server sets for itself.
func reseal(ctx context.Context, tx pgx.Tx, src Source, c *Contents) error {
	rows, err := tx.Query(ctx, `SELECT key FROM settings WHERE encrypted`)
	if err != nil {
		return fmt.Errorf("read settings: %w", err)
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("read settings: %w", err)
	}
	for _, k := range keys {
		if _, ok := c.Secrets.Settings[k]; !ok {
			return damaged("setting %s has no secret value", k)
		}
	}
	put := func(key string, value json.RawMessage, secret bool) error {
		if !json.Valid(value) {
			return damaged("setting %s is not JSON", key)
		}
		stored := []byte(value)
		if secret {
			ct, err := src.Box.Encrypt(value, settings.SecretContext(key))
			if err != nil {
				return err
			}
			if stored, err = json.Marshal(ct); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO settings (key, value, encrypted, updated_at) VALUES ($1, $2::jsonb, $3, now())
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, encrypted = EXCLUDED.encrypted, updated_at = now()`,
			key, string(stored), secret)
		if err != nil {
			return fmt.Errorf("store setting %s: %w", key, err)
		}
		return nil
	}
	for _, k := range sortedKeys(c.Secrets.Settings) {
		if err := put(k, c.Secrets.Settings[k], true); err != nil {
			return err
		}
	}
	for _, k := range sortedKeys(c.EnvSettings) {
		secret, _ := settings.IsSecret(k)
		if err := put(k, c.EnvSettings[k], secret); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM settings WHERE key = $1`, settings.PublicURL.Name()); err != nil {
		return fmt.Errorf("drop public_url: %w", err)
	}

	if err := resealMonitors(ctx, tx, src, c.Secrets.Monitors); err != nil {
		return err
	}
	if err := resealChannels(ctx, tx, src, c.Secrets.Channels); err != nil {
		return err
	}
	return resealStatusPagePasswords(ctx, tx, src, c.Secrets.StatusPagePasswords)
}

func sortedKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// stored is a row with secrets, as the database holds it.
type stored struct {
	id        int64
	typ       string
	config    json.RawMessage
	pushToken *string
}

func resealMonitors(ctx context.Context, tx pgx.Tx, src Source, secrets []MonitorSecrets) error {
	rows, err := tx.Query(ctx, `SELECT id, type, config, push_token FROM monitors ORDER BY id`)
	if err != nil {
		return fmt.Errorf("read monitors: %w", err)
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (stored, error) {
		var s stored
		return s, row.Scan(&s.id, &s.typ, &s.config, &s.pushToken)
	})
	if err != nil {
		return fmt.Errorf("read monitors: %w", err)
	}
	byID := make(map[int64]MonitorSecrets, len(secrets))
	for _, s := range secrets {
		byID[s.ID] = s
	}
	for _, mon := range all {
		ms := byID[mon.id]
		delete(byID, mon.id)
		var token *string
		switch {
		case mon.pushToken != nil && ms.PushToken == "":
			return damaged("monitor %d: no value for its push token", mon.id)
		case mon.pushToken == nil && ms.PushToken != "":
			return damaged("monitor %d: a push token it doesn't have", mon.id)
		case mon.pushToken != nil:
			ct, err := src.Box.Encrypt([]byte(ms.PushToken), monitor.PushTokenContext)
			if err != nil {
				return err
			}
			token = &ct
		}
		ck, ok := src.Checks.Lookup(mon.typ)
		if !ok {
			return fmt.Errorf("monitor %d: unknown type %q, so its secrets can't be stored", mon.id, mon.typ)
		}
		var paths []string
		if h, ok := ck.(check.SecretHolder); ok {
			paths = h.Secrets()
		}
		cs := crypt.ConfigSecrets{Box: src.Box, Context: monitor.ConfigSecretContext, Paths: paths}
		config, err := cs.Reseal(mon.config, ms.Config)
		if err != nil {
			return damaged("monitor %d: %v", mon.id, err)
		}
		if token == nil && ms.Config == nil {
			continue // nothing secret
		}
		if _, err := tx.Exec(ctx, `UPDATE monitors SET config = $2, push_token = $3 WHERE id = $1`, mon.id, config, token); err != nil {
			return fmt.Errorf("monitor %d: %w", mon.id, err)
		}
	}
	if len(byID) > 0 {
		return damaged("secrets for %d monitors that aren't in the file", len(byID))
	}
	return nil
}

func resealChannels(ctx context.Context, tx pgx.Tx, src Source, secrets []ChannelSecrets) error {
	rows, err := tx.Query(ctx, `SELECT id, type, config FROM notification_channels ORDER BY id`)
	if err != nil {
		return fmt.Errorf("read notification channels: %w", err)
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (stored, error) {
		var s stored
		return s, row.Scan(&s.id, &s.typ, &s.config)
	})
	if err != nil {
		return fmt.Errorf("read notification channels: %w", err)
	}
	byID := make(map[int64]map[string]string, len(secrets))
	for _, s := range secrets {
		byID[s.ID] = s.Config
	}
	for _, ch := range all {
		plain := byID[ch.id]
		delete(byID, ch.id)
		nt, ok := src.Notifiers.Lookup(ch.typ)
		if !ok {
			return fmt.Errorf("notification channel %d: unknown type %q, so its secrets can't be stored", ch.id, ch.typ)
		}
		var paths []string
		if h, ok := nt.(notify.SecretHolder); ok {
			paths = h.Secrets()
		}
		cs := crypt.ConfigSecrets{Box: src.Box, Context: notification.SecretContext, Paths: paths}
		config, err := cs.Reseal(ch.config, plain)
		if err != nil {
			return damaged("notification channel %d: %v", ch.id, err)
		}
		if plain == nil {
			continue // nothing secret
		}
		if _, err := tx.Exec(ctx, `UPDATE notification_channels SET config = $2 WHERE id = $1`, ch.id, config); err != nil {
			return fmt.Errorf("notification channel %d: %w", ch.id, err)
		}
	}
	if len(byID) > 0 {
		return damaged("secrets for %d notification channels that aren't in the file", len(byID))
	}
	return nil
}

func resealStatusPagePasswords(ctx context.Context, tx pgx.Tx, src Source, secrets []StatusPagePasswordSecret) error {
	rows, err := tx.Query(ctx, `SELECT id FROM status_page_passwords ORDER BY id`)
	if err != nil {
		return fmt.Errorf("read status page passwords: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return fmt.Errorf("read status page passwords: %w", err)
	}
	byID := make(map[int64]string, len(secrets))
	for _, s := range secrets {
		byID[s.ID] = s.Password
	}
	for _, id := range ids {
		plain, ok := byID[id]
		delete(byID, id)
		if !ok || plain == "" {
			return damaged("status page password %d: no value for it", id)
		}
		ct, err := src.Box.Encrypt([]byte(plain), statuspage.PasswordContext)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE status_page_passwords SET password = $2 WHERE id = $1`, id, ct); err != nil {
			return fmt.Errorf("status page password %d: %w", id, err)
		}
	}
	if len(byID) > 0 {
		return damaged("secrets for %d status page passwords that aren't in the file", len(byID))
	}
	return nil
}

// finish marks setup finished, on the date the source finished it, and
// wakes the running backends: their settings, the check engine, the
// maintenance windows, the agents' long polls and the display screens.
func finish(ctx context.Context, pool *pgxpool.Pool, completedAt *time.Time) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE setup_state SET setup_completed_at = COALESCE($1, now()), token_ciphertext = NULL,
			token_failures = 0, token_failed_at = NULL, token_locked_until = NULL WHERE id`, completedAt)
		if err != nil {
			return fmt.Errorf("finish setup: %w", err)
		}
		_, err = tx.Exec(ctx, `SELECT pg_notify('settings_changed', ''), pg_notify('monitors_changed', ''),
			pg_notify('maintenance_changed', ''), pg_notify('agent_config_changed', ''),
			pg_notify('incidents_changed', '')`)
		return err
	})
}

// truncate empties every table in Tables that the database has, and the
// tables named in extra, which must all exist.
func truncate(ctx context.Context, tx pgx.Tx, extra []string) error {
	names, err := SchemaTables(ctx, tx)
	if err != nil {
		return err
	}
	var idents []string
	add := func(name string) {
		if id := (pgx.Identifier{name}).Sanitize(); !slices.Contains(idents, id) {
			idents = append(idents, id)
		}
	}
	for _, t := range Tables {
		if slices.Contains(names, t.Name) {
			add(t.Name)
		}
	}
	for _, name := range extra {
		if !slices.Contains(names, name) {
			return fmt.Errorf("table %s is in the export but not in the database", name)
		}
		add(name)
	}
	if len(idents) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, "TRUNCATE "+strings.Join(idents, ", ")+" RESTART IDENTITY CASCADE"); err != nil {
		return fmt.Errorf("empty the tables: %w", err)
	}
	return nil
}

// wipe empties every exported table again after a failed restore, and puts
// back the install's own settings and its setup state.
func wipe(ctx context.Context, pool *pgxpool.Pool, before saved) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := truncate(ctx, tx, nil); err != nil {
			return err
		}
		names, err := SchemaTables(ctx, tx)
		if err != nil {
			return err
		}
		for _, s := range before.settings {
			if _, err := tx.Exec(ctx, `INSERT INTO settings (key, value, encrypted) VALUES ($1, $2::jsonb, $3)`,
				s.key, string(s.value), s.encrypted); err != nil {
				return err
			}
		}
		if slices.Contains(names, "setup_state") {
			if _, err := tx.Exec(ctx, `INSERT INTO setup_state (token_ciphertext) VALUES ($1)`, before.token); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `SELECT pg_notify('settings_changed', '')`)
		return err
	})
}

// archiveReader reads an export's entries in order and checks each one
// against the manifest as it ends.
type archiveReader struct {
	tr      *tar.Reader
	entries map[string]Entry
	name    string
	sum     hash.Hash
	n       int64
}

// open moves to the next entry, which must be want.
func (a *archiveReader) open(want string) error {
	h, err := a.tr.Next()
	if err != nil {
		return damaged("reading %s: %v", want, err)
	}
	if h.Name != want {
		return damaged("found %s where %s should be", h.Name, want)
	}
	a.name, a.sum, a.n = want, sha256.New(), 0
	return nil
}

func (a *archiveReader) Read(p []byte) (int, error) {
	n, err := a.tr.Read(p)
	a.sum.Write(p[:n])
	a.n += int64(n)
	if errors.Is(err, io.EOF) {
		e := a.entries[a.name]
		if a.n != e.Size || hex.EncodeToString(a.sum.Sum(nil)) != e.SHA256 {
			return n, damaged("entry %s doesn't match the manifest", a.name)
		}
	} else if err != nil {
		return n, damaged("reading %s: %v", a.name, err)
	}
	return n, err
}

// partsReader joins a table's parts into one stream.
type partsReader struct {
	a      *archiveReader
	parts  []string
	i      int
	opened bool
}

func (p *partsReader) Read(b []byte) (int, error) {
	for {
		if p.i >= len(p.parts) {
			return 0, io.EOF
		}
		if !p.opened {
			if err := p.a.open(p.parts[p.i]); err != nil {
				return 0, err
			}
			p.opened = true
		}
		n, err := p.a.Read(b)
		if errors.Is(err, io.EOF) {
			p.i++
			p.opened = false
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}
