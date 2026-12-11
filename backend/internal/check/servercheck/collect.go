package servercheck

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// fsStats is what statfs says about a file system, in blocks of frsize
// bytes (bsize when frsize is 0). fsid is the file system's id, zero when
// it has none.
type fsStats struct {
	blocks, bfree, bavail uint64
	frsize, bsize         uint64
	fsid                  [2]int32
}

// collector reads a Linux server's metrics from proc (normally /proc) and
// root (normally /). In a container they point at the host's, mounted
// into it, so the agent reports the host rather than its container.
type collector struct {
	proc, root string
	// statfs is syscall.Statfs on Linux; tests swap in their own.
	statfs func(path string) (fsStats, error)
}

// sample is one reading of the server: the metrics that need no earlier
// reading, and the counters that CPU and network rates are worked out
// from.
type sample struct {
	at      time.Time
	cpu     cpuTimes
	net     []netCounters
	metrics Metrics
}

// read takes one sample at time now. A file that every Linux has failing
// to read or parse is an error; mounts and os-release are best effort.
func (c *collector) read(now time.Time) (sample, error) {
	s := sample{at: now}
	stat, err := os.ReadFile(filepath.Join(c.proc, "stat"))
	if err != nil {
		return s, readError(err)
	}
	if s.cpu, err = parseStat(stat); err != nil {
		return s, err
	}
	loadavg, err := os.ReadFile(filepath.Join(c.proc, "loadavg"))
	if err != nil {
		return s, readError(err)
	}
	m := &s.metrics
	if m.Load1, m.Load5, m.Load15, err = parseLoadavg(loadavg); err != nil {
		return s, err
	}
	uptime, err := os.ReadFile(filepath.Join(c.proc, "uptime"))
	if err != nil {
		return s, readError(err)
	}
	if m.UptimeSeconds, err = parseUptime(uptime); err != nil {
		return s, err
	}
	meminfo, err := os.ReadFile(filepath.Join(c.proc, "meminfo"))
	if err != nil {
		return s, readError(err)
	}
	if err = parseMeminfo(meminfo, m); err != nil {
		return s, err
	}
	// PID 1's view is the host's network and mounts when proc is the
	// host's /proc; our own (self) is the fallback when PID 1 is out of
	// reach.
	netDev, err := readFirst(filepath.Join(c.proc, "1", "net", "dev"), filepath.Join(c.proc, "net", "dev"))
	if err != nil {
		return s, readError(err)
	}
	if s.net, err = parseNetDev(netDev); err != nil {
		return s, err
	}
	if mounts, err := readFirst(filepath.Join(c.proc, "1", "mounts"), filepath.Join(c.proc, "self", "mounts")); err == nil {
		m.Disks = c.disks(parseMounts(mounts))
	}
	if osRelease, err := readFirst(filepath.Join(c.root, "etc", "os-release"), filepath.Join(c.root, "usr", "lib", "os-release")); err == nil {
		m.OS = parseOSRelease(osRelease)
	}
	if kernel, err := os.ReadFile(filepath.Join(c.proc, "sys", "kernel", "osrelease")); err == nil {
		m.Kernel = text(string(kernel))
	}
	return s, nil
}

// readError names the file that couldn't be read, without the error's
// long-winded wording.
func readError(err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return fmt.Errorf("can't read %s: %w", pathErr.Path, pathErr.Err)
	}
	return err
}

