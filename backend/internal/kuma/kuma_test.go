package kuma

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/configdoc"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// The fixtures come from real installs: Uptime Kuma 1.23.16 and 2.5.13 in
// Docker, filled through Kuma's own socket API with every monitor and
// notification type the import maps and a few it doesn't, then stopped so
// kuma.db holds everything. backup-1.23.json is 1.23's Export backup of the
// same instance. Users, settings and API keys were deleted from the
// databases afterwards.
var fixtures = []string{"backup-1.23.json", "kuma-1.23.db", "kuma-2.x.db"}

var today = time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)

// golden is what a fixture converts to.
type golden struct {
	Source   Source             `json:"source"`
	Document configdoc.Document `json:"document"`
	Skipped  []Skipped          `json:"skipped"`
	Notes    []Note             `json:"notes"`
	Push     []string           `json:"push"`
}

// TestGolden converts every fixture and compares the result with its
// golden file; go test -run TestGolden -update rewrites them.
func TestGolden(t *testing.T) {
	for _, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			src, err := ReadFile(t.Context(), filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			res := Convert(src, Options{DockerAgent: "edge", Today: today})
			if _, err := configdoc.Parse(mustEncode(t, res.Doc)); err != nil {
				t.Fatalf("the converted file doesn't parse: %v", err)
			}
			var b bytes.Buffer
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			if err := enc.Encode(golden{Source: src, Document: res.Doc, Skipped: res.Skipped, Notes: res.Notes, Push: res.Push}); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("testdata", strings.TrimSuffix(name, filepath.Ext(name))+".golden.json")
			if *update {
				if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run with -update to write it)", err)
			}
			if !bytes.Equal(b.Bytes(), want) {
				t.Errorf("%s differs from the conversion (run with -update to rewrite it):\n%s", path, b.String())
			}
		})
	}
}

func mustEncode(t *testing.T, doc configdoc.Document) []byte {
	t.Helper()
	b, err := configdoc.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestEveryTypeMapped checks the fixtures cover what the import maps, so
// the golden files test every type.
func TestEveryTypeMapped(t *testing.T) {
	src, err := ReadFile(t.Context(), filepath.Join("testdata", "kuma-2.x.db"))
	if err != nil {
		t.Fatal(err)
	}
	res := Convert(src, Options{DockerAgent: "edge", Today: today})
	var monitors, channels []string
	for _, m := range res.Doc.Monitors {
		monitors = append(monitors, m.Type)
	}
	for _, c := range res.Doc.Channels {
		channels = append(channels, c.Type)
	}
	for _, typ := range []string{"http", "tcp", "ping", "dns", "push", "docker"} {
		if !slices.Contains(monitors, typ) {
			t.Errorf("no %s monitor in the fixture", typ)
		}
	}
	for _, typ := range []string{"discord", "slack", "telegram", "webhook", "ntfy", "gotify", "email"} {
		if !slices.Contains(channels, typ) {
			t.Errorf("no %s channel in the fixture", typ)
		}
	}
	var recurrences []string
	for _, w := range res.Doc.MaintenanceWindows {
		recurrences = append(recurrences, *w.Recurrence)
	}
	for _, r := range []string{"once", "weekly", "monthly"} {
		if !slices.Contains(recurrences, r) {
			t.Errorf("no %s window in the fixture", r)
		}
	}
	if len(res.Doc.StatusPages) != 2 {
		t.Errorf("pages = %d, want 2", len(res.Doc.StatusPages))
	}
	skipped := map[string]bool{}
	for _, s := range res.Skipped {
		skipped[s.Name] = true
	}
	for _, name := range []string{"Pushover phone", "Backend services", "Sensor bus", "CAA record", "Manual freeze"} {
		if !skipped[name] {
			t.Errorf("%s isn't listed as skipped", name)
		}
	}
}

func TestDockerWithoutAgent(t *testing.T) {
	src, err := ReadFile(t.Context(), filepath.Join("testdata", "kuma-1.23.db"))
	if err != nil {
		t.Fatal(err)
	}
	res := Convert(src, Options{Today: today})
	for _, m := range res.Doc.Monitors {
		if m.Type == "docker" {
			t.Errorf("docker monitor %s imported without an agent", m.Name)
		}
	}
	if !slices.ContainsFunc(res.Skipped, func(s Skipped) bool { return s.Name == "Redis container" }) {
		t.Errorf("docker monitor isn't listed as skipped: %v", res.Skipped)
	}
	// The page that showed it says so.
	if !slices.ContainsFunc(res.Notes, func(n Note) bool {
		return n.Kind == KindStatusPage && strings.Contains(n.Message, "Redis container")
	}) {
		t.Errorf("no note that the page lost the docker monitor: %v", res.Notes)
	}
}

func TestReadRefuses(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]struct {
		body string
		want error
	}{
		"other.json":     {`{"format": "statusly.config/v1"}`, ErrNotKuma},
		"garbage.bin":    {"\x00\x01not json", ErrNotKuma},
		"db-config.json": {`{"type": "embedded-mariadb"}`, ErrMariaDB},
		"broken.db":      {"SQLite format 3\x00" + strings.Repeat("x", 200), ErrNotKuma},
	}
	for name, c := range cases {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(c.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadFile(t.Context(), path); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", name, err, c.want)
		}
	}
}

