package preview

import (
	"net"
	"os"
	"os/exec"
	"testing"
	"time"
)

func startSleep(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Reap the child so a killed process does not linger as a zombie that
	// still answers signal 0.
	go func() { _ = cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd.Process.Pid
}

func TestStop(t *testing.T) {
	pid := startSleep(t)
	if !Alive(pid) {
		t.Fatal("child not alive")
	}
	start := time.Now()
	if err := Stop(pid, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if Alive(pid) {
		t.Error("still alive after Stop")
	}
	if time.Since(start) > 2*time.Second {
		t.Error("Stop exceeded the grace period")
	}
	if err := Stop(pid, time.Second); err != nil {
		t.Errorf("Stop on gone pid: %v", err)
	}
}

func TestRunning(t *testing.T) {
	if (Entry{PID: 999999, Port: 1}).Running() {
		t.Error("dead pid reported running")
	}
	// Live pid (this test process) with a closed port.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	e := Entry{PID: os.Getpid(), Port: port}
	if !e.Running() {
		t.Error("live pid with open port reported not running")
	}
	_ = ln.Close()
	if e.Running() {
		t.Error("live pid with closed port reported running")
	}
}
