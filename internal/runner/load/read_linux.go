package load

import (
	"context"
	"os"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func readMachine(ctx context.Context) *model.RunnerLoad {
	cpu, cpuOK := readCPU(ctx)
	var used, total int64
	var memOK bool
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		used, total, memOK = parseMeminfo(string(b))
	}
	return combine(cpu, cpuOK, used, total, memOK)
}

func readCPU(ctx context.Context) (int, bool) {
	before, ok := readTimes()
	if !ok {
		return 0, false
	}
	select {
	case <-ctx.Done():
		return 0, false
	case <-time.After(sampleFor):
	}
	now, ok := readTimes()
	if !ok {
		return 0, false
	}
	return now.percentSince(before)
}

func readTimes() (cpuTimes, bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTimes{}, false
	}
	return parseProcStat(string(b))
}