// readFirst reads the first of paths that can be read.
func readFirst(paths ...string) ([]byte, error) {
	var first error
	for _, p := range paths {
		data, err := os.ReadFile(p) // #nosec G304 -- files under proc and root, which the agent's operator sets.
		if err == nil {
			return data, nil
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}

// cpuTimes are the CPU time counters of /proc/stat's "cpu" line, summed
// over every core, in clock ticks.
type cpuTimes struct {
	busy, total uint64
}

// parseStat reads the total CPU times from /proc/stat. The columns are
// user, nice, system, idle, iowait, irq, softirq, steal, guest and
// guest_nice. Guest time is already counted in user and nice, so it is
// left out; idle and iowait are the time the CPU had nothing to run.
func parseStat(data []byte) (cpuTimes, error) {
	for line := range strings.Lines(string(data)) {
		rest, ok := strings.CutPrefix(line, "cpu ")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 4 {
			return cpuTimes{}, errors.New("/proc/stat: the cpu line is too short")
		}
		var t cpuTimes
		for i, f := range fields[:min(len(fields), 8)] {
			v, err := strconv.ParseUint(f, 10, 64)
			if err != nil {
				return cpuTimes{}, fmt.Errorf("/proc/stat: %w", err)
			}
			t.total += v
			if i != 3 && i != 4 {
				t.busy += v
			}
		}
		return t, nil
	}
	return cpuTimes{}, errors.New("/proc/stat has no cpu line")
}

// cpuPercent is the share of CPU time spent busy between two samples,
// 0 to 100. ok is false when no time passed between them, so they can't
// tell.
func cpuPercent(prev, cur cpuTimes) (percent float64, ok bool) {
	if cur.total <= prev.total {
		return 0, false
	}
	total := float64(cur.total - prev.total)
	busy := 0.0
	// A busy counter can't go down, but guard against a reset anyway.
	if cur.busy > prev.busy {
		busy = float64(cur.busy - prev.busy)
	}
	return min(100, 100*busy/total), true
}

// parseLoadavg reads the 1, 5 and 15 minute load averages.
func parseLoadavg(data []byte) (l1, l5, l15 float64, err error) {
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return 0, 0, 0, errors.New("/proc/loadavg is too short")
	}
	var loads [3]float64
	for i := range loads {
		if loads[i], err = parseNumber(fields[i]); err != nil {
			return 0, 0, 0, fmt.Errorf("/proc/loadavg: %w", err)
		}
	}
	return loads[0], loads[1], loads[2], nil
}

// parseUptime reads the seconds since boot, in whole seconds.
func parseUptime(data []byte) (int64, error) {
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0, errors.New("/proc/uptime is empty")
	}
	v, err := parseNumber(fields[0])
	if err != nil {
		return 0, fmt.Errorf("/proc/uptime: %w", err)
	}
	return int64(v), nil
}

// parseNumber parses a finite number that isn't negative and fits an
// int64, so whatever is made of it stays sane.
func parseNumber(s string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(v) || v < 0 || v >= math.MaxInt64 {
		return 0, fmt.Errorf("%q is out of range", s)
	}
	return v, nil
}

// parseMeminfo reads memory and swap into m. Used memory is MemTotal minus
// MemAvailable, like free's "used"; kernels before 3.14 have no
// MemAvailable, so then it is what free and the caches leave.
func parseMeminfo(data []byte, m *Metrics) error {
	kb := map[string]int64{}
	for line := range strings.Lines(string(data)) {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		v, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil || v < 0 || v > math.MaxInt64/1024 {
			continue
		}
		kb[name] = v
	}
	total, ok := kb["MemTotal"]
	if !ok {
		return errors.New("/proc/meminfo has no MemTotal")
	}
	available, ok := kb["MemAvailable"]
	if !ok {
		available = kb["MemFree"] + kb["Buffers"] + kb["Cached"]
	}
	m.MemoryTotalBytes = total * 1024
	m.MemoryUsedBytes = max(0, total-available) * 1024
	m.SwapTotalBytes = kb["SwapTotal"] * 1024
	m.SwapUsedBytes = max(0, kb["SwapTotal"]-kb["SwapFree"]) * 1024
	return nil
}

// netCounters are one interface's byte counters since boot.
type netCounters struct {
	name   string
	rx, tx uint64
}

// skippedInterfacePrefixes name interfaces that aren't the server's own
// network: loopback, and the bridges, veth pairs and tunnels of Docker,
// libvirt, LXC and the Kubernetes network plugins (Calico, Flannel, CNI,
// Cilium, Weave, kube-proxy). Their traffic is also counted on the real
// interface, or never leaves the server.
var skippedInterfacePrefixes = []string{
	"veth", "docker", "br-", "virbr", "vnet", "lxc", "cali", "flannel",
	"cni", "cilium", "weave", "kube-ipvs", "tunl0", "vxlan.calico",
}

