package transfer

// Table is one table an export holds.
type Table struct {
	// Name is the table's name.
	Name string
	// History marks a table of history, which an export can leave out.
	History bool
	// Omit lists columns that never leave with an export. Every other
	// column does, new ones included.
	Omit []string
}

// Tables lists every table an export holds, in the order a restore loads
// them: a table comes after the tables it references.
//
// Every table in the schema is either here or in Excluded. A new table
// that is in neither fails TestEveryTableIsListed, and an export refuses
// to run on a database that has one.
var Tables = []Table{
	// Settings changed through the UI. Secret values are in secrets.json.
	{Name: "settings"},
	{Name: "users"},
	// The setup wizard's state, so a restored server doesn't run it again.
	// The setup token and its failure count stay behind.
	{Name: "setup_state", Omit: []string{"token_ciphertext", "token_failures", "token_failed_at", "token_locked_until"}},
	// With their credential hashes, so agents keep working after a move.
	// Which agents the old master told about the move is its own business.
	{Name: "agents", Omit: []string{"moved_told_at"}},
	// Whether an admin revoked the built-in agent, so a restored master
	// doesn't make it again.
	{Name: "builtin_agent_removed"},
	{Name: "monitors"},
	{Name: "monitor_locations"},
	{Name: "notification_channels"},
	{Name: "monitor_channels"},
	{Name: "push_subscriptions"},
	{Name: "status_pages"},
	{Name: "status_page_images"},
	{Name: "status_page_groups"},
	{Name: "status_page_monitors"},
	// Their passwords are in secrets.json.
	{Name: "status_page_passwords"},
	{Name: "displays"},
	{Name: "display_groups"},
	{Name: "display_monitors"},
	{Name: "display_servers"},
	{Name: "display_tokens"},
	{Name: "display_rotations"},
	{Name: "display_rotation_items"},
	{Name: "display_rotation_tokens"},
	{Name: "incidents"},
	{Name: "incident_updates"},
	{Name: "incident_monitors"},
	{Name: "incident_status_pages"},
	{Name: "maintenance_windows"},
	{Name: "maintenance_monitors"},

	// History: check results, rollups, server metrics, events and the
	// notification log.
	{Name: "check_results", History: true},
	{Name: "check_rollups", History: true},
	{Name: "check_location_rollups", History: true},
	{Name: "check_rollup_backfill", History: true},
	{Name: "monitor_events", History: true},
	{Name: "agent_events", History: true},
	{Name: "notifications", History: true},
	{Name: "server_metrics", History: true},
	{Name: "server_metric_rollups", History: true},
	{Name: "server_disk_rollups", History: true},
	{Name: "server_interface_rollups", History: true},
	// Which server alerts are going on, so a moved server sends their
	// ends, and when each server last started.
	{Name: "server_breaches", History: true},
	{Name: "server_boots", History: true},
}

// Excluded lists the tables an export leaves out, each with the reason.
var Excluded = map[string]string{ //nolint:gosec // table names and reasons, not credentials
	"goose_db_version":  "the migrations' own bookkeeping: the manifest has the schema version",
	"instance":          "the instance's id and move state: the manifest names the id, and a restore takes it over",
	"secret_key_check":  "tied to APP_SECRET_KEY: a restored server has its own key",
	"sessions":          "users sign in again on the new server",
	"login_attempts":    "sign-in throttling, only meaningful where it happened",
	"auth_tokens":       "sign-in and reset links stop working after a move",
	"outbox":            "mail waiting to be sent, which may hold sign-in and reset links",
	"housekeeping_runs": "when background jobs last ran on this server",
	"transfer_code":     "a one-time code for a transfer away from this server",
	"scheduled_exports": "the record of this server's own scheduled exports, whose files stay behind",
	"agent_tests":       "tests of monitor drafts that agents run while someone waits for them",
}
