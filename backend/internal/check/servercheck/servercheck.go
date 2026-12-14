// Package servercheck is the "server" monitor type: an agent reports the
// health of the server it runs on (CPU, memory, swap, disk, load, network
// and uptime), and a value past its threshold for long enough either takes
// the monitor down or sends a server alert, as its config says. It reads
// Linux's /proc and statfs, so it runs only on an agent (check.AgentOnly),
// one per agent.
package servercheck

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Type is the type name monitors store.
const Type = "server"

// baselineWait is how long a check waits between two samples when it has
// no earlier one: CPU use and network rates are differences over time.
const baselineWait = time.Second

// Checker is the server type. It keeps the previous sample between checks
// for the CPU and network rates, and when each breach started; an agent
// runs at most one server monitor, so there is one of each. It is safe for
// concurrent use.
type Checker struct {
	collector collector
	goos      string
	now       func() time.Time
	// sleep waits d or until ctx is done, whichever comes first.
	sleep func(ctx context.Context, d time.Duration) error

	// mu is held while a check reads the server. A check that finds it
	// held gives up rather than wait: the one before is stuck, most likely
	// on a network file system that doesn't answer.
	mu   sync.Mutex
	prev *sample
	open Open
}

// New returns the server type reading the kernel's files from proc and
// the server's files and mounts under root; "" means /proc and /.
func New(proc, root string) *Checker {
	if proc == "" {
		proc = "/proc"
	}
	if root == "" {
		root = "/"
	}
	return &Checker{
		collector: collector{proc: proc, root: root, statfs: statfs},
		goos:      runtime.GOOS,
		now:       time.Now,
		sleep:     sleep,
	}
}

