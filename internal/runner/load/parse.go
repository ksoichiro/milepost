package load

import (
	"math"
	"strconv"
	"strings"
)

// The parsers are built on every system, so that their tests run on every
// system too.

// cpuTimes are the counters of the first line of /proc/stat.
type cpuTimes struct{ busy, total uint64 }

// parseProcStat reads the counters of all CPUs together.
func parseProcStat(s string) (cpuTimes, bool) {
	line, _, _ := strings.Cut(s, "\n")
	f := strings.Fields(line)
	// user nice system idle iowait irq softirq steal. The guest times that
	// follow are already part of user and nice.
	if len(f) < 5 || f[0] != "cpu" {
		return cpuTimes{}, false
	}
	var t cpuTimes
	for i, v := range f[1:min(len(f), 9)] {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return cpuTimes{}, false
		}
		t.total += n
		if i != 3 && i != 4 {
			t.busy += n
		}
	}
	return t, true
}

// percentSince returns how busy the CPUs were between two readings.
func (t cpuTimes) percentSince(before cpuTimes) (int, bool) {
	// The kernel does not promise that iowait only grows.
	if t.total <= before.total || t.busy < before.busy {
		return 0, false
	}
	p := float64(t.busy-before.busy) / float64(t.total-before.total) * 100
	return clampPercent(p), true
}

// parseMeminfo reads /proc/meminfo. What the kernel can give back at once, such
// as its file cache, is not used memory.
func parseMeminfo(s string) (used, total int64, ok bool) {
	var available int64
	var hasAvailable bool
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = n << 10
		case "MemAvailable:":
			available, hasAvailable = n<<10, true
		}
	}
	if total <= 0 || !hasAvailable || available > total {
		return 0, 0, false
	}
	return total - available, total, true
}

// parseIostat reads the CPU part of `iostat -n 0 -c 2`. Its first line of
// numbers is the average since the machine started, so the last one counts.
func parseIostat(s string) (int, bool) {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	// Two lines of headings and two of numbers.
	if len(lines) < 4 {
		return 0, false
	}
	f := strings.Fields(lines[len(lines)-1])
	// us sy id, then the load averages.
	if len(f) < 3 {
		return 0, false
	}
	idle, err := strconv.ParseFloat(f[2], 64)
	if err != nil || idle < 0 || idle > 100 {
		return 0, false
	}
	return clampPercent(100 - idle), true
}

// parseVMStat reads the used bytes from vm_stat, counted as "Memory Used" of
// Activity Monitor is: the memory of apps, wired memory and what the compressor
// holds. The file cache is left out.
func parseVMStat(s string) (int64, bool) {
	head, rest, _ := strings.Cut(s, "\n")
	_, after, found := strings.Cut(head, "page size of ")
	if !found {
		return 0, false
	}
	digits, _, _ := strings.Cut(after, " ")
	size, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || size <= 0 {
		return 0, false
	}
	pages := map[string]int64{}
	for line := range strings.Lines(rest) {
		name, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if n, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), "."), 10, 64); err == nil {
			pages[strings.Trim(name, `"`)] = n
		}
	}
	var used int64
	for name, sign := range map[string]int64{"Anonymous pages": 1, "Pages purgeable": -1, "Pages wired down": 1, "Pages occupied by compressor": 1} {
		n, ok := pages[name]
		if !ok {
			return 0, false
		}
		used += sign * n
	}
	return used * size, used > 0
}

func clampPercent(p float64) int {
	return int(math.Round(min(max(p, 0), 100)))
}
