package stats

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const procNetTCP = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1001        0 20001 1 0000000000000000 100 0 0 10 0
   1: 00000000:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 20002 1 0000000000000000 100 0 0 10 0
   2: 0100007F:1F90 0100007F:D431 01 00000000:00000000 00:00000000 00000000  1001        0 20003 1 0000000000000000 20 4 30 10 -1
`

const meminfo = `MemTotal:        2000000 kB
MemFree:          500000 kB
MemAvailable:    1500000 kB
SwapTotal:       1000000 kB
SwapFree:         750000 kB
`

func TestParseProcNetTCPKeepsOnlyListeningSockets(t *testing.T) {
	got := ParseProcNetTCP(procNetTCP)
	if len(got) != 2 || got[0] != (Listener{Port: 8080, UID: "1001"}) || got[1] != (Listener{Port: 22, UID: "0"}) {
		t.Fatalf("got %+v", got)
	}
}

func TestParseMeminfoCountsUsedAsTotalLessAvailable(t *testing.T) {
	mem, swap := ParseMeminfo(meminfo)
	if mem.TotalBytes != 2000000*1024 || mem.UsedBytes != 500000*1024 || mem.AvailableBytes != 1500000*1024 {
		t.Fatalf("memory %+v", mem)
	}
	if swap.TotalBytes != 1000000*1024 || swap.UsedBytes != 250000*1024 {
		t.Fatalf("swap %+v", swap)
	}
}

func TestParseLsofTakesEachPortsLogin(t *testing.T) {
	got := ParseLsof("p101\nLalice\nn*:3000\nn[::1]:3000\np202\nLroot\nn127.0.0.1:22\n")
	if len(got) != 2 || got[0].Port != 22 || *got[0].Owner != "root" || got[1].Port != 3000 || *got[1].Owner != "alice" {
		t.Fatalf("got %+v", got)
	}
}

func TestParsePSUsersTotalsEachAccount(t *testing.T) {
	got := ParsePSUsers("alice 100\nroot 50\nalice 30\n")
	if len(got) != 2 || got[0] != (UserRSS{User: "alice", RSSBytes: 130 * 1024}) {
		t.Fatalf("got %+v", got)
	}
}

func TestKeyChangesOnlyWithWhatAClientShows(t *testing.T) {
	alice := "alice"
	a := Machine{Load: Load{Load1: 0.5}, Memory: Memory{TotalBytes: 1000, UsedBytes: 500}, Ports: []Port{{Port: 22}}}
	b := a
	b.Memory.UsedBytes = 501
	if Changed(a, b) {
		t.Fatal("a byte of memory counted as a change")
	}
	b.Load.Load1 = 0.51
	if !Changed(a, b) {
		t.Fatal("a change in load did not count")
	}
	c := a
	c.Ports = []Port{{Port: 22}, {Port: 3000, Owner: &alice}}
	if !Changed(a, c) {
		t.Fatal("a new port did not count")
	}
}

func TestLiveReadsProcWithoutStartingAProcessBetweenSlowReads(t *testing.T) {
	proc := t.TempDir()
	write := func(name, body string) {
		path := filepath.Join(proc, name)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("loadavg", "0.42 0.30 0.10 1/100 12345\n")
	write("meminfo", meminfo)
	write("net/tcp", procNetTCP)
	runs := 0
	clock := time.Unix(1_800_000_000, 0)
	l := &Live{Local: countingClient{runs: &runs}, GOOS: "linux", Slow: 10 * time.Second, Proc: proc, Now: func() time.Time { return clock }}
	m := l.Sample(context.Background())
	if m.Load.Load1 != 0.42 || len(m.Ports) != 2 || m.Memory.UsedBytes == 0 {
		t.Fatalf("first reading %+v", m)
	}
	first := runs
	clock = clock.Add(time.Second)
	write("loadavg", "0.90 0.30 0.10 1/100 12345\n")
	m = l.Sample(context.Background())
	if runs != first || m.Load.Load1 != 0.9 || m.Disk.UsedBytes == 0 {
		t.Fatalf("a quick reading ran %d commands or lost the disk: %+v", runs-first, m)
	}
}

type countingClient struct {
	fakeClient
	runs *int
}

func (c countingClient) Run(_ context.Context, cmd string) (string, error) {
	*c.runs++
	return "Filesystem 1B-blocks Used Available Use% Mounted on\n/dev/vda1 1000 600 400 60% /\n", nil
}
