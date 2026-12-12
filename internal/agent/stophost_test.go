package agent

import (
	"os/exec"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// stopHost signals through the process handle, not the pid, and never through
// the pid-based Kill when a handle exists.
func TestStopHostUsesProcessSignal(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	var got atomic.Int32
	m := &Manager{cfg: ManagerConfig{
		StopGrace: time.Second,
		Kill:      func(int, syscall.Signal) { t.Error("pid-based Kill was used") },
	}}
	ok := m.stopHost(HostProcess{PID: 1, Done: done, Signal: func(sig syscall.Signal) error {
		got.Store(int32(sig))
		close(done)
		return nil
	}})
	if !ok || syscall.Signal(got.Load()) != syscall.SIGTERM {
		t.Errorf("ok = %v, signal = %v", ok, syscall.Signal(got.Load()))
	}
}

// The handle refuses a signal once the process was reaped, which is the window
// between Wait returning and Done closing in which the pid may be reused.
func TestProcessSignalRefusedAfterWait(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if err := cmd.Process.Signal(syscall.SIGTERM); err == nil {
		t.Error("Signal after Wait succeeded")
	}
}
