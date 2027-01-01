package load

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestParseProcStat(t *testing.T) {
	t.Parallel()
	before, ok := parseProcStat("cpu  100 0 50 800 50 0 0 0 30 0\ncpu0 1 2 3 4\n")
	if !ok || before != (cpuTimes{busy: 150, total: 1000}) {
		t.Fatalf("times = %+v, %v", before, ok)
	}
	now, _ := parseProcStat("cpu  130 10 70 830 50 5 5 0 30 0\n")
	if p, ok := now.percentSince(before); !ok || p != 70 {
		t.Fatalf("percent = %d, %v, want 70", p, ok)
	}
	if _, ok := before.percentSince(before); ok {
		t.Fatal("no time has passed, so there is no percentage")
	}
	for _, s := range []string{"", "intr 1 2 3 4 5", "cpu 1 2", "cpu a b c d e"} {
		if _, ok := parseProcStat(s); ok {
			t.Errorf("%q was read", s)
		}
	}
}

func TestParseMeminfo(t *testing.T) {
	t.Parallel()
	used, total, ok := parseMeminfo("MemTotal:       1000 kB\nMemFree:         100 kB\nMemAvailable:    400 kB\nHugePages_Total:       0\n")
	if !ok || used != 600<<10 || total != 1000<<10 {
		t.Fatalf("memory = %d of %d, %v", used, total, ok)
	}
	for _, s := range []string{"", "MemTotal: 1000 kB\n", "MemAvailable: 5 kB\n", "MemTotal: 5 kB\nMemAvailable: 9 kB\n"} {
		if _, _, ok := parseMeminfo(s); ok {
			t.Errorf("%q was read", s)
		}
	}
}

func TestParseIostat(t *testing.T) {
	t.Parallel()
	const out = "      cpu    load average\n us sy id   1m   5m   15m\n  4  3 93  2.10 2.20 2.30\n 30 12 58  2.10 2.20 2.30\n"
	if p, ok := parseIostat(out); !ok || p != 42 {
		t.Fatalf("percent = %d, %v, want the 42 of the last line", p, ok)
	}
	for _, s := range []string{"", "iostat: not permitted", " us sy id\n 1 2 97\n", "a\nb\nc\nx y z\n"} {
		if _, ok := parseIostat(s); ok {
			t.Errorf("%q was read", s)
		}
	}
}

func TestParseVMStat(t *testing.T) {
	t.Parallel()
	const out = `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                                    9.
Pages wired down:                             20.
Pages purgeable:                               5.
"Translation faults":                 1234567890.
File-backed pages:                            70.
Anonymous pages:                             100.
Pages occupied by compressor:                 30.
`
	if n, ok := parseVMStat(out); !ok || n != 145*16384 {
		t.Fatalf("used = %d, %v", n, ok)
	}
	for _, s := range []string{"", "page size of \n", "(page size of x bytes)\n", "(page size of 4096 bytes)\nAnonymous pages: 3.\n"} {
		if _, ok := parseVMStat(s); ok {
			t.Errorf("%q was read", s)
		}
	}
}

func TestCombineKeepsWhatCouldBeRead(t *testing.T) {
	t.Parallel()
	if combine(5, false, 1, 2, false) != nil {
		t.Error("nothing was read, yet there is a reading")
	}
	if l := combine(0, true, 1, 2, false); l.CPUPercent == nil || *l.CPUPercent != 0 || l.MemoryTotal != 0 {
		t.Errorf("only the CPU: %+v", l)
	}
	if l := combine(0, false, 1, 2, true); l.CPUPercent != nil || l.MemoryUsed != 1 || l.MemoryTotal != 2 {
		t.Errorf("only the memory: %+v", l)
	}
}

// The first call has nothing yet, none of them waits, and a reading that fails
// takes the old value away.
func TestMeterDoesNotWait(t *testing.T) {
	t.Parallel()
	results := make(chan *model.RunnerLoad)
	m := &Meter{Read: func(context.Context) *model.RunnerLoad { return <-results }}
	for range 3 {
		if l := m.Load(); l != nil {
			t.Fatalf("load before the first reading = %+v", l)
		}
	}
	want := &model.RunnerLoad{MemoryUsed: 1, MemoryTotal: 2}
	results <- want
	eventually(t, func() bool { return m.Load() == want })
	results <- nil
	eventually(t, func() bool { return m.Load() == nil })
	results <- nil
}

func TestReadThisMachine(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("nothing is read on " + runtime.GOOS)
	}
	l := readMachine(t.Context())
	if l == nil || l.MemoryTotal <= 0 || l.MemoryUsed <= 0 || l.MemoryUsed > l.MemoryTotal {
		t.Fatalf("load = %+v", l)
	}
	// iostat may be refused, in a sandbox for example.
	if l.CPUPercent != nil && (*l.CPUPercent < 0 || *l.CPUPercent > 100) {
		t.Fatalf("cpu = %d", *l.CPUPercent)
	}
	t.Logf("memory %d of %d, cpu known: %v", l.MemoryUsed, l.MemoryTotal, l.CPUPercent != nil)
}

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it did not happen")
		}
	}
}
