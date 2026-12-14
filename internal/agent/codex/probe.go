package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"syscall"
	"time"
)

// probeTimeout bounds ReadRateLimits. app-server answers a read in well under
// a second, so a longer wait means a stuck process.
const probeTimeout = 20 * time.Second

// ReadRateLimits starts `codex app-server` at path, asks for the current plan
// usage and returns it as the rate_limit_info a session event would carry.
// No thread is started, so nothing is spent. It returns an error when codex
// cannot start, is not signed in, or reports no known window.
func ReadRateLimits(ctx context.Context, path string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "app-server") //nolint:gosec // path comes from binary detection
	// A process group lets the kill reach anything app-server spawned.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start codex: %w", err)
	}
	defer func() {
		_ = in.Close()
		cancel()
		_ = cmd.Wait()
	}()
	return readRateLimits(ctx, in, out)
}

// readRateLimits runs the handshake and the read over an app-server's pipes.
func readRateLimits(ctx context.Context, w io.Writer, r io.Reader) (json.RawMessage, error) {
	send := func(v obj) error {
		_, err := w.Write(append(marshal(v), '\n'))
		return err
	}
	if err := send(obj{"id": 1, "method": "initialize",
		"params": obj{"clientInfo": obj{"name": "milepost", "title": "milepost", "version": clientVersion}}}); err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadBytes('\n')
		if l := bytes.TrimSpace(line); len(l) > 0 {
			var m rpcMsg
			if json.Unmarshal(l, &m) == nil && len(m.ID) > 0 && m.Method == "" {
				var id int
				if json.Unmarshal(m.ID, &id) == nil {
					if m.Error != nil {
						return nil, errors.New(m.Error.Message)
					}
					switch id {
					case 1:
						if err := send(obj{"method": "initialized"}); err != nil {
							return nil, err
						}
						if err := send(obj{"id": 2, "method": kindRateLimit}); err != nil {
							return nil, err
						}
					case 2:
						var res struct {
							RateLimits json.RawMessage `json:"rateLimits"`
						}
						if err := json.Unmarshal(m.Result, &res); err != nil {
							return nil, fmt.Errorf("read codex rate limits: %w", err)
						}
						var st limitState
						st.merge(res.RateLimits)
						info := st.info()
						if info == nil {
							return nil, errors.New("codex reported no usage windows")
						}
						return json.Marshal(info)
					}
				}
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("codex app-server ended before reporting usage: %w", err)
		}
	}
}
