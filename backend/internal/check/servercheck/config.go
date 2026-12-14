package servercheck

import (
	"encoding/json"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Threshold and alert limits. A threshold of 0 turns it off.
const (
	DefaultPercent = 90
	MaxLoad        = 1000
	// DefaultForMinutes is how long a breach of CPU, memory, swap or load
	// lasts before its action, unless set: a short spike is no news. A
	// disk fills up slowly, so a disk's breach acts at once by default.
	DefaultForMinutes = 5
	MaxForMinutes     = 24 * 60
)

// What a server monitor does about a breach of a metric (Alert.Action).
const (
	// ActionOff doesn't watch the metric: it is never breached, whatever
	// its threshold.
	ActionOff = "off"
	// ActionNotify sends a server alert once a breach has lasted its time,
	// and another when it ends; the monitor stays up.
	ActionNotify = "notify"
	// ActionDown takes the monitor down once a breach has lasted its time.
	ActionDown = "down"
)

// Config is a server monitor's config. Every setting is optional; parse
// fills in the defaults, so after it no pointer is nil.
type Config struct {
	// CPUPercent, MemoryPercent and DiskPercent are 0 to 100 and default
	// to DefaultPercent. DiskPercent applies to every mount without its
	// own entry in Disks.
	CPUPercent    *float64 `json:"cpu_percent"`
	MemoryPercent *float64 `json:"memory_percent"`
	DiskPercent   *float64 `json:"disk_percent"`
	// SwapPercent is 0 to 100 and defaults to 0, off: plenty of servers
	// keep idle pages in swap.
	SwapPercent *float64 `json:"swap_percent"`
	// Disks overrides DiskPercent for single mounts.
	Disks []DiskThreshold `json:"disks"`
	// Load is a threshold for the 1-minute load average, 0 to MaxLoad. It
	// defaults to 0, off: what load is too high depends on the cores.
	Load *float64 `json:"load"`
	// Alerts say what a breach of each metric does, and after how long.
	Alerts Alerts `json:"alerts"`
	// NotifyReboot sends a server alert when the server restarted. It
	// defaults to true.
	NotifyReboot *bool `json:"notify_reboot"`
}

// Alerts hold an Alert per metric; Disk is for every mount.
type Alerts struct {
	CPU    *Alert `json:"cpu"`
	Memory *Alert `json:"memory"`
	Swap   *Alert `json:"swap"`
	Disk   *Alert `json:"disk"`
	Load   *Alert `json:"load"`
}

// Alert is what a breach of a metric does: Action (ActionNotify by
// default) once it has lasted ForMinutes, 0 to MaxForMinutes
// (DefaultForMinutes by default, 0 for a disk).
type Alert struct {
	Action     string `json:"action"`
	ForMinutes *int   `json:"for_minutes"`
}

// For is how long a breach lasts before its action.
func (a Alert) For() time.Duration {
	return time.Duration(*a.ForMinutes) * time.Minute
}

// DiskThreshold is the threshold for one mount. A Percent of 0 ignores
// the mount.
type DiskThreshold struct {
	Mount   string   `json:"mount"`
	Percent *float64 `json:"percent"`
}

// ParseConfig decodes and checks a config and fills in the defaults. A
// problem with one setting is a check.FieldErrors.
func ParseConfig(raw json.RawMessage) (Config, error) {
	var c Config
	if err := check.Decode(raw, &c); err != nil {
		return c, err
	}
	fields := check.FieldErrors{}
	for _, p := range []struct {
		name  string
		value **float64
		def   float64
	}{
		{"cpu_percent", &c.CPUPercent, DefaultPercent},
		{"memory_percent", &c.MemoryPercent, DefaultPercent},
		{"disk_percent", &c.DiskPercent, DefaultPercent},
		{"swap_percent", &c.SwapPercent, 0},
	} {
		if *p.value == nil {
			*p.value = new(p.def)
		}
		if v := **p.value; v < 0 || v > 100 {
			fields[p.name] = percentMessage
		}
	}
	if c.Load == nil {
		c.Load = new(float64)
	}
	if v := *c.Load; v < 0 || v > MaxLoad {
		fields["load"] = "Use a load of 0 to " + strconv.Itoa(MaxLoad) + "."
	}
	for _, a := range []struct {
		metric string
		value  **Alert
	}{
		{MetricCPU, &c.Alerts.CPU},
		{MetricMemory, &c.Alerts.Memory},
		{MetricSwap, &c.Alerts.Swap},
		{MetricDisk, &c.Alerts.Disk},
		{MetricLoad, &c.Alerts.Load},
	} {
		parseAlert(a.metric, a.value, fields)
	}
	if c.NotifyReboot == nil {
		c.NotifyReboot = new(true)
	}

	if len(c.Disks) > MaxDisks {
		fields["disks"] = "Use at most " + strconv.Itoa(MaxDisks) + " mounts."
	}
	seen := map[string]bool{}
	for i := range c.Disks {
		d := &c.Disks[i]
		at := "disks." + strconv.Itoa(i) + "."
		d.Mount = strings.TrimSpace(d.Mount)
		switch {
		case !strings.HasPrefix(d.Mount, "/"):
			fields[at+"mount"] = "Enter a mount point that starts with /."
		case len(d.Mount) > MaxMountLength:
			fields[at+"mount"] = "Use at most " + strconv.Itoa(MaxMountLength) + " characters."
		default:
			// /proc never lists a mount point with a trailing slash, so
			// "/data/" has to become "/data" to match.
			d.Mount = path.Clean(d.Mount)
			if seen[d.Mount] {
				fields[at+"mount"] = "Each mount only once."
			}
			seen[d.Mount] = true
		}
		if d.Percent == nil || *d.Percent < 0 || *d.Percent > 100 {
			fields[at+"percent"] = percentMessage
		}
	}
	if len(fields) > 0 {
		return c, fields
	}
	return c, nil
}

const percentMessage = "Use 0 to 100 percent."

// parseAlert fills in the defaults of a metric's alert and checks it.
func parseAlert(metric string, value **Alert, fields check.FieldErrors) {
	if *value == nil {
		*value = &Alert{}
	}
	a := *value
	at := "alerts." + metric + "."
	switch a.Action {
	case "":
		a.Action = ActionNotify
	case ActionOff, ActionNotify, ActionDown:
	default:
		fields[at+"action"] = `Use "off", "notify" or "down".`
	}
	if a.ForMinutes == nil {
		minutes := DefaultForMinutes
		if metric == MetricDisk {
			minutes = 0
		}
		a.ForMinutes = &minutes
	}
	if v := *a.ForMinutes; v < 0 || v > MaxForMinutes {
		fields[at+"for_minutes"] = "Use 0 to " + strconv.Itoa(MaxForMinutes) + " minutes."
	}
}

// Alert is a metric's alert setting.
func (c Config) Alert(metric string) Alert {
	var a *Alert
	switch metric {
	case MetricCPU:
		a = c.Alerts.CPU
	case MetricMemory:
		a = c.Alerts.Memory
	case MetricSwap:
		a = c.Alerts.Swap
	case MetricDisk:
		a = c.Alerts.Disk
	case MetricLoad:
		a = c.Alerts.Load
	}
	if a == nil {
		return Alert{Action: ActionOff, ForMinutes: new(0)}
	}
	return *a
}

// MountPercent is the threshold for a mount: its own entry, else
// DiskPercent. 0 means the mount isn't checked.
func (c Config) MountPercent(mount string) float64 {
	for _, d := range c.Disks {
		if d.Mount == mount {
			return *d.Percent
		}
	}
	return *c.DiskPercent
}
