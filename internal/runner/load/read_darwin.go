package load

import (
	"context"
	"os/exec"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/ksoichiro/milepost/internal/model"
)

// The counters themselves are behind Mach calls, which need cgo. The programs
// of the system print the same numbers. They are named by path, since the PATH
// of a launchd job can lack /usr/sbin.
func readMachine(ctx context.Context) *model.RunnerLoad {
	var cpu int
	var cpuOK, memOK bool
	var used int64
	if out, err := output(ctx, "/usr/sbin/iostat", "-n", "0", "-c", "2", "-w", strconv.Itoa(int(sampleFor.Seconds()))); err == nil {
		cpu, cpuOK = parseIostat(out)
	}
	total, err := unix.SysctlUint64("hw.memsize")
	if err == nil {
		if out, err := output(ctx, "/usr/bin/vm_stat"); err == nil {
			used, memOK = parseVMStat(out)
		}
	}
	return combine(cpu, cpuOK, used, int64(total), memOK)
}

func output(ctx context.Context, name string, args ...string) (string, error) {
	b, err := exec.CommandContext(ctx, name, args...).Output()
	return string(b), err
}
