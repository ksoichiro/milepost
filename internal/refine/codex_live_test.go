package refine

import (
	"context"
	"os"
	"os/exec"
	"testing"
)

// TestCodexLive runs the real codex once, to catch a schema or flag the stub
// would not. It is off by default because it uses the owner's ChatGPT plan:
// MILEPOST_LIVE_CODEX=1 go test ./internal/refine -run TestCodexLive
func TestCodexLive(t *testing.T) {
	if os.Getenv("MILEPOST_LIVE_CODEX") == "" {
		t.Skip("set MILEPOST_LIVE_CODEX=1 to run the real codex")
	}
	home, _ := os.UserHomeDir()
	path, err := ResolveCodex("", exec.LookPath, home)
	if err != nil {
		t.Skip(err)
	}
	r := CodexRunner{Path: path, Timeout: defaultProbeTimeout * 3}
	if err := r.CheckModel(context.Background(), ""); err != nil {
		t.Fatalf("CheckModel: %v", err)
	}
	got, err := r.CheckBlanks(context.Background(), CheckInput{Language: "English", Title: "t", Body: "- [ ] either", Labels: []string{"either"}})
	if err != nil {
		t.Fatalf("CheckBlanks: %v", err)
	}
	t.Logf("rewrites: %v", got)
	out, err := r.Run(context.Background(), testInput(), t.TempDir())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	t.Logf("proposal: %+v", out)
}
