package servercheck

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// host1 is a saved Debian server: its /proc under testdata/host1/proc and
// its / under testdata/host1/root. testdata/host1/later holds stat and
// net/dev read 10 seconds after the ones in proc.
const (
	host1Proc = "testdata/host1/proc"
	host1Root = "testdata/host1/root"
)

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// host1Disks is what statfs says about host1's file systems, by mount
// point. A mount missing here fails statfs.
var host1Disks = map[string]fsStats{
	"/":            {blocks: 2621440, bfree: 917504, bavail: 786432, frsize: 4096, bsize: 4096},
	"/boot/efi":    {blocks: 1048576, bfree: 1000000, bavail: 1000000, frsize: 0, bsize: 512},
	"/data":        {blocks: 1000, bfree: 30, bavail: 30, frsize: 4096},
	"/mnt/my disk": {blocks: 100, bfree: 50, bavail: 40, frsize: 1},
	"/mnt/empty":   {},
}

// fakeStatfs answers statfs for host1's mounts under root, and records the
// mount points it was asked about.
func fakeStatfs(root string, asked *[]string) func(string) (fsStats, error) {
	return func(path string) (fsStats, error) {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return fsStats{}, err
		}
		mount := filepath.Join("/", rel)
		if asked != nil {
			*asked = append(*asked, mount)
		}
		st, ok := host1Disks[mount]
		if !ok {
			return fsStats{}, errors.New("no such file system")
		}
		return st, nil
	}
}

// host1Metrics is everything host1's files say without an earlier sample.
var host1Metrics = Metrics{
	Load1: 0.52, Load5: 0.48, Load15: 0.41,
	MemoryUsedBytes:  (16314332 - 9787452) * 1024,
	MemoryTotalBytes: 16314332 * 1024,
	SwapUsedBytes:    (2097148 - 1835004) * 1024,
	SwapTotalBytes:   2097148 * 1024,
	Disks: []Disk{
		{Mount: "/", FSType: "ext4", UsedBytes: (2621440 - 917504) * 4096, AvailableBytes: 786432 * 4096, TotalBytes: 2621440 * 4096},
		{Mount: "/boot/efi", FSType: "vfat", UsedBytes: 48576 * 512, AvailableBytes: 1000000 * 512, TotalBytes: 1048576 * 512},
		{Mount: "/data", FSType: "xfs", UsedBytes: 970 * 4096, AvailableBytes: 30 * 4096, TotalBytes: 1000 * 4096},
		{Mount: "/mnt/my disk", FSType: "ext4", UsedBytes: 50, AvailableBytes: 40, TotalBytes: 100},
	},
	UptimeSeconds: 1234567,
	OS:            "Debian GNU/Linux 12 (bookworm)",
	Kernel:        "6.1.0-18-amd64",
}

func TestRead(t *testing.T) {
	var asked []string
	c := collector{proc: host1Proc, root: host1Root, statfs: fakeStatfs(host1Root, &asked)}
	at := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	s, err := c.read(at)
	if err != nil {
		t.Fatal(err)
	}
	if !s.at.Equal(at) {
		t.Errorf("at = %v, want %v", s.at, at)
	}
	if want := (cpuTimes{busy: 10132153 + 290696 + 3084719 + 25195, total: 10132153 + 290696 + 3084719 + 46828483 + 16683 + 25195}); s.cpu != want {
		t.Errorf("cpu = %+v, want %+v", s.cpu, want)
	}
	wantNet := []netCounters{{"eth0", 1215645, 1782404}, {"wlan0", 5000000, 9000000}}
	if !reflect.DeepEqual(s.net, wantNet) {
		t.Errorf("net = %+v, want %+v", s.net, wantNet)
	}
	if !reflect.DeepEqual(s.metrics, host1Metrics) {
		t.Errorf("metrics =\n%+v\nwant\n%+v", s.metrics, host1Metrics)
	}
	for _, m := range asked {
		if m == "/srv/data backup" {
			t.Error("statfs was asked about a bind mount of a device already counted")
		}
	}
}

