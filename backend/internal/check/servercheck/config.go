package servercheck

import (
	"encoding/json"
	"path"
	"strconv"
	"strings"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Threshold limits. A threshold of 0 turns it off.
const (
	DefaultPercent = 90
	MaxLoad        = 1000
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
	// Disks overrides DiskPercent for single mounts.
	Disks []DiskThreshold `json:"disks"`
	// Load is a threshold for the 1-minute load average, 0 to MaxLoad. It
	// defaults to 0, off: what load is too high depends on the cores.
	Load *float64 `json:"load"`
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
