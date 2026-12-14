package servercheck

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

func TestParse(t *testing.T) {
	disks := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = `{"mount": "/m` + strconv.Itoa(i) + `", "percent": 90}`
		}
		return `{"disks": [` + strings.Join(parts, ",") + `]}`
	}
	tests := []struct {
		name   string
		config string
		want   Config // checked when no error is expected
		fields check.FieldErrors
		err    string
	}{
		{name: "defaults", config: `{}`, want: Config{
			CPUPercent: new(90.0), MemoryPercent: new(90.0), DiskPercent: new(90.0), SwapPercent: new(0.0), Load: new(0.0),
			Alerts: Alerts{
				CPU: notify(5), Memory: notify(5), Swap: notify(5), Disk: notify(0), Load: notify(5),
			},
			NotifyReboot: new(true),
		}},
		{
			name: "everything",
			config: `{"cpu_percent": 0, "memory_percent": 100, "disk_percent": 80.5, "swap_percent": 50, "load": 4,
				"disks": [{"mount": " /data/ ", "percent": 95}, {"mount": "/", "percent": 0}],
				"alerts": {"cpu": {"action": "down"}, "memory": {"for_minutes": 30}, "swap": {"action": "off", "for_minutes": 0},
					"disk": {"action": "down", "for_minutes": 1440}, "load": {"action": "notify", "for_minutes": 0}},
				"notify_reboot": false}`,
			want: Config{
				CPUPercent: new(0.0), MemoryPercent: new(100.0), DiskPercent: new(80.5), SwapPercent: new(50.0), Load: new(4.0),
				Disks: []DiskThreshold{{Mount: "/data", Percent: new(95.0)}, {Mount: "/", Percent: new(0.0)}},
				Alerts: Alerts{
					CPU:    &Alert{Action: ActionDown, ForMinutes: new(5)},
					Memory: notify(30),
					Swap:   &Alert{Action: ActionOff, ForMinutes: new(0)},
					Disk:   &Alert{Action: ActionDown, ForMinutes: new(1440)},
					Load:   notify(0),
				},
				NotifyReboot: new(false),
			},
		},
		{name: "most disks", config: disks(MaxDisks)},
		{
			name:   "out of range",
			config: `{"cpu_percent": 101, "memory_percent": -1, "disk_percent": 100.5, "swap_percent": 101, "load": 1001}`,
			fields: check.FieldErrors{
				"cpu_percent": "Use 0 to 100 percent.", "memory_percent": "Use 0 to 100 percent.",
				"disk_percent": "Use 0 to 100 percent.", "swap_percent": "Use 0 to 100 percent.", "load": "Use a load of 0 to 1000.",
			},
		},
		{
			name:   "bad alerts",
			config: `{"alerts": {"cpu": {"action": "page"}, "disk": {"for_minutes": -1}, "load": {"for_minutes": 1441}}}`,
			fields: check.FieldErrors{
				"alerts.cpu.action":       `Use "off", "notify" or "down".`,
				"alerts.disk.for_minutes": "Use 0 to 1440 minutes.",
				"alerts.load.for_minutes": "Use 0 to 1440 minutes.",
			},
		},
		{name: "minutes of a fraction", config: `{"alerts": {"cpu": {"for_minutes": 1.5}}}`, fields: check.FieldErrors{"alerts.cpu.for_minutes": "Use a whole number."}},
		{name: "negative load", config: `{"load": -0.5}`, fields: check.FieldErrors{"load": "Use a load of 0 to 1000."}},
		{name: "too many disks", config: disks(MaxDisks + 1), fields: check.FieldErrors{"disks": "Use at most 32 mounts."}},
		{
			name:   "bad disks",
			config: `{"disks": [{"mount": "data", "percent": 90}, {"mount": "/data", "percent": 101}, {"mount": "/data/"}, {"mount": "/` + strings.Repeat("a", MaxMountLength) + `", "percent": 1}]}`,
			fields: check.FieldErrors{
				"disks.0.mount":   "Enter a mount point that starts with /.",
				"disks.1.percent": "Use 0 to 100 percent.",
				"disks.2.mount":   "Each mount only once.",
				"disks.2.percent": "Use 0 to 100 percent.",
				"disks.3.mount":   "Use at most 256 characters.",
			},
		},
		{name: "wrong kind", config: `{"cpu_percent": "high"}`, fields: check.FieldErrors{"cpu_percent": "Use a number."}},
		{name: "unknown setting", config: `{"cpu": 90}`, err: `unknown setting "cpu"`},
		{name: "unknown alert", config: `{"alerts": {"network": {}}}`, err: `unknown setting "network"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseConfig(json.RawMessage(tt.config))
			var fields check.FieldErrors
			switch {
			case tt.fields != nil:
				if !errors.As(err, &fields) || !reflect.DeepEqual(fields, tt.fields) {
					t.Errorf("err = %v, want %v", err, tt.fields)
				}
			case tt.err != "":
				if err == nil || errors.As(err, &fields) || !strings.Contains(err.Error(), tt.err) {
					t.Errorf("err = %v, want %q", err, tt.err)
				}
			case err != nil:
				t.Errorf("err = %v", err)
			case tt.want.CPUPercent != nil && !reflect.DeepEqual(got, tt.want):
				t.Errorf("parse = %s, want %s", show(got), show(tt.want))
			}
		})
	}
}

func notify(minutes int) *Alert {
	return &Alert{Action: ActionNotify, ForMinutes: &minutes}
}

func show(c Config) string {
	b, _ := json.Marshal(c)
	return string(b)
}

func parse(t *testing.T, raw string) Config {
	t.Helper()
	c, err := ParseConfig(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// allDown takes the monitor down at the first breach of any metric, the
// way every breach did before alert settings.
const allDown = `"alerts": {"cpu": {"action": "down", "for_minutes": 0}, "memory": {"action": "down", "for_minutes": 0},
	"swap": {"action": "down", "for_minutes": 0}, "disk": {"action": "down", "for_minutes": 0}, "load": {"action": "down", "for_minutes": 0}}`

func TestAssessSample(t *testing.T) {
	// healthy is 12% CPU, 40% memory, 25% swap, a load of 7.2 and disks
	// at 71% and 96%.
	healthy := Metrics{
		CPUPercent: 12.4, Load1: 7.2, MemoryUsedBytes: 40, MemoryTotalBytes: 100, SwapUsedBytes: 1, SwapTotalBytes: 4,
		Disks: []Disk{
			{Mount: "/", UsedBytes: 71, AvailableBytes: 29, TotalBytes: 105},
			{Mount: "/data", UsedBytes: 96, AvailableBytes: 4, TotalBytes: 100},
		},
	}
	tests := []struct {
		name    string
		config  string
		metrics Metrics
		status  check.Status
		message string
	}{
		{
			name: "up", config: `{"disks": [{"mount": "/data", "percent": 0}]}`, metrics: healthy, status: check.Up,
			message: "CPU 12%, memory 40%, load 7.20, fullest disk /data at 96%.",
		},
		{
			name: "up without disks", config: `{}`, metrics: Metrics{CPUPercent: 3, Load1: 0.52}, status: check.Up,
			message: "CPU 3%, memory 0%, load 0.52.",
		},
		{
			name: "disk over the default", config: `{` + allDown + `}`, metrics: healthy, status: check.Down,
			message: "Disk /data is 96% full (threshold 90%).",
		},
		{
			name: "a breach that only notifies keeps it up", config: `{}`, metrics: healthy, status: check.Up,
			message: "Disk /data is 96% full (threshold 90%).",
		},
		{
			name: "per-mount threshold", config: `{"disk_percent": 50, "disks": [{"mount": "/data", "percent": 97}], ` + allDown + `}`, metrics: healthy, status: check.Down,
			message: "Disk / is 71% full (threshold 50%).",
		},
		{
			name: "disk threshold off", config: `{"disk_percent": 0, ` + allDown + `}`, metrics: healthy, status: check.Up,
			message: "CPU 12%, memory 40%, load 7.20, fullest disk /data at 96%.",
		},
		{
			name: "disk action off", config: `{"disks": [{"mount": "/", "percent": 50}], "alerts": {"disk": {"action": "off"}}}`, metrics: healthy, status: check.Up,
			message: "CPU 12%, memory 40%, load 7.20, fullest disk /data at 96%.",
		},
		{
			name:    "several",
			config:  `{"cpu_percent": 10, "memory_percent": 39.5, "swap_percent": 20, "load": 4, "disk_percent": 95, ` + allDown + `}`,
			metrics: healthy, status: check.Down,
			message: "CPU is at 12% (threshold 10%). Memory is at 40% (threshold 39.5%). Swap is at 25% (threshold 20%). Load is 7.20 (threshold 4). Disk /data is 96% full (threshold 95%).",
		},
		{
			name: "no swap", config: `{"swap_percent": 1, "disk_percent": 0, ` + allDown + `}`, metrics: Metrics{CPUPercent: 3, Load1: 0.52, SwapUsedBytes: 0, SwapTotalBytes: 0}, status: check.Up,
			message: "CPU 3%, memory 0%, load 0.52.",
		},
		{
			name: "at the threshold", config: `{"cpu_percent": 12.4, "memory_percent": 40, "swap_percent": 25, "disk_percent": 96, ` + allDown + `}`, metrics: healthy, status: check.Up,
			message: "CPU 12%, memory 40%, load 7.20, fullest disk /data at 96%.",
		},
	}
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := Assess(parse(t, tt.config), tt.metrics, at, nil)
			if a.Status != tt.status || a.Message != tt.message {
				t.Errorf("Assess = %s %q, want %s %q", a.Status, a.Message, tt.status, tt.message)
			}
		})
	}
}

// A breach acts once it has lasted its alert's time, keeps when it started
// across samples, and ends when a sample no longer has it.
func TestAssessOverTime(t *testing.T) {
	cfg := parse(t, `{"cpu_percent": 50, "alerts": {"cpu": {"action": "down", "for_minutes": 2}, "disk": {"action": "notify", "for_minutes": 1}}}`)
	busy := Metrics{CPUPercent: 80, Disks: []Disk{{Mount: "/", UsedBytes: 95, AvailableBytes: 5}}}
	t0 := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	first := Assess(cfg, busy, t0, nil)
	if first.Status != check.Up || len(first.Breaches) != 2 || first.Breaches[0].Acting || first.Breaches[1].Acting {
		t.Fatalf("first sample = %+v, want up with two breaches not acting yet", first)
	}

	minute := Assess(cfg, busy, t0.Add(time.Minute), first.Open())
	cpu, disk := minute.Breaches[0], minute.Breaches[1]
	if minute.Status != check.Up || cpu.Acting || !disk.Acting || disk.Action != ActionNotify || !disk.Since.Equal(t0) {
		t.Errorf("after a minute = %+v, want up with the disk's breach acting since %v", minute, t0)
	}

	two := Assess(cfg, busy, t0.Add(2*time.Minute), minute.Open())
	if two.Status != check.Down || !two.Breaches[0].Acting {
		t.Errorf("after two minutes = %+v, want down", two)
	}

	calm := Metrics{CPUPercent: 10, Disks: []Disk{{Mount: "/", UsedBytes: 95, AvailableBytes: 5}}}
	ended := Assess(cfg, calm, t0.Add(3*time.Minute), two.Open())
	if ended.Status != check.Up || len(ended.Breaches) != 1 || !reflect.DeepEqual(ended.Ended, Open{{Metric: MetricCPU}: t0}) {
		t.Errorf("after the CPU calmed = %+v, want up with the CPU's breach ended", ended)
	}

	again := Assess(cfg, busy, t0.Add(4*time.Minute), ended.Open())
	if again.Breaches[0].Acting || !again.Breaches[0].Since.Equal(t0.Add(4*time.Minute)) {
		t.Errorf("a new breach = %+v, want it to start over", again.Breaches[0])
	}
}

// testChecker is a Checker for host1 with a copy of its /proc in a temp
// directory. Its sleep moves 10 seconds on and puts the later stat and
// net/dev in place, as if a real second had passed.
func testChecker(t *testing.T) (c *Checker, proc string, sleeps *int) {
	t.Helper()
	proc = t.TempDir()
	if err := os.CopyFS(proc, os.DirFS(host1Proc)); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	sleeps = new(int)
	c = New(proc, host1Root)
	c.goos = "linux"
	c.collector.statfs = fakeStatfs(host1Root, nil)
	c.now = func() time.Time { return now }
	c.sleep = func(ctx context.Context, _ time.Duration) error {
		*sleeps++
		if err := ctx.Err(); err != nil {
			return err
		}
		now = now.Add(10 * time.Second)
		write(t, filepath.Join(proc, "stat"), readFile(t, "testdata/host1/later/stat"))
		write(t, filepath.Join(proc, "1/net/dev"), readFile(t, "testdata/host1/later/net_dev"))
		return nil
	}
	return c, proc, sleeps
}

func TestCheck(t *testing.T) {
	c, proc, sleeps := testChecker(t)
	res := c.Check(t.Context(), json.RawMessage(`{"disks": [{"mount": "/data", "percent": 0}]}`))
	if res.Status != check.Up || res.Message != "CPU 40%, memory 40%, load 0.52, fullest disk /data at 97%." {
		t.Fatalf("Check = %s %q", res.Status, res.Message)
	}
	if *sleeps != 1 {
		t.Errorf("slept %d times without a previous sample, want 1", *sleeps)
	}
	m, err := ParseMetrics(res.Metrics)
	if err != nil {
		t.Fatalf("ParseMetrics refused the collector's own metrics: %v", err)
	}
	want := host1Metrics
	want.CPUPercent = 40
	want.Interfaces = []Interface{
		{Name: "eth0", RxBytesPerSecond: 10500, TxBytesPerSecond: 3200},
		{Name: "wg0"},
		{Name: "wlan0", TxBytesPerSecond: 50},
	}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("metrics =\n%+v\nwant\n%+v", m, want)
	}

	// The next check measures against the previous sample without waiting:
	// 100 more ticks, all busy.
	c.now = func() time.Time { return time.Date(2026, 12, 11, 10, 1, 10, 0, time.UTC) }
	write(t, filepath.Join(proc, "stat"), []byte("cpu  10132853 290696 3084919 46829583 16783 0 25195 0 175678 0\n"))
	res = c.Check(t.Context(), json.RawMessage(`{`+allDown+`}`))
	if *sleeps != 1 {
		t.Errorf("slept again with a previous sample")
	}
	if res.Status != check.Down || res.Message != "CPU is at 100% (threshold 90%). Disk /data is 97% full (threshold 90%)." {
		t.Errorf("Check = %s %q", res.Status, res.Message)
	}
	if m, err := ParseMetrics(res.Metrics); err != nil || m.Interfaces[0].RxBytesPerSecond != 0 {
		t.Errorf("metrics = %+v, %v; want no traffic", m, err)
	}
}

// The checker keeps when a breach started between checks, so a breach that
// must last a minute takes the monitor down at the check a minute later.
func TestCheckRemembersBreaches(t *testing.T) {
	c, _, _ := testChecker(t)
	config := json.RawMessage(`{"alerts": {"disk": {"action": "down", "for_minutes": 1}}}`)
	// /data is 97% full, over the default 90%.
	if res := c.Check(t.Context(), config); res.Status != check.Up || res.Message != "Disk /data is 97% full (threshold 90%)." {
		t.Fatalf("first Check = %s %q, want up: the breach just started", res.Status, res.Message)
	}
	c.now = func() time.Time { return time.Date(2026, 12, 11, 10, 1, 10, 0, time.UTC) }
	if res := c.Check(t.Context(), config); res.Status != check.Down {
		t.Errorf("Check a minute later = %s %q, want down", res.Status, res.Message)
	}
}

func TestCheckDown(t *testing.T) {
	t.Run("not linux", func(t *testing.T) {
		c, _, _ := testChecker(t)
		c.goos = "darwin"
		res := c.Check(t.Context(), json.RawMessage(`{}`))
		if res.Status != check.Down || res.Message != "Server monitors need Linux; this agent runs on darwin." || res.Metrics != nil {
			t.Errorf("Check = %+v", res)
		}
	})
	t.Run("unreadable", func(t *testing.T) {
		c, proc, _ := testChecker(t)
		if err := os.Remove(filepath.Join(proc, "meminfo")); err != nil {
			t.Fatal(err)
		}
		res := c.Check(t.Context(), json.RawMessage(`{}`))
		if res.Status != check.Down || !strings.HasPrefix(res.Message, "can't read ") || !strings.Contains(res.Message, "meminfo") {
			t.Errorf("Check = %+v", res)
		}
	})
	t.Run("timed out", func(t *testing.T) {
		c, _, _ := testChecker(t)
		ctx, cancel := context.WithTimeout(t.Context(), time.Nanosecond)
		defer cancel()
		<-ctx.Done()
		res := c.Check(ctx, json.RawMessage(`{}`))
		if res.Status != check.Down || !strings.HasPrefix(res.Message, "timed out") {
			t.Errorf("Check = %+v", res)
		}
	})
	t.Run("still reading", func(t *testing.T) {
		c, _, _ := testChecker(t)
		c.mu.Lock()
		defer c.mu.Unlock()
		res := c.Check(t.Context(), json.RawMessage(`{}`))
		if res.Status != check.Down || !strings.Contains(res.Message, "still reading") {
			t.Errorf("Check = %+v", res)
		}
	})
}

func TestFromEnv(t *testing.T) {
	c := FromEnv(func(k string) string {
		return map[string]string{"HOST_PROC": "/host/proc", "HOST_ROOT": "/host"}[k]
	})
	if c.collector.proc != "/host/proc" || c.collector.root != "/host" {
		t.Errorf("collector = %+v", c.collector)
	}
	c = FromEnv(func(string) string { return "" })
	if c.collector.proc != "/proc" || c.collector.root != "/" {
		t.Errorf("collector = %+v", c.collector)
	}
	var _ check.AgentOnly = c
	var _ check.Checker = c
}

func TestParseMetrics(t *testing.T) {
	good, err := json.Marshal(host1Metrics)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseMetrics(good); err != nil {
		t.Errorf("refused host1: %v", err)
	}
	tooMany := host1Metrics
	tooMany.Disks = make([]Disk, MaxDisks+1)
	for i := range tooMany.Disks {
		tooMany.Disks[i] = Disk{Mount: "/", FSType: "ext4"}
	}
	for name, raw := range map[string]string{
		"negative cpu":   `{"cpu_percent": -1}`,
		"cpu above 100":  `{"cpu_percent": 100.1}`,
		"negative bytes": `{"memory_used_bytes": -5}`,
		"negative rate":  `{"interfaces": [{"name": "eth0", "rx_bytes_per_second": -1}]}`,
		"empty mount":    `{"disks": [{"mount": ""}]}`,
		"not json":       `{"cpu_percent":`,
		"too many disks": string(must(json.Marshal(tooMany))),
	} {
		if _, err := ParseMetrics(json.RawMessage(raw)); err == nil {
			t.Errorf("%s: took %s", name, raw)
		}
	}
	// JSON can't hold NaN; the check behind ParseMetrics refuses it anyway.
	if err := (Metrics{Load1: math.NaN()}).check(); err == nil {
		t.Error("took a NaN load")
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}
