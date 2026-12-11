// Package servercheck is the "server" monitor type: an agent reports the
// health of the server it runs on (CPU, memory, disk, load, network and
// uptime) and the monitor goes down while a value is past its threshold.
// It reads Linux's /proc and statfs, so it runs only on an agent
// (check.AgentOnly), one per agent.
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
// for the CPU and network rates; an agent runs at most one server monitor,
// so there is one previous sample. It is safe for concurrent use.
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
// thresholds. The result carries the metrics even when it is down.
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
		err error
	}
	// Reading runs apart from the check, so a statfs stuck on a network
	// file system can't hold the check past its timeout; it unlocks once
	// it returns.
	done := make(chan outcome, 1)
	go func() {
		defer c.mu.Unlock()
		m, err := c.measure(ctx)
		done <- outcome{m, err}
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
	status, msg := evaluate(cfg, o.m)
	return check.Result{Status: status, Message: msg, Metrics: raw}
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
	MetricLoad   = "load"
	MetricDisk   = "disk"
)

// Breach is a value of a sample past its threshold: a percentage for CPU,
// memory and disk (Mount names which), the 1-minute load average for load.
type Breach struct {
	Metric    string  `json:"metric"`
	Mount     string  `json:"mount,omitempty"`
	Value     float64 `json:"value"`
	Threshold float64 `json:"threshold"`
}

// Breaches lists the values of m past their thresholds in cfg, disks in
// m's order. A value is breached when it is above its threshold; a
// threshold of 0 is off. The check and the server pages both use it, so
// they agree on what is breached.
func Breaches(cfg Config, m Metrics) []Breach {
	out := []Breach{}
	if t := *cfg.CPUPercent; t > 0 && m.CPUPercent > t {
		out = append(out, Breach{Metric: MetricCPU, Value: m.CPUPercent, Threshold: t})
	}
	if t := *cfg.MemoryPercent; t > 0 && m.MemoryPercent() > t {
		out = append(out, Breach{Metric: MetricMemory, Value: m.MemoryPercent(), Threshold: t})
	}
	if t := *cfg.Load; t > 0 && m.Load1 > t {
		out = append(out, Breach{Metric: MetricLoad, Value: m.Load1, Threshold: t})
	}
	for _, d := range m.Disks {
		if t := cfg.MountPercent(d.Mount); t > 0 && d.UsedPercent() > t {
			out = append(out, Breach{Metric: MetricDisk, Mount: d.Mount, Value: d.UsedPercent(), Threshold: t})
		}
	}
	return out
}

// evaluate compares metrics with the thresholds: down with a sentence per
// breach, or up with a summary.
func evaluate(cfg Config, m Metrics) (check.Status, string) {
	if breaches := Breaches(cfg, m); len(breaches) > 0 {
		sentences := make([]string, len(breaches))
		for i, b := range breaches {
			switch b.Metric {
			case MetricCPU:
				sentences[i] = fmt.Sprintf("CPU is at %s (threshold %s).", percent(b.Value), number(b.Threshold)+"%")
			case MetricMemory:
				sentences[i] = fmt.Sprintf("Memory is at %s (threshold %s).", percent(b.Value), number(b.Threshold)+"%")
			case MetricLoad:
				sentences[i] = fmt.Sprintf("Load is %.2f (threshold %s).", b.Value, number(b.Threshold))
			case MetricDisk:
				sentences[i] = fmt.Sprintf("Disk %s is %s full (threshold %s).", b.Mount, percent(b.Value), number(b.Threshold)+"%")
			}
		}
		return check.Down, strings.Join(sentences, " ")
	}

	summary := fmt.Sprintf("CPU %s, memory %s, load %.2f", percent(m.CPUPercent), percent(m.MemoryPercent()), m.Load1)
	if len(m.Disks) > 0 {
		fullest := m.Disks[0]
		for _, d := range m.Disks[1:] {
			if d.UsedPercent() > fullest.UsedPercent() {
				fullest = d
			}
		}
		summary += fmt.Sprintf(", fullest disk %s at %s", fullest.Mount, percent(fullest.UsedPercent()))
	}
	return check.Up, summary + "."
}

// percent prints a percentage rounded to a whole number, such as "71%".
func percent(v float64) string {
	return strconv.FormatFloat(v, 'f', 0, 64) + "%"
}

// number prints a threshold as it was set, such as "90" or "92.5".
func number(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
