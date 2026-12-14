// Package transfer reads and writes export files: one file that holds a
// complete Statusly master, so it can be restored on another server
// without setting anything up again.
//
// An export file (.statusly) is a tar archive encrypted with age under a
// passphrase (scrypt). The archive holds, in this order:
//
//	data/<table>/000001.csv  one table, as COPY ... (FORMAT csv, HEADER) writes it,
//	                         split into parts of at most PartSize bytes; join the
//	                         parts in order to get the table back
//	settings_env.json        settings set through the environment, which a
//	                         restored server stores as its own
//	secrets.json             every stored secret, decrypted, so the new server
//	                         can encrypt them under its own APP_SECRET_KEY
//	manifest.json            what the file holds, with the SHA-256 of every
//	                         entry before it; last, since it needs their hashes
//
// Every table is read in one REPEATABLE READ READ ONLY transaction, so an
// export is one consistent snapshot while the app keeps running. It needs
// no pg_dump, so it works from the distroless image.
package transfer

import (
	"encoding/json"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/settings"
)

// Extension is an export file's extension.
const Extension = ".statusly"

// Format names the file format in the manifest.
const Format = "statusly-export"

// FormatVersion is the version of the file format this package writes. A
// change a reader of an older version can't handle raises it.
const FormatVersion = 1

// MinPassphrase is the shortest passphrase an export takes, in characters.
// The export_passphrase setting checks the same length.
const MinPassphrase = settings.MinExportPassphrase

// ScryptWorkFactor is the log2 of scrypt's cost when a passphrase is turned
// into the file key. scrypt needs 128 * 8 * 2^factor bytes: 16 takes 64 MiB
// and about a quarter of a second, which fits next to a running backend.
// age's default, 18, would take 256 MiB of the backend's 512.
const ScryptWorkFactor = 16

// PartSize is the largest data part. An export holds one part in memory at
// a time, so a big table doesn't fill it.
const PartSize = 8 << 20

// The names of the entries besides the data parts.
const (
	ManifestName    = "manifest.json"
	SecretsName     = "secrets.json"
	EnvSettingsName = "settings_env.json"
	dataDir         = "data/"
)

// Manifest describes an export file.
type Manifest struct {
	// Format is always "statusly-export".
	Format string `json:"format"`
	// FormatVersion is the version of the file format.
	FormatVersion int `json:"format_version"`
	// AppVersion is the version of the binary that wrote it.
	AppVersion string `json:"app_version"`
	// SchemaVersion is the newest migration of the database it came from.
	SchemaVersion int64 `json:"schema_version"`
	// InstanceID is the id of the instance it came from.
	InstanceID string `json:"instance_id"`
	// CreatedAt is when the snapshot was taken.
	CreatedAt time.Time `json:"created_at"`
	// PublicURL is the public_url of the instance it came from.
	PublicURL string `json:"public_url"`
	// History says whether the history tables are in it.
	History bool `json:"history"`
	// Final says the export was taken in move mode: the old server took no
	// changes after it, so it holds everything up to the move.
	Final bool `json:"final,omitempty"`
	// Tables lists the tables in it, in the order a restore loads them.
	Tables []TableData `json:"tables"`
	// Entries lists every entry of the archive before the manifest.
	Entries []Entry `json:"entries"`
}

// TableData is one table in an export.
type TableData struct {
	Name    string   `json:"name"`
	History bool     `json:"history"`
	Columns []string `json:"columns"`
	Rows    int64    `json:"rows"`
	// Parts are the entries that hold the table, in order.
	Parts []string `json:"parts"`
}

// Entry is one entry of the archive.
type Entry struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Secrets holds every stored secret, decrypted. It is only ever written
// inside the encrypted file.
type Secrets struct {
	// Settings holds secret settings by key, as JSON values: the stored
	// ones, and the ones set through the environment, which win.
	Settings map[string]json.RawMessage `json:"settings"`
	// Monitors holds the secrets of every monitor that has any.
	Monitors []MonitorSecrets `json:"monitors"`
	// Channels holds the secrets of every notification channel that has
	// any.
	Channels []ChannelSecrets `json:"notification_channels"`
	// StatusPagePasswords holds every status page password.
	StatusPagePasswords []StatusPagePasswordSecret `json:"status_page_passwords"`
}

// StatusPagePasswordSecret is one status page password, by its row's id.
type StatusPagePasswordSecret struct {
	ID       int64  `json:"id"`
	Password string `json:"password"`
}

// MonitorSecrets are one monitor's secrets.
type MonitorSecrets struct {
	ID int64 `json:"id"`
	// PushToken is a push monitor's token.
	PushToken string `json:"push_token,omitempty"`
	// Config holds the config's secrets by path, such as
	// "basic_auth.password".
	Config map[string]string `json:"config,omitempty"`
}

// ChannelSecrets are one notification channel's secrets.
type ChannelSecrets struct {
	ID     int64             `json:"id"`
	Config map[string]string `json:"config"`
}
