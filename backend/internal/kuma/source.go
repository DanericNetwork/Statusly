// Package kuma imports an Uptime Kuma instance: its monitors, notifications,
// status pages and maintenance windows, from the JSON backup of Uptime Kuma
// 1.x ("Export backup") or from its kuma.db (1.23 and 2.x, SQLite).
//
// Read turns either file into a Source, Convert turns a Source into a
// config file (internal/configdoc), and the config import previews and
// writes it, so a Kuma import is validated exactly like any other. What
// Statusly can't take, such as a notification type it has no channel for,
// is left out and listed in the Result. History is never imported.
//
// Reading SQLite pulls in modernc.org/sqlite (pure Go, so CGO_ENABLED=0
// builds keep working). Only this package imports it.
package kuma

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Source is what an Uptime Kuma file holds, in one shape for both inputs.
// Ids are Kuma's own, used only to link the objects to each other.
type Source struct {
	// Format is FormatBackup or FormatSQLite.
	Format string `json:"format"`
	// Version is Kuma's version, as exact as the file tells it: the
	// backup names it, a kuma.db only tells 1.x from 2.x.
	Version       string         `json:"version"`
	Monitors      []Monitor      `json:"-"`
	Notifications []Notification `json:"-"`
	Pages         []Page         `json:"-"`
	Maintenance   []Maintenance  `json:"-"`
}

// The formats Read takes.
const (
	FormatBackup = "backup"
	FormatSQLite = "sqlite"
)

// Monitor is a Kuma monitor, with the settings the import reads.
type Monitor struct {
	ID         int64
	Name       string
	Type       string
	Active     bool
	Interval   int64
	Retries    int64
	Timeout    float64 // seconds; 0 is Kuma's default
	UpsideDown bool

	URL          string
	Method       string
	Headers      string // JSON object, as Kuma stores it
	Body         string
	BodyEncoding string
	AuthMethod   string
	BasicUser    string
	BasicPass    string
	IgnoreTLS    bool
	MaxRedirects int64
	Accepted     []string

	Keyword       string
	InvertKeyword bool
	JSONPath      string
	JSONOperator  string // 2.x; 1.x compares with ==
	Expected      string

	Hostname  string
	Port      int64
	DNSType   string
	DNSServer string

	DockerContainer string

	Tags          []Tag
	Notifications []int64
}

// Tag is a tag on a monitor; Value may be empty.
type Tag struct {
	Name  string
	Value string
}

// Notification is a Kuma notification. Config is its settings, as Kuma
// keeps them: one JSON object with the type in it.
type Notification struct {
	ID        int64
	Name      string
	Type      string
	Active    bool
	IsDefault bool
	Config    map[string]any
}

// Page is a status page.
type Page struct {
	Slug        string
	Title       string
	Description string
	Theme       string
	Published   bool
	SearchIndex bool
	FooterText  string
	CustomCSS   string
	Analytics   bool
	Groups      []Group
}

// Group is a section of a page, with its monitors in order.
type Group struct {
	Name     string
	Monitors []int64
}

// Maintenance is a maintenance window. Dates and times are wall clock in
// TimeZone, as Kuma writes them.
type Maintenance struct {
	ID          int64
	Title       string
	Description string
	Active      bool
	Strategy    string
	StartDate   string
	EndDate     string
	StartTime   string // HH:MM
	EndTime     string
	Weekdays    []int // 0 is Sunday
	DaysOfMonth []int
	IntervalDay int64
	Duration    int64 // seconds; 0 when the schema predates it
	TimeZone    string
	Monitors    []int64
}

// ErrNotKuma means the file is neither a Kuma backup nor a kuma.db.
var ErrNotKuma = errors.New("not an Uptime Kuma backup or database")

// ErrMariaDB means the file is Kuma 2.x's database config: its data is in
// MariaDB, which the import doesn't read.
var ErrMariaDB = errors.New("uptime kuma on mariadb")

var sqliteMagic = []byte("SQLite format 3\x00")

// MaxBackup bounds a JSON backup; a kuma.db may be far larger, as it holds
// the history.
const MaxBackup = 64 << 20

// ReadFile reads the Kuma file at path: a kuma.db or a JSON backup.
func ReadFile(ctx context.Context, path string) (Source, error) {
	path = filepath.Clean(path)
	f, err := os.Open(path)
	if err != nil {
		return Source{}, err
	}
	head := make([]byte, len(sqliteMagic))
	n, _ := f.Read(head)
	info, statErr := f.Stat()
	_ = f.Close()
	if statErr != nil {
		return Source{}, statErr
	}
	if bytes.Equal(head[:n], sqliteMagic) {
		return readSQLite(ctx, path)
	}
	if info.Size() > MaxBackup {
		return Source{}, fmt.Errorf("%w: larger than a backup", ErrNotKuma)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Source{}, err
	}
	return readBackup(raw)
}