// TestReadFallbacks reads a /proc without PID 1's view (as in a container
// without the host's /proc) and an os-release only in /usr/lib.
func TestReadFallbacks(t *testing.T) {
	proc := t.TempDir()
	root := t.TempDir()
	for name, from := range map[string]string{
		"stat":                 host1Proc + "/stat",
		"loadavg":              host1Proc + "/loadavg",
		"uptime":               host1Proc + "/uptime",
		"meminfo":              "testdata/old-kernel/meminfo",
		"net/dev":              host1Proc + "/1/net/dev",
		"self/mounts":          host1Proc + "/1/mounts",
		"sys/kernel/osrelease": host1Proc + "/sys/kernel/osrelease",
	} {
		write(t, filepath.Join(proc, name), readFile(t, from))
	}
	write(t, filepath.Join(root, "usr/lib/os-release"), []byte("NAME=Alpine\nPRETTY_NAME='Alpine Linux v3.20'\n"))
	c := collector{proc: proc, root: root, statfs: fakeStatfs(root, nil)}
	s, err := c.read(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.net) != 2 || len(s.metrics.Disks) != 4 {
		t.Errorf("net = %+v, disks = %+v, want 2 interfaces and 4 disks", s.net, s.metrics.Disks)
	}
	if s.metrics.OS != "Alpine Linux v3.20" {
		t.Errorf("OS = %q", s.metrics.OS)
	}
	if s.metrics.SwapTotalBytes != 0 || s.metrics.MemoryUsedBytes != (16314332-1203452-412340-7804312)*1024 {
		t.Errorf("memory = %+v", s.metrics)
	}
}

func TestReadMissingFile(t *testing.T) {
	c := collector{proc: t.TempDir(), root: t.TempDir(), statfs: fakeStatfs("/", nil)}
	_, err := c.read(time.Now())
	if err == nil || !strings.Contains(err.Error(), "can't read") || !strings.Contains(err.Error(), "stat") {
		t.Errorf("err = %v, want can't read …/stat", err)
	}
}