// skipInterface reports whether an interface is left out.
func skipInterface(name string) bool {
	if name == "lo" {
		return true
	}
	for _, p := range skippedInterfacePrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// parseNetDev reads /proc/net/dev's byte counters: the interfaces kept,
// sorted by name, at most MaxInterfaces.
func parseNetDev(data []byte) ([]netCounters, error) {
	var out []netCounters
	for line := range strings.Lines(string(data)) {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue // the two header lines
		}
		name = strings.TrimSpace(name)
		if name == "" || skipInterface(name) || len(name) > MaxNameLength || !utf8.ValidString(name) {
			continue
		}
		// Receive has 8 columns, bytes first; transmit bytes come next.
		fields := strings.Fields(rest)
		if len(fields) < 9 {
			return nil, fmt.Errorf("/proc/net/dev: the line for %s is too short", name)
		}
		rx, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("/proc/net/dev: %w", err)
		}
		tx, err := strconv.ParseUint(fields[8], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("/proc/net/dev: %w", err)
		}
		out = append(out, netCounters{name: name, rx: rx, tx: tx})
	}
	slices.SortFunc(out, func(a, b netCounters) int { return strings.Compare(a.name, b.name) })
	return out[:min(len(out), MaxInterfaces)], nil
}

// rates works out each interface's traffic between two samples, seconds
// apart. An interface new since prev, or whose counter went down because
// it was reset, has a rate of 0 this time.
func rates(prev, cur []netCounters, seconds float64) []Interface {
	before := make(map[string]netCounters, len(prev))
	for _, p := range prev {
		before[p.name] = p
	}
	out := make([]Interface, 0, len(cur))
	for _, c := range cur {
		i := Interface{Name: c.name}
		if p, ok := before[c.name]; ok && seconds > 0 {
			if c.rx >= p.rx {
				i.RxBytesPerSecond = float64(c.rx-p.rx) / seconds
			}
			if c.tx >= p.tx {
				i.TxBytesPerSecond = float64(c.tx-p.tx) / seconds
			}
		}
		out = append(out, i)
	}
	return out
}

// mount is one line of /proc/mounts.
type mount struct {
	device, point, fsType string
}

// skippedFSTypes are file systems that aren't storage: the kernel's own
// views (proc, sysfs, cgroup and the like), memory (tmpfs, ramfs),
// container layers (overlay and aufs, whose space is the disk below
// them), read-only images that are always 100% full (squashfs for snaps
// and live images, iso9660 for CDs) and FUSE views of other file systems.
var skippedFSTypes = map[string]bool{
	"autofs": true, "binfmt_misc": true, "bpf": true, "cgroup": true, "cgroup2": true,
	"configfs": true, "debugfs": true, "devpts": true, "devtmpfs": true, "efivarfs": true,
	"fuse.gvfsd-fuse": true, "fuse.lxcfs": true, "fuse.portal": true, "fusectl": true,
	"hugetlbfs": true, "iso9660": true, "mqueue": true, "nsfs": true, "overlay": true,
	"proc": true, "pstore": true, "ramfs": true, "rpc_pipefs": true, "securityfs": true,
	"selinuxfs": true, "squashfs": true, "sysfs": true, "tmpfs": true, "tracefs": true,
	"aufs": true, "nfsd": true,
}