func TestLabel(t *testing.T) {
	doc := configdoc.Document{Monitors: make([]configdoc.Monitor, 13)}
	doc.Monitors[1].Name, doc.Monitors[12].Name = "A", "L"
	cases := map[string]string{
		"$.monitors[1].config.url":    "Monitor “A” · config.url",
		"$.monitors[12].interval":     "Monitor “L” · interval",
		"$.monitors[1]":               "Monitor “A”",
		"$.monitors[1].channels[0]":   "Monitor “A” · channels[0]",
		"$.status_pages[0].groups[0]": "$.status_pages[0].groups[0]",
		"$.monitors[123].config.url":  "$.monitors[123].config.url",
		"$":                           "$",
	}
	for path, want := range cases {
		if got := label(doc, path); got != want {
			t.Errorf("label(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestLeaveOut(t *testing.T) {
	src, err := ReadFile(t.Context(), filepath.Join("testdata", "kuma-2.x.db"))
	if err != nil {
		t.Fatal(err)
	}
	res := Convert(src, Options{DockerAgent: "edge", Today: today})
	objects, ok := refused(res.Doc, map[string]string{
		"$.channels[0].config.url": "Enter a URL.",
		"$.monitors[0].interval":   "Too short.",
		"$.monitors[0].config.url": "Bad.",
	})
	if !ok || len(objects) != 2 {
		t.Fatalf("refused = %v %v", objects, ok)
	}
	if _, ok := refused(res.Doc, map[string]string{"$": "Broken."}); ok {
		t.Error("a problem in no object is solvable")
	}
	res.leaveOut(objects)
	for _, m := range res.Doc.Monitors {
		if m.Ref == "api" {
			t.Error("API is still there")
		}
		if slices.Contains(*m.Channels, "team-discord") {
			t.Errorf("%s still links the dropped channel", m.Name)
		}
	}
	for _, p := range res.Doc.StatusPages {
		for _, g := range *p.Groups {
			for _, pm := range g.Monitors {
				if pm.Monitor == "api" {
					t.Errorf("page %s still shows API", p.Title)
				}
			}
		}
	}
	for _, w := range res.Doc.MaintenanceWindows {
		if slices.Contains(*w.Monitors, "api") {
			t.Errorf("window %s still covers API", w.Title)
		}
	}
	if !slices.ContainsFunc(res.Skipped, func(s Skipped) bool {
		return s.Name == "API" && s.Reason == "Statusly refuses it: config.url: Bad."
	}) {
		t.Errorf("skipped = %+v", res.Skipped)
	}
}

func TestMappingDetails(t *testing.T) {
	if m, ok := discordMention("<@&12345>"); !ok || m != "12345" {
		t.Errorf("role mention = %q %v", m, ok)
	}
	if _, ok := discordMention("Alert!"); ok {
		t.Error("free text read as a mention")
	}
	for path, simple := range map[string]bool{
		"data.status": true, "$.data.items[0].status": true, "items.0.name": true,
		"$count(workers)": false, "data[status='up']": false, "": false,
	} {
		if simplePath.MatchString(path) != simple {
			t.Errorf("simplePath(%q) = %v", path, !simple)
		}
	}
	got := tags([]Tag{{Name: "prod"}, {Name: "team", Value: "core"}, {Name: "prod"}, {Name: " "}})
	if strings.Join(got, ",") != "prod,team:core" {
		t.Errorf("tags = %v", got)
	}
	if s := freeSlug("status", map[string]bool{}); s != "status-page" {
		t.Errorf("freeSlug(status) = %q", s)
	}
	if s := freeSlug("status", map[string]bool{"status-page": true}); s != "status-page-2" {
		t.Errorf("freeSlug(status) taken = %q", s)
	}
}