func write(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestParseStat(t *testing.T) {
	tests := []struct {
		name    string
		data    string
		want    cpuTimes
		wantErr bool
	}{
		// Guest and guest_nice (the last two) are left out.
		{"all columns", "cpu  10 20 30 40 50 60 70 80 90 100\ncpu0 1 1 1 1\n", cpuTimes{busy: 10 + 20 + 30 + 60 + 70 + 80, total: 360}, false},
		{"old kernel", "cpu 10 20 30 40\n", cpuTimes{busy: 60, total: 100}, false},
		{"no cpu line", "cpu0 1 2 3 4\n", cpuTimes{}, true},
		{"too short", "cpu 1 2 3\n", cpuTimes{}, true},
		{"not a number", "cpu 1 2 x 4\n", cpuTimes{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseStat([]byte(tt.data))
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("parseStat = %+v, %v; want %+v, error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestCPUPercent(t *testing.T) {
	first, err := parseStat(readFile(t, host1Proc+"/stat"))
	if err != nil {
		t.Fatal(err)
	}
	later, err := parseStat(readFile(t, "testdata/host1/later/stat"))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name      string
		prev, cur cpuTimes
		want      float64
		wantOK    bool
	}{
		// 600 user, 200 system, 1100 idle and 100 iowait ticks: 800 of 2000.
		{"golden", first, later, 40, true},
		{"no time passed", first, first, 0, false},
		{"counters went back", later, first, 0, false},
		{"all busy", cpuTimes{busy: 0, total: 0}, cpuTimes{busy: 50, total: 50}, 100, true},
		{"busy went back", cpuTimes{busy: 50, total: 50}, cpuTimes{busy: 10, total: 100}, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := cpuPercent(tt.prev, tt.cur)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("cpuPercent = %v, %v; want %v, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestParseLoadavgAndUptime(t *testing.T) {
	l1, l5, l15, err := parseLoadavg([]byte("12.04 3.50 0.00 4/1200 999\n"))
	if err != nil || l1 != 12.04 || l5 != 3.5 || l15 != 0 {
		t.Errorf("parseLoadavg = %v %v %v, %v", l1, l5, l15, err)
	}
	for _, bad := range []string{"", "1 2", "1 NaN 3", "1 -2 3", "1 Inf 3"} {
		if _, _, _, err := parseLoadavg([]byte(bad)); err == nil {
			t.Errorf("parseLoadavg(%q) took it", bad)
		}
	}
	if up, err := parseUptime([]byte("59.99 1.00\n")); err != nil || up != 59 {
		t.Errorf("parseUptime = %v, %v; want 59", up, err)
	}
	for _, bad := range []string{"", "x 1", "-1 1", "1e300 1"} {
		if _, err := parseUptime([]byte(bad)); err == nil {
			t.Errorf("parseUptime(%q) took it", bad)
		}
	}
}

func TestParseMeminfo(t *testing.T) {
	var m Metrics
	if err := parseMeminfo(readFile(t, "testdata/old-kernel/meminfo"), &m); err != nil {
		t.Fatal(err)
	}
	// Without MemAvailable, free, buffers and cache count as available.
	want := Metrics{MemoryUsedBytes: (16314332 - 1203452 - 412340 - 7804312) * 1024, MemoryTotalBytes: 16314332 * 1024}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("metrics = %+v, want %+v", m, want)
	}
	if err := parseMeminfo([]byte("MemFree: 10 kB\n"), &m); err == nil {
		t.Error("took a meminfo without MemTotal")
	}
}

func TestRates(t *testing.T) {
	first, err := parseNetDev(readFile(t, host1Proc+"/1/net/dev"))
	if err != nil {
		t.Fatal(err)
	}
	later, err := parseNetDev(readFile(t, "testdata/host1/later/net_dev"))
	if err != nil {
		t.Fatal(err)
	}
	got := rates(first, later, 10)
	want := []Interface{
		{Name: "eth0", RxBytesPerSecond: 10500, TxBytesPerSecond: 3200},
		// wg0 is new: no rate yet.
		{Name: "wg0"},
		// wlan0's receive counter was reset.
		{Name: "wlan0", RxBytesPerSecond: 0, TxBytesPerSecond: 50},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rates =\n%+v\nwant\n%+v", got, want)
	}
	if got := rates(first, first, 0); got[0].RxBytesPerSecond != 0 {
		t.Errorf("rates over no time = %+v", got)
	}
}

func TestParseNetDev(t *testing.T) {
	var b strings.Builder
	b.WriteString("Inter-|   Receive\n face |bytes\n")
	for _, name := range []string{"veth1", "cali9", "flannel.1", "cni0", "br-1a2b", "virbr0", "kube-ipvs0", "tunl0", "lxcbr0", "cilium_host"} {
		b.WriteString(name + ": 1 0 0 0 0 0 0 0 1 0 0 0 0 0 0 0\n")
	}
	for i := range MaxInterfaces + 5 {
		b.WriteString("eth" + strconv.Itoa(i) + ": 1 0 0 0 0 0 0 0 1 0 0 0 0 0 0 0\n")
	}
	got, err := parseNetDev([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != MaxInterfaces || got[0].name != "eth0" {
		t.Errorf("got %d interfaces starting with %+v, want %d starting with eth0", len(got), got[0], MaxInterfaces)
	}
	if _, err := parseNetDev([]byte("eth0: 1 2 3\n")); err == nil {
		t.Error("took a short line")
	}
}

func TestParseMounts(t *testing.T) {
	got := parseMounts(readFile(t, host1Proc+"/1/mounts"))
	want := []mount{
		{"/dev/sda1", "/", "ext4"},
		{"/dev/sda15", "/boot/efi", "vfat"},
		{"/dev/sdb1", "/srv/data backup", "xfs"},
		{"/dev/sdb1", "/data", "xfs"},
		{"/dev/sdc1", "/mnt/my disk", "ext4"},
		{"/dev/sdd1", "/mnt/broken", "ext4"},
		{"/dev/sde1", "/mnt/empty", "ext4"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseMounts =\n%+v\nwant\n%+v", got, want)
	}
	if got := parseMounts([]byte("/dev/sdf1 relative ext4 rw 0 0\n/dev/sdg1 /" + strings.Repeat("a", MaxMountLength) + " ext4 rw 0 0\n")); len(got) != 0 {
		t.Errorf("took %+v", got)
	}
}

func TestUnescape(t *testing.T) {
	for in, want := range map[string]string{
		`/mnt/a\040b`:      "/mnt/a b",
		`/a\011b\012c`:     "/a\tb\nc",
		`/back\134slash`:   `/back\slash`,
		`/plain`:           "/plain",
		`/end\04`:          `/end\04`,
		`/not\999octal`:    `/not\999octal`,
		`/two\040\040x`:    "/two  x",
		`/trailing\`:       `/trailing\`,
		`/high\400\377end`: "/high\\400\xffend",
	} {
		if got := unescape(in); got != want {
			t.Errorf("unescape(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDisksCap(t *testing.T) {
	var mounts []mount
	disks := map[string]fsStats{}
	for i := range MaxDisks + 3 {
		point := "/m" + strconv.Itoa(i)
		mounts = append(mounts, mount{device: point, point: point, fsType: "ext4"})
		disks[point] = fsStats{blocks: 10, bfree: 5, bavail: 5, frsize: 1}
	}
	c := collector{root: "/", statfs: func(p string) (fsStats, error) { return disks[p], nil }}
	got := c.disks(mounts)
	if len(got) != MaxDisks || got[0].Mount != "/m0" {
		t.Errorf("got %d disks starting with %+v", len(got), got[0])
	}
}

func TestParseOSRelease(t *testing.T) {
	for in, want := range map[string]string{
		"PRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n": "Ubuntu 24.04.1 LTS",
		"PRETTY_NAME='Alpine'\n":               "Alpine",
		"PRETTY_NAME=Arch\n":                   "Arch",
		"NAME=Debian\n":                        "",
		"PRETTY_NAME=\"" + strings.Repeat("é", MaxTextLength+5) + "\"": strings.Repeat("é", MaxTextLength),
	} {
		if got := parseOSRelease([]byte(in)); got != want {
			t.Errorf("parseOSRelease(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDisksDedupe(t *testing.T) {
	root := fsStats{blocks: 100, bfree: 50, bavail: 50, frsize: 1, fsid: [2]int32{1, 2}}
	data := fsStats{blocks: 200, bfree: 20, bavail: 20, frsize: 1, fsid: [2]int32{3, 4}}
	noID := fsStats{blocks: 10, bfree: 5, bavail: 5, frsize: 1}
	tests := []struct {
		name   string
		mounts []mount
		stats  map[string]fsStats
		want   []string
	}{
		{
			// /data isn't visible under root, so statfs reads / there.
			name:   "invisible submount",
			mounts: []mount{{"/dev/sdb1", "/data", "xfs"}, {"/dev/sda1", "/", "ext4"}},
			stats:  map[string]fsStats{"/": root, "/data": root},
			want:   []string{"/"},
		},
		{
			name:   "bind mount",
			mounts: []mount{{"/dev/sdb1", "/srv/backup", "xfs"}, {"/dev/sdb1", "/data", "xfs"}, {"/dev/sda1", "/", "ext4"}},
			stats:  map[string]fsStats{"/": root, "/data": data, "/srv/backup": data},
			want:   []string{"/", "/data"},
		},
		{
			// The same file system under two device names, as with
			// /dev/mapper and /dev/dm-0.
			name:   "same id, other device",
			mounts: []mount{{"/dev/dm-0", "/srv", "ext4"}, {"/dev/mapper/vg-data", "/data", "ext4"}},
			stats:  map[string]fsStats{"/srv": data, "/data": data},
			want:   []string{"/srv"},
		},
		{
			name:   "no id",
			mounts: []mount{{"/dev/sdc1", "/a", "vfat"}, {"/dev/sdd1", "/b", "vfat"}, {"/dev/sdd1", "/bb", "vfat"}},
			stats:  map[string]fsStats{"/a": noID, "/b": noID, "/bb": noID},
			want:   []string{"/a", "/b"},
		},
		{
			// A bind-mounted file (statfs refuses it) on the same device
			// as a directory mount doesn't hide that mount.
			name:   "unreadable shorter mount",
			mounts: []mount{{"/dev/vda1", "/etc/hosts", "ext4"}, {"/dev/vda1", "/var/lib/data", "ext4"}},
			stats:  map[string]fsStats{"/var/lib/data": data},
			want:   []string{"/var/lib/data"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := collector{root: "/", statfs: func(p string) (fsStats, error) {
				st, ok := tt.stats[p]
				if !ok {
					return fsStats{}, errors.New("no such file system")
				}
				return st, nil
			}}
			var got []string
			for _, d := range c.disks(tt.mounts) {
				got = append(got, d.Mount)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("disks = %v, want %v", got, tt.want)
			}
		})
	}
}
