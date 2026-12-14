package servercheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"unicode/utf8"
)

// Bounds on what one Metrics may hold, so a result stays small however
// many mounts and interfaces a server has. The collector keeps the first
// ones by name; the master refuses more.
const (
	MaxDisks      = 32
	MaxInterfaces = 32
	// MaxMountLength bounds a mount point and MaxNameLength the other
	// names (file system type, interface).
	MaxMountLength = 256
	MaxNameLength  = 64
	// MaxTextLength bounds OS and Kernel.
	MaxTextLength = 128
)

// Metrics is one sample of a server's health: the JSON a server check puts
// in check.Result.Metrics, which the agent sends to the master. Sizes are
// in bytes, rates in bytes per second.
type Metrics struct {
	// CPUPercent is the share of CPU time not idle (nor waiting for I/O)
	// since the previous sample, over every core: 0 to 100.
	CPUPercent float64 `json:"cpu_percent"`
	// Load1, Load5 and Load15 are the load averages.
	Load1  float64 `json:"load1"`
	Load5  float64 `json:"load5"`
	Load15 float64 `json:"load15"`
	// MemoryUsedBytes is MemTotal minus MemAvailable, like the "used"
	// column of free.
	MemoryUsedBytes  int64 `json:"memory_used_bytes"`
	MemoryTotalBytes int64 `json:"memory_total_bytes"`
	SwapUsedBytes    int64 `json:"swap_used_bytes"`
	SwapTotalBytes   int64 `json:"swap_total_bytes"`
	// Disks are the mounted file systems backed by storage, by mount
	// point.
	Disks []Disk `json:"disks"`
	// Interfaces are the network interfaces, without loopback and
	// container plumbing, by name.
	Interfaces    []Interface `json:"interfaces"`
	UptimeSeconds int64       `json:"uptime_seconds"`
	// OS is the distribution's name (PRETTY_NAME in os-release), Kernel
	// the kernel release.
	OS     string `json:"os"`
	Kernel string `json:"kernel"`
}

// Disk is one mounted file system. Used and available don't add up to
// total: the blocks reserved for root are in neither.
type Disk struct {
	Mount          string `json:"mount"`
	FSType         string `json:"fs_type"`
	UsedBytes      int64  `json:"used_bytes"`
	AvailableBytes int64  `json:"available_bytes"`
	TotalBytes     int64  `json:"total_bytes"`
}

// UsedPercent is how full the file system is, the way df's Use% counts
// it: used out of used plus available, so a disk is 100% full once only
// root's reserved blocks are left.
func (d Disk) UsedPercent() float64 {
	if d.UsedBytes+d.AvailableBytes <= 0 {
		return 0
	}
	return 100 * float64(d.UsedBytes) / float64(d.UsedBytes+d.AvailableBytes)
}

// Interface is one network interface's traffic since the previous sample.
type Interface struct {
	Name             string  `json:"name"`
	RxBytesPerSecond float64 `json:"rx_bytes_per_second"`
	TxBytesPerSecond float64 `json:"tx_bytes_per_second"`
}

// MemoryPercent is the memory in use as a percentage, or 0 without a
// total.
func (m Metrics) MemoryPercent() float64 {
	if m.MemoryTotalBytes <= 0 {
		return 0
	}
	return 100 * float64(m.MemoryUsedBytes) / float64(m.MemoryTotalBytes)
}

// SwapPercent is the swap in use as a percentage, or 0 without swap.
func (m Metrics) SwapPercent() float64 {
	if m.SwapTotalBytes <= 0 {
		return 0
	}
	return 100 * float64(m.SwapUsedBytes) / float64(m.SwapTotalBytes)
}

// DiskPercent is the fullest disk's UsedPercent, or false without disks.
func (m Metrics) DiskPercent() (float64, bool) {
	if len(m.Disks) == 0 {
		return 0, false
	}
	highest := 0.0
	for _, d := range m.Disks {
		highest = max(highest, d.UsedPercent())
	}
	return highest, true
}

// Traffic is the sum of every interface's rates.
func (m Metrics) Traffic() (rx, tx float64) {
	for _, i := range m.Interfaces {
		rx += i.RxBytesPerSecond
		tx += i.TxBytesPerSecond
	}
	return rx, tx
}

// ParseMetrics reads the metrics an agent sent and checks that they are
// sane: numbers finite and not negative, CPU at most 100%, and the lists
// and names within their bounds. The master stores nothing it refuses.
func ParseMetrics(raw json.RawMessage) (Metrics, error) {
	var m Metrics
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, fmt.Errorf("server metrics: %w", err)
	}
	return m, m.check()
}

func (m Metrics) check() error {
	var errs []error
	for _, f := range []struct {
		name string
		v    float64
	}{{"cpu_percent", m.CPUPercent}, {"load1", m.Load1}, {"load5", m.Load5}, {"load15", m.Load15}} {
		if math.IsNaN(f.v) || math.IsInf(f.v, 0) || f.v < 0 {
			errs = append(errs, fmt.Errorf("%s is %v", f.name, f.v))
		}
	}
	if m.CPUPercent > 100 {
		errs = append(errs, fmt.Errorf("cpu_percent is %v, above 100", m.CPUPercent))
	}
	for _, f := range []struct {
		name string
		v    int64
	}{
		{"memory_used_bytes", m.MemoryUsedBytes}, {"memory_total_bytes", m.MemoryTotalBytes},
		{"swap_used_bytes", m.SwapUsedBytes}, {"swap_total_bytes", m.SwapTotalBytes}, {"uptime_seconds", m.UptimeSeconds},
	} {
		if f.v < 0 {
			errs = append(errs, fmt.Errorf("%s is %d", f.name, f.v))
		}
	}
	errs = append(errs, checkText("os", m.OS, MaxTextLength), checkText("kernel", m.Kernel, MaxTextLength))
	if len(m.Disks) > MaxDisks {
		errs = append(errs, fmt.Errorf("%d disks, more than %d", len(m.Disks), MaxDisks))
	}
	for i, d := range m.Disks {
		at := "disks." + strconv.Itoa(i) + "."
		errs = append(errs, checkText(at+"mount", d.Mount, MaxMountLength), checkText(at+"fs_type", d.FSType, MaxNameLength))
		if d.Mount == "" {
			errs = append(errs, errors.New(at+"mount is empty"))
		}
		if d.UsedBytes < 0 || d.AvailableBytes < 0 || d.TotalBytes < 0 {
			errs = append(errs, errors.New(at+"has a negative size"))
		}
	}
	if len(m.Interfaces) > MaxInterfaces {
		errs = append(errs, fmt.Errorf("%d interfaces, more than %d", len(m.Interfaces), MaxInterfaces))
	}
	for i, n := range m.Interfaces {
		at := "interfaces." + strconv.Itoa(i) + "."
		errs = append(errs, checkText(at+"name", n.Name, MaxNameLength))
		if n.Name == "" {
			errs = append(errs, errors.New(at+"name is empty"))
		}
		for _, v := range []float64{n.RxBytesPerSecond, n.TxBytesPerSecond} {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				errs = append(errs, fmt.Errorf("%shas a rate of %v", at, v))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("server metrics: %w", err)
	}
	return nil
}

// checkText says what is wrong with a name or text, or nil.
func checkText(name, s string, maxLen int) error {
	switch {
	case !utf8.ValidString(s):
		return fmt.Errorf("%s is not UTF-8", name)
	case utf8.RuneCountInString(s) > maxLen:
		return fmt.Errorf("%s is longer than %d characters", name, maxLen)
	}
	return nil
}