// parseMounts reads /proc/mounts, leaving out file systems that aren't
// storage and mount points too long or not UTF-8, which a result can't
// hold.
func parseMounts(data []byte) []mount {
	var out []mount
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) < 3 || skippedFSTypes[fields[2]] {
			continue
		}
		m := mount{device: unescape(fields[0]), point: unescape(fields[1]), fsType: fields[2]}
		if !strings.HasPrefix(m.point, "/") || len(m.point) > MaxMountLength || !utf8.ValidString(m.point) ||
			len(m.fsType) > MaxNameLength || !utf8.ValidString(m.fsType) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// unescape undoes /proc/mounts' octal escapes, such as \040 for a space.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && isOctal(s[i+1:i+4]) {
			v, _ := strconv.ParseUint(s[i+1:i+4], 8, 8)
			b.WriteByte(byte(v))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOctal(s string) bool {
	return len(s) == 3 && s[0] >= '0' && s[0] <= '3' && s[1] >= '0' && s[1] <= '7' && s[2] >= '0' && s[2] <= '7'
}

// disks asks statfs about each mount. A file system mounted more than
// once, such as through a bind mount, counts once, under its shortest
// mount point. Mounts statfs can't read (a bind-mounted file, say) or with
// no size are left out before that, so they can't hide a mount that
// counts. The result is sorted by mount point, at most MaxDisks.
func (c *collector) disks(mounts []mount) []Disk {
	type found struct {
		disk Disk
		fsid [2]int32
	}
	// Shortest mount points first: a device already counted under a
	// shorter one needs no statfs again, which a stuck network file system
	// would make slow.
	sorted := slices.Clone(mounts)
	slices.SortFunc(sorted, func(a, b mount) int {
		if shorter(a.point, b.point) {
			return -1
		}
		if shorter(b.point, a.point) {
			return 1
		}
		return 0
	})
	byDevice := map[string]found{}
	for _, m := range sorted {
		if _, ok := byDevice[m.device]; ok {
			continue
		}
		st, err := c.statfs(filepath.Join(c.root, m.point))
		if err != nil {
			continue
		}
		size := st.frsize
		if size == 0 {
			size = st.bsize
		}
		d := Disk{
			Mount:          m.point,
			FSType:         m.fsType,
			UsedBytes:      bytesOf(st.blocks-min(st.bfree, st.blocks), size),
			AvailableBytes: bytesOf(st.bavail, size),
			TotalBytes:     bytesOf(st.blocks, size),
		}
		if d.TotalBytes == 0 {
			continue // no size: not storage
		}
		byDevice[m.device] = found{disk: d, fsid: st.fsid}
	}
	// A mount that isn't visible under root (a container without the
	// host's submounts) gets the numbers of the file system above it. It
	// shares that file system's id, so deduping by id drops it.
	byFSID := map[[2]int32]Disk{}
	var out []Disk
	for _, f := range byDevice {
		if f.fsid == [2]int32{} {
			// Some file systems have no id; only the device counts then.
			out = append(out, f.disk)
			continue
		}
		if seen, ok := byFSID[f.fsid]; !ok || shorter(f.disk.Mount, seen.Mount) {
			byFSID[f.fsid] = f.disk
		}
	}
	for _, d := range byFSID {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b Disk) int { return strings.Compare(a.Mount, b.Mount) })
	return out[:min(len(out), MaxDisks)]
}

// shorter reports whether mount point a wins over b: the shorter one, or
// the first by name when they are as long, so the choice doesn't depend
// on map order.
func shorter(a, b string) bool {
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}

// bytesOf is blocks of size bytes, capped at the largest int64.
func bytesOf(blocks, size uint64) int64 {
	if size != 0 && blocks > math.MaxInt64/size {
		return math.MaxInt64
	}
	return int64(blocks * size) // #nosec G115 -- checked above that it fits.
}

// parseOSRelease reads PRETTY_NAME from os-release.
func parseOSRelease(data []byte) string {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		value, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "PRETTY_NAME=")
		if !ok {
			continue
		}
		if unquoted, err := strconv.Unquote(value); err == nil {
			value = unquoted
		} else {
			value = strings.Trim(value, `"'`)
		}
		return text(value)
	}
	return ""
}

// text trims s and cuts it to MaxTextLength characters of valid UTF-8.
func text(s string) string {
	s = strings.TrimSpace(strings.ToValidUTF8(s, ""))
	if r := []rune(s); len(r) > MaxTextLength {
		s = string(r[:MaxTextLength])
	}
	return s
}
