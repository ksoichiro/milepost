package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"time"
)

// Smoke starts binary on a throwaway data directory and a free port, waits for
// GET /api/v1/health and returns the version it reports. The process is
// stopped before it returns.
func Smoke(ctx context.Context, binary string) (string, error) {
	dataDir, err := os.MkdirTemp("", "milepost-smoke-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dataDir) }()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	proc := exec.CommandContext(ctx, binary, "server", "run")
	// The throwaway server must not read the production config or token.
	proc.Env = append(os.Environ(), "MILEPOST_DATA_DIR="+dataDir, "MILEPOST_LISTEN="+addr,
		"MILEPOST_URL=http://"+addr, "MILEPOST_TOKEN=", "MILEPOST_BASE_PATH=/", "XDG_CONFIG_HOME="+dataDir)
	if err := proc.Start(); err != nil {
		return "", err
	}
	exited := make(chan struct{})
	go func() { _ = proc.Wait(); close(exited) }()
	defer func() {
		cancel()
		<-exited
	}()

	for {
		if v, err := healthVersion(ctx, "http://"+addr); err == nil {
			return v, nil
		}
		select {
		case <-exited:
			return "", errors.New("the staged server exited before it became healthy")
		case <-ctx.Done():
			return "", fmt.Errorf("the staged server did not become healthy: %w", ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func healthVersion(ctx context.Context, base string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/health", nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("health: %s", resp.Status)
	}
	var body struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", err
	}
	return body.Version, nil
}
