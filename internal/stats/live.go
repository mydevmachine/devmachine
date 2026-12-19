package stats

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/remote"
)

// Machine is a reading in the shape the devmachine-app package's
// devmachine-stats prints, so a client draws a sentinel's figures with the
// code it already has. Docker is left out: a client keeps reading it the way
// it does now.
type Machine struct {
	CollectedAt time.Time `json:"collected_at"`
	Memory      Memory    `json:"memory"`
	Swap        Swap      `json:"swap"`
	Disk        Disk      `json:"disk"`
	Load        Load      `json:"load"`
	Users       []UserRSS `json:"users"`
	Ports       []Port    `json:"ports"`
	Errors      []string  `json:"errors"`
}

// Memory is the machine's memory in bytes.
type Memory struct {
	TotalBytes     uint64 `json:"total_bytes"`
	UsedBytes      uint64 `json:"used_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
}

// Swap is the machine's swap in bytes.
type Swap struct {
	TotalBytes uint64 `json:"total_bytes"`
	UsedBytes  uint64 `json:"used_bytes"`
}

// Disk is the root file system.
type Disk struct {
	Path           string  `json:"path"`
	UsedBytes      uint64  `json:"used_bytes"`
	AvailableBytes uint64  `json:"available_bytes"`
	UsedPercent    float64 `json:"used_percent"`
}

// Load is the load average.
type Load struct {
	Load1  float64 `json:"load1"`
	Load5  float64 `json:"load5"`
	Load15 float64 `json:"load15"`
}

// UserRSS is the memory an account's processes hold.
type UserRSS struct {
	User     string `json:"user"`
	RSSBytes uint64 `json:"rss_bytes"`
}

// Port is a TCP port something listens on, and the account it runs as when
// that is known.
type Port struct {
	Port  int     `json:"port"`
	Owner *string `json:"owner"`
}

// Live reads this machine often and cheaply: load, memory and ports every
// call, disk and per-account memory every Slow. On Linux it reads /proc
// and starts no process for the frequent part.
type Live struct {
	Local remote.Client
	GOOS  string
	Slow  time.Duration
	Proc  string
	Now   func() time.Time

	last      Machine
	lastSlow  time.Time
	lastPorts time.Time
	names     map[string]string
}

// commandTimeout bounds each command a reading runs: one that hangs leaves
// the last value in place instead of stopping the readings.
const commandTimeout = 5 * time.Second

// macPortsEvery is how often macOS's ports are read: lsof walks every
// process, too much to run each second.
const macPortsEvery = 2 * time.Second

func (l *Live) run(ctx context.Context, command string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	return l.Local.Run(ctx, command)
}

// NewLive reads the machine this runs on.
func NewLive(goos string) *Live {
	return &Live{Local: remote.Local(), GOOS: goos, Slow: 10 * time.Second, Proc: "/proc", Now: time.Now}
}

// Sample is the latest reading.
func (l *Live) Sample(ctx context.Context) Machine {
	m := l.last
	m.Errors = nil
	m.CollectedAt = l.Now().UTC()
	slow := l.lastSlow.IsZero() || l.Now().Sub(l.lastSlow) >= l.Slow
	if l.GOOS == "darwin" {
		l.sampleMac(ctx, &m, slow)
	} else {
		l.sampleLinux(ctx, &m, slow)
	}
	if slow {
		l.lastSlow = l.Now()
	}
	if m.Users == nil {
		m.Users = []UserRSS{}
	}
	if m.Ports == nil {
		m.Ports = []Port{}
	}
	if m.Errors == nil {
		m.Errors = []string{}
	}
	l.last = m
	return m
}

func (l *Live) sampleLinux(ctx context.Context, m *Machine, slow bool) {
	read := func(name string) string {
		body, err := os.ReadFile(filepath.Join(l.Proc, name))
		if err != nil {
			m.Errors = append(m.Errors, err.Error())
			return ""
		}
		return string(body)
	}
	if text := read("loadavg"); text != "" {
		if load, err := parseLoad(text); err == nil {
			m.Load = load
		} else {
			m.Errors = append(m.Errors, err.Error())
		}
	}
	if text := read("meminfo"); text != "" {
		m.Memory, m.Swap = ParseMeminfo(text)
	}
	var listening []Listener
	for _, name := range []string{"net/tcp", "net/tcp6"} {
		body, err := os.ReadFile(filepath.Join(l.Proc, name))
		if err != nil {
			continue
		}
		listening = append(listening, ParseProcNetTCP(string(body))...)
	}
	m.Ports = l.ports(listening)
	if !slow {
		return
	}
	if df, err := l.run(ctx, dfCommand); err == nil {
		if row, err := diskRow(df); err == nil && len(row) >= 3 {
			m.Disk = disk("/", row[1], row[2])
		}
	} else {
		m.Errors = append(m.Errors, "df: "+err.Error())
	}
	m.Users = l.procUsers()
}

func (l *Live) sampleMac(ctx context.Context, m *Machine, slow bool) {
	if text, err := l.run(ctx, macLoadavgCommand); err == nil {
		fields := strings.Fields(strings.NewReplacer("{", " ", "}", " ").Replace(text))
		if load, err := parseLoad(strings.Join(fields, " ")); err == nil {
			m.Load = load
		}
	} else {
		m.Errors = append(m.Errors, "sysctl: "+err.Error())
	}
	if l.lastPorts.IsZero() || l.Now().Sub(l.lastPorts) >= macPortsEvery {
		// lsof also exits 1 when nothing listens; a failure with nothing
		// printed keeps the last ports rather than close them all.
		out, err := l.run(ctx, "lsof -nP -iTCP -sTCP:LISTEN -FpLn")
		if err == nil || strings.TrimSpace(out) != "" {
			m.Ports = ParseLsof(out)
			l.lastPorts = l.Now()
		} else {
			m.Errors = append(m.Errors, "lsof: "+err.Error())
		}
	}
	if !slow {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	if s, err := collectMac(ctx, l.Local); err == nil {
		m.Memory = Memory{TotalBytes: s.MemTotalBytes, UsedBytes: s.MemUsedBytes, AvailableBytes: s.MemAvailableBytes}
		m.Swap = Swap{TotalBytes: s.SwapTotalBytes, UsedBytes: s.SwapUsedBytes}
		m.Disk = disk("/", s.DiskUsedBytes, s.DiskAvailBytes)
	} else {
		m.Errors = append(m.Errors, err.Error())
	}
	if out, err := l.run(ctx, "ps -axo user=,rss="); err == nil {
		m.Users = ParsePSUsers(out)
	}
}

func disk(path string, used, available uint64) Disk {
	d := Disk{Path: path, UsedBytes: used, AvailableBytes: available}
	if total := used + available; total > 0 {
		d.UsedPercent = math.Round(float64(used)*1000/float64(total)) / 10
	}
	return d
}

func parseLoad(text string) (Load, error) {
	fields := strings.Fields(text)
	if len(fields) < 3 {
		return Load{}, fmt.Errorf("load average: unexpected %q", strings.TrimSpace(text))
	}
	var v [3]float64
	for i := range v {
		f, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			return Load{}, fmt.Errorf("load average: %w", err)
		}
		v[i] = f
	}
	return Load{Load1: v[0], Load5: v[1], Load15: v[2]}, nil
}

// ParseMeminfo reads /proc/meminfo, used memory counted as free(1) does:
// total less available.
func ParseMeminfo(text string) (Memory, Swap) {
	kb := map[string]uint64{}
	for _, line := range strings.Split(text, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		if v, err := strconv.ParseUint(fields[0], 10, 64); err == nil {
			kb[name] = v * 1024
		}
	}
	mem := Memory{TotalBytes: kb["MemTotal"], AvailableBytes: kb["MemAvailable"]}
	if mem.TotalBytes > mem.AvailableBytes {
		mem.UsedBytes = mem.TotalBytes - mem.AvailableBytes
	}
	swap := Swap{TotalBytes: kb["SwapTotal"]}
	if kb["SwapTotal"] > kb["SwapFree"] {
		swap.UsedBytes = kb["SwapTotal"] - kb["SwapFree"]
	}
	return mem, swap
}

// Listener is a listening TCP socket from /proc/net/tcp: its port and the
// uid that opened it.
type Listener struct {
	Port int
	UID  string
}

// ParseProcNetTCP reads the listening sockets of /proc/net/tcp or tcp6.
func ParseProcNetTCP(text string) []Listener {
	var out []Listener
	for i, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if i == 0 || len(fields) < 8 || fields[3] != "0A" {
			continue
		}
		_, hexPort, ok := strings.Cut(fields[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseUint(hexPort, 16, 16)
		if err != nil {
			continue
		}
		out = append(out, Listener{Port: int(port), UID: fields[7]})
	}
	return out
}

func (l *Live) ports(listening []Listener) []Port {
	owners := map[int]*string{}
	for _, s := range listening {
		if _, seen := owners[s.Port]; seen {
			continue
		}
		owners[s.Port] = l.nameOf(s.UID)
	}
	return sortedPorts(owners)
}

func (l *Live) nameOf(uid string) *string {
	if l.names == nil {
		l.names = map[string]string{}
	}
	name, ok := l.names[uid]
	if !ok {
		u, err := user.LookupId(uid)
		if err != nil {
			// Not cached: an account made after the sentinel started is found
			// on a later reading.
			return nil
		}
		name = u.Username
		l.names[uid] = name
	}
	return &name
}

func (l *Live) procUsers() []UserRSS {
	dirs, err := os.ReadDir(l.Proc)
	if err != nil {
		return nil
	}
	totals := map[string]uint64{}
	for _, d := range dirs {
		if _, err := strconv.Atoi(d.Name()); err != nil {
			continue
		}
		body, err := os.ReadFile(filepath.Join(l.Proc, d.Name(), "status"))
		if err != nil {
			continue
		}
		uid, rss := statusUIDAndRSS(string(body))
		if uid == "" || rss == 0 {
			continue
		}
		if name := l.nameOf(uid); name != nil {
			totals[*name] += rss
		}
	}
	return sortedUsers(totals)
}

func statusUIDAndRSS(text string) (uid string, rss uint64) {
	for _, line := range strings.Split(text, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		switch name {
		case "Uid":
			uid = fields[0]
		case "VmRSS":
			if v, err := strconv.ParseUint(fields[0], 10, 64); err == nil {
				rss = v * 1024
			}
		}
	}
	return uid, rss
}

// ParsePSUsers totals `ps -axo user=,rss=` by account.
func ParsePSUsers(out string) []UserRSS {
	totals := map[string]uint64{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if kb, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
			totals[fields[0]] += kb * 1024
		}
	}
	return sortedUsers(totals)
}

// ParseLsof reads `lsof -nP -iTCP -sTCP:LISTEN -FpLn`: each process's
// login, then the addresses it listens on.
func ParseLsof(out string) []Port {
	owners := map[int]*string{}
	var login *string
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		tag, value := line[0], line[1:]
		switch tag {
		case 'p':
			login = nil
		case 'L':
			if value != "" {
				v := value
				login = &v
			}
		case 'n':
			i := strings.LastIndex(value, ":")
			if i < 0 {
				continue
			}
			port, err := strconv.Atoi(value[i+1:])
			if err != nil {
				continue
			}
			if _, seen := owners[port]; !seen {
				owners[port] = login
			}
		}
	}
	return sortedPorts(owners)
}

func sortedPorts(owners map[int]*string) []Port {
	out := make([]Port, 0, len(owners))
	for port, owner := range owners {
		out = append(out, Port{Port: port, Owner: owner})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

func sortedUsers(totals map[string]uint64) []UserRSS {
	out := make([]UserRSS, 0, len(totals))
	for name, rss := range totals {
		out = append(out, UserRSS{User: name, RSSBytes: rss})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RSSBytes != out[j].RSSBytes {
			return out[i].RSSBytes > out[j].RSSBytes
		}
		return out[i].User < out[j].User
	})
	return out
}

// Changed says whether b differs from a in what a client shows: load to a
// hundredth, memory, swap and disk to a percent, each account's memory to a
// percent of the machine's, and the ports exactly.
func Changed(a, b Machine) bool {
	return Key(a) != Key(b)
}

// Key is a reading rounded to what a client shows.
func Key(m Machine) string {
	pct := func(part, whole uint64) int64 {
		if whole == 0 {
			return 0
		}
		return int64(math.Round(float64(part) * 100 / float64(whole)))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%.2f %.2f %.2f|%d %d %d|", m.Load.Load1, m.Load.Load5, m.Load.Load15,
		pct(m.Memory.UsedBytes, m.Memory.TotalBytes), pct(m.Swap.UsedBytes, m.Swap.TotalBytes), int64(math.Round(m.Disk.UsedPercent)))
	for _, u := range m.Users {
		if p := pct(u.RSSBytes, m.Memory.TotalBytes); p > 0 {
			fmt.Fprintf(&b, "%s=%d,", u.User, p)
		}
	}
	b.WriteByte('|')
	for _, p := range m.Ports {
		owner := ""
		if p.Owner != nil {
			owner = *p.Owner
		}
		fmt.Fprintf(&b, "%d:%s,", p.Port, owner)
	}
	return b.String()
}
