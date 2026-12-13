// Package stubbin builds the stub claude for tests that start it as a child
// process.
//
// The stub used to be a copy of the race-instrumented test binary. Under
// `go test -race ./...` on macOS that child sometimes died while starting
// (ThreadSanitizer CHECK failures, exit code 66 or -1) and started slowly
// under load, which failed tests that only needed a claude to talk to. The
// stub is built without -race so neither can happen.
package stubbin

import (
	"fmt"
	"os/exec"
	"path/filepath"
)

// Build compiles the stub into dir and returns the path of the executable.
// `go test -race` does not pass -race to a nested `go build`.
func Build(dir string) (string, error) {
	path := filepath.Join(dir, "stubclaude")
	cmd := exec.Command("go", "build", "-o", path, "github.com/ksoichiro/milepost/internal/agent/stubclaude/cmd/stubclaude")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("build stub claude: %w\n%s", err, out)
	}
	return path, nil
}