// FromEnv returns the server type with HOST_PROC and HOST_ROOT from
// getenv. An agent in a container that has the host's / mounted, such as
// with -v /:/host:ro,rslave, sets HOST_PROC=/host/proc and HOST_ROOT=/host
// to report the host instead of its container.
func FromEnv(getenv func(string) string) *Checker {
	return New(getenv("HOST_PROC"), getenv("HOST_ROOT"))
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// AgentOnly marks the type as checking the machine it runs on.
func (*Checker) AgentOnly() {}

// OnePerAgent marks the type as checking the whole machine, so one server
// monitor per agent says all there is.
func (*Checker) OnePerAgent() {}

// Validate checks a server monitor's config; see Config for the settings.
func (*Checker) Validate(config json.RawMessage) error {
	_, err := ParseConfig(config)
	return err
}

// Check reads the server's metrics once and compares them with the
// thresholds and the breaches of the checks before. The result carries
// the metrics even when it is down. The master works the status out again
// from the breaches it keeps (see Assess), so a restarted agent, which
// forgets when its breaches started, doesn't change it.
func (c *Checker) Check(ctx context.Context, config json.RawMessage) check.Result {
	if c.goos != "linux" {
		return down("Server monitors need Linux; this agent runs on " + c.goos + ".")
	}
	cfg, err := ParseConfig(config)
	if err != nil {
		return down(err.Error())
	}
	if !c.mu.TryLock() {
		return down("the previous check is still reading the server; a file system may not answer")
	}
	start := time.Now()
	var limit time.Duration
	if deadline, ok := ctx.Deadline(); ok {
		limit = deadline.Sub(start)
	}
	type outcome struct {
		m   Metrics
		a   Assessment
		err error
	}
	// Reading runs apart from the check, so a statfs stuck on a network
	// file system can't hold the check past its timeout; it unlocks once
	// it returns.
	done := make(chan outcome, 1)
	go func() {
		defer c.mu.Unlock()
		m, err := c.measure(ctx)
		var a Assessment
		if err == nil {
			a = Assess(cfg, m, c.now(), c.open)
			c.open = a.Open()
		}
		done <- outcome{m, a, err}
	}()
	var o outcome
	select {
	case o = <-done:
	case <-ctx.Done():
		o.err = ctx.Err()
	}
	if o.err != nil {
		if reason := check.TimeoutReason(ctx, o.err, limit); reason != "" {
			return down(reason)
		}
		return down(o.err.Error())
	}
	raw, err := json.Marshal(o.m)
	if err != nil {
		return down("can't encode the metrics: " + err.Error())
	}
	return check.Result{Status: o.a.Status, Message: o.a.Message, Metrics: raw}
}

func down(msg string) check.Result {
	return check.Result{Status: check.Down, Message: msg}
}

// measure takes a sample and works out the metrics against the previous
// one. Without a previous sample that can tell, it takes one now, waits
// baselineWait and samples again.
func (c *Checker) measure(ctx context.Context) (Metrics, error) {
	cur, err := c.collector.read(c.now())
	if err != nil {
		return Metrics{}, err
	}
	if c.prev == nil || cur.cpu.total <= c.prev.cpu.total {
		c.prev = new(cur)
		if err := c.sleep(ctx, baselineWait); err != nil {
			return Metrics{}, err
		}
		if cur, err = c.collector.read(c.now()); err != nil {
			return Metrics{}, err
		}
	}
	m := combine(*c.prev, cur)
	c.prev = &cur
	return m, nil
}

// combine is cur's metrics with the CPU use and network rates since prev.
func combine(prev, cur sample) Metrics {
	m := cur.metrics
	m.CPUPercent, _ = cpuPercent(prev.cpu, cur.cpu)
	m.Interfaces = rates(prev.net, cur.net, cur.at.Sub(prev.at).Seconds())
	return m
}

// What a Breach is about.
const (
	MetricCPU    = "cpu"
	MetricMemory = "memory"
	MetricSwap   = "swap"
	MetricLoad   = "load"
	MetricDisk   = "disk"
)

// Breach is a value of a sample past its threshold: a percentage for CPU,
// memory, swap and disk (Mount names which), the 1-minute load average
// for load.
type Breach struct {
	Metric    string  `json:"metric"`
	Mount     string  `json:"mount,omitempty"`
	Value     float64 `json:"value"`
	Threshold float64 `json:"threshold"`
}

// Key names a breach a server can be in: a metric, and for a disk its
// mount.
type Key struct {
	Metric string
	Mount  string
}

// Key is the breach's Key.
func (b Breach) Key() Key {
	return Key{Metric: b.Metric, Mount: b.Mount}
}

// Value is a sample's value for a breach's key, and false for a disk the
// sample doesn't have.
func (m Metrics) Value(k Key) (float64, bool) {
	switch k.Metric {
	case MetricCPU:
		return m.CPUPercent, true
	case MetricMemory:
		return m.MemoryPercent(), true
	case MetricSwap:
		return m.SwapPercent(), true
	case MetricLoad:
		return m.Load1, true
	}
	for _, d := range m.Disks {
		if d.Mount == k.Mount {
			return d.UsedPercent(), true
		}
	}
	return 0, false
}

// Threshold is the threshold for a breach's key; 0 is off.
func (c Config) Threshold(k Key) float64 {
	switch k.Metric {
	case MetricCPU:
		return *c.CPUPercent
	case MetricMemory:
		return *c.MemoryPercent
	case MetricSwap:
		return *c.SwapPercent
	case MetricLoad:
		return *c.Load
	}
	return c.MountPercent(k.Mount)
}

// Breaches lists the values of m past their thresholds in cfg, disks in
// m's order. A value is breached when it is above its threshold; a
// threshold of 0, or a metric whose action is ActionOff, is off. The check
// and the server pages both use it, so they agree on what is breached.
func Breaches(cfg Config, m Metrics) []Breach {
	out := []Breach{}
	on := func(metric string) bool { return cfg.Alert(metric).Action != ActionOff }
	if t := *cfg.CPUPercent; t > 0 && on(MetricCPU) && m.CPUPercent > t {
		out = append(out, Breach{Metric: MetricCPU, Value: m.CPUPercent, Threshold: t})
	}
	if t := *cfg.MemoryPercent; t > 0 && on(MetricMemory) && m.MemoryPercent() > t {
		out = append(out, Breach{Metric: MetricMemory, Value: m.MemoryPercent(), Threshold: t})
	}
	if t := *cfg.SwapPercent; t > 0 && on(MetricSwap) && m.SwapPercent() > t {
		out = append(out, Breach{Metric: MetricSwap, Value: m.SwapPercent(), Threshold: t})
	}
	if t := *cfg.Load; t > 0 && on(MetricLoad) && m.Load1 > t {
		out = append(out, Breach{Metric: MetricLoad, Value: m.Load1, Threshold: t})
	}
	if on(MetricDisk) {
		for _, d := range m.Disks {
			if t := cfg.MountPercent(d.Mount); t > 0 && d.UsedPercent() > t {
				out = append(out, Breach{Metric: MetricDisk, Mount: d.Mount, Value: d.UsedPercent(), Threshold: t})
			}
		}
	}
	return out
}

// Open is when each breach of a server started, by key.
type Open map[Key]time.Time

// Ongoing is a breach of a sample with when it started and what it does.
type Ongoing struct {
	Breach
	Since time.Time
	// Action is its metric's alert action, ActionNotify or ActionDown.
	Action string
	// Acting says it has lasted its alert's time, so its action applies.
	Acting bool
}

// Assessment is a sample compared with the thresholds and the breaches
// open before it.
type Assessment struct {
	// Status is down while a breach whose action is ActionDown has lasted
	// its time, else up.
	Status check.Status
	// Message has a sentence per breach, or a summary without one.
	Message string
	// Breaches are the sample's, in Breaches' order.
	Breaches []Ongoing
	// Ended are the breaches open before the sample that it no longer
	// has, with when they started.
	Ended Open
}

// Assess compares a sample taken at at with cfg, given open: when each
// breach of the samples before started. A breach the sample has that open
// doesn't starts at at; one in open that the sample doesn't have ended.
// The agent and the master both use it, so they agree on the status.
func Assess(cfg Config, m Metrics, at time.Time, open Open) Assessment {
	a := Assessment{Status: check.Up, Breaches: []Ongoing{}, Ended: Open{}}
	breaches := Breaches(cfg, m)
	seen := make(map[Key]bool, len(breaches))
	sentences := make([]string, len(breaches))
	for i, b := range breaches {
		alert := cfg.Alert(b.Metric)
		since, ok := open[b.Key()]
		if !ok || since.After(at) {
			since = at
		}
		o := Ongoing{Breach: b, Since: since, Action: alert.Action, Acting: at.Sub(since) >= alert.For()}
		if o.Action == ActionDown && o.Acting {
			a.Status = check.Down
		}
		a.Breaches = append(a.Breaches, o)
		seen[b.Key()] = true
		sentences[i] = sentence(b)
	}
	for k, since := range open {
		if !seen[k] {
			a.Ended[k] = since
		}
	}
	if len(sentences) > 0 {
		a.Message = strings.Join(sentences, " ")
	} else {
		a.Message = summary(m)
	}
	return a
}

// Open is when each of the assessed sample's breaches started: the open
// breaches for the next sample.
func (a Assessment) Open() Open {
	out := make(Open, len(a.Breaches))
	for _, b := range a.Breaches {
		out[b.Key()] = b.Since
	}
	return out
}

// sentence says what a breach is, such as "CPU is at 95% (threshold 90%)."
func sentence(b Breach) string {
	switch b.Metric {
	case MetricCPU:
		return fmt.Sprintf("CPU is at %s (threshold %s).", percent(b.Value), number(b.Threshold)+"%")
	case MetricMemory:
		return fmt.Sprintf("Memory is at %s (threshold %s).", percent(b.Value), number(b.Threshold)+"%")
	case MetricSwap:
		return fmt.Sprintf("Swap is at %s (threshold %s).", percent(b.Value), number(b.Threshold)+"%")
	case MetricLoad:
		return fmt.Sprintf("Load is %.2f (threshold %s).", b.Value, number(b.Threshold))
	default:
		return fmt.Sprintf("Disk %s is %s full (threshold %s).", b.Mount, percent(b.Value), number(b.Threshold)+"%")
	}
}

// summary sums a sample up when nothing is breached.
func summary(m Metrics) string {
	s := fmt.Sprintf("CPU %s, memory %s, load %.2f", percent(m.CPUPercent), percent(m.MemoryPercent()), m.Load1)
	if len(m.Disks) > 0 {
		fullest := m.Disks[0]
		for _, d := range m.Disks[1:] {
			if d.UsedPercent() > fullest.UsedPercent() {
				fullest = d
			}
		}
		s += fmt.Sprintf(", fullest disk %s at %s", fullest.Mount, percent(fullest.UsedPercent()))
	}
	return s + "."
}

// percent prints a percentage rounded to a whole number, such as "71%".
func percent(v float64) string {
	return strconv.FormatFloat(v, 'f', 0, 64) + "%"
}

// number prints a threshold as it was set, such as "90" or "92.5".
func number(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
