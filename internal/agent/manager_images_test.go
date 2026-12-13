package agent_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

type imageEnv struct {
	*startEnv
	q *agent.Queue
}

// newImageEnv is a manager whose sessions look alive (a host seen just now), so
// Send queues the message instead of starting a host.
func newImageEnv(t *testing.T) *imageEnv {
	t.Helper()
	ie := &imageEnv{q: agent.NewQueue()}
	imgs := images.New(t.TempDir())
	ie.startEnv = newStartEnv(t, time.Second, func(c *agent.ManagerConfig) {
		c.Queue = ie.q
		c.Images = imgs
	}, nil)
	return ie
}

func (e *imageEnv) session(t *testing.T, display string) *model.AgentSession {
	t.Helper()
	id, _ := model.ParseDisplayID(display)
	a, err := e.st.CreateAgentSession(t.Context(), "tester", id, model.NewAgentSession{
		ConversationID: newUUID(display), WorktreePath: "/tmp/x", Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// sent calls Send and returns the command line the host would get.
func (e *imageEnv) sent(t *testing.T, sid, text string, ids []string) []byte {
	t.Helper()
	errc := make(chan error, 1)
	go func() { errc <- e.m.Send(t.Context(), sid, text, ids) }()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmds := e.q.Poll(ctx, sid, 5*time.Second)
	if len(cmds) != 1 {
		t.Fatalf("polled %d commands (Send: %v)", len(cmds), errors.Join(func() error {
			select {
			case err := <-errc:
				return err
			default:
				return nil
			}
		}()))
	}
	e.q.Ack(sid, cmds[0].ID)
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	return cmds[0].Line
}

func TestSendWithImages(t *testing.T) {
	e := newImageEnv(t)
	a := e.session(t, "MOD-1")
	info, err := e.m.SaveImage(a.ID, pngBytes)
	if err != nil {
		t.Fatal(err)
	}
	line := e.sent(t, a.ID, "look", []string{info.ID})
	if got := stream.RefIDs(line); !slices.Equal(got, []string{info.ID}) {
		t.Errorf("ref ids = %v, line %s", got, line)
	}
}

func TestSendDropsRepeatedImageIDs(t *testing.T) {
	e := newImageEnv(t)
	a := e.session(t, "MOD-1")
	one, err := e.m.SaveImage(a.ID, pngBytes)
	if err != nil {
		t.Fatal(err)
	}
	two, err := e.m.SaveImage(a.ID, append(slices.Clone(pngBytes), 0))
	if err != nil {
		t.Fatal(err)
	}
	line := e.sent(t, a.ID, "look", []string{two.ID, one.ID, two.ID, one.ID})
	if got := stream.RefIDs(line); !slices.Equal(got, []string{two.ID, one.ID}) {
		t.Errorf("ref ids = %v, want each once in the first-seen order", got)
	}
}

func TestSendImageOnly(t *testing.T) {
	e := newImageEnv(t)
	a := e.session(t, "MOD-1")
	info, err := e.m.SaveImage(a.ID, pngBytes)
	if err != nil {
		t.Fatal(err)
	}
	line := e.sent(t, a.ID, "", []string{info.ID})
	if got := stream.RefIDs(line); !slices.Equal(got, []string{info.ID}) {
		t.Errorf("ref ids = %v, line %s", got, line)
	}
}

func TestSendRejectsForeignAndBadIDs(t *testing.T) {
	e := newImageEnv(t)
	for _, extra := range []string{"y", "z"} {
		if _, err := e.st.CreateTask(t.Context(), "tester", "MOD", model.CreateTaskInput{Title: extra}); err != nil {
			t.Fatal(err)
		}
	}
	a, b := e.session(t, "MOD-1"), e.session(t, "MOD-2")
	other, err := e.m.SaveImage(b.ID, pngBytes)
	if err != nil {
		t.Fatal(err)
	}
	own, err := e.m.SaveImage(a.ID, append(append([]byte{}, pngBytes...), 1))
	if err != nil {
		t.Fatal(err)
	}
	// Six distinct images: repeats of one id count once, so they would not
	// reach the limit.
	six := []string{own.ID}
	for i := 2; i <= 6; i++ {
		info, err := e.m.SaveImage(a.ID, append(append([]byte{}, pngBytes...), byte(i)))
		if err != nil {
			t.Fatal(err)
		}
		six = append(six, info.ID)
	}
	for name, ids := range map[string][]string{"foreign": {other.ID}, "path": {"../x"}, "six": six, "unknown": {"nope.png"}} {
		if err := e.m.Send(t.Context(), a.ID, "hi", ids); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestSendBlankWithoutImages(t *testing.T) {
	e := newImageEnv(t)
	a := e.session(t, "MOD-1")
	if err := e.m.Send(t.Context(), a.ID, "  ", nil); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid", err)
	}
}

func TestSaveAndOpenImageErrors(t *testing.T) {
	e := newImageEnv(t)
	a := e.session(t, "MOD-1")
	if _, err := e.m.SaveImage("nope", pngBytes); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown session: %v", err)
	}
	if _, err := e.m.SaveImage(a.ID, []byte("<svg/>")); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("svg: %v", err)
	}
	if _, _, err := e.m.OpenImage(a.ID, "../x"); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("bad id: %v", err)
	}
	if _, _, err := e.m.OpenImage(a.ID, "00"+"00000000000000000000000000000000000000000000000000000000000000.png"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
}

func TestImagesRemovedWithSessionCleanup(t *testing.T) {
	logDir := t.TempDir()
	imgs := images.New(t.TempDir())
	e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) {
		c.LogDir, c.LogRetention, c.Images = logDir, time.Hour, imgs
	}, nil)
	ctx := t.Context()
	old := time.Now().Add(-2 * time.Hour)
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
		ConversationID: newUUID("MOD-1"), WorktreePath: "/tmp/x", Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	fin := model.AgentFinished
	if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &fin, FinishedAt: &old}); err != nil {
		t.Fatal(err)
	}
	info, err := e.m.SaveImage(a.ID, pngBytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logDir, a.ID+".jsonl"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.m.RemoveOldFiles(ctx); err != nil {
		t.Fatal(err)
	}
	if imgs.Has(a.ID, info.ID) {
		t.Error("image kept after the session's spool was removed")
	}
}

// The injected plugin copy holds the server token, so it must not outlive the
// session's other files.
func TestPluginCopyRemovedWithSessionCleanup(t *testing.T) {
	logDir := t.TempDir()
	e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) {
		c.LogDir, c.LogRetention = logDir, time.Hour
	}, nil)
	ctx := t.Context()
	old := time.Now().Add(-2 * time.Hour)
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
		ConversationID: newUUID("MOD-1"), WorktreePath: "/tmp/x", Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	fin := model.AgentFinished
	if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &fin, FinishedAt: &old}); err != nil {
		t.Fatal(err)
	}
	plug := filepath.Join(logDir, "plugin", a.ID)
	other := filepath.Join(logDir, "plugin", "OTHER")
	for _, d := range []string{plug, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(logDir, a.ID+".jsonl"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.m.RemoveOldFiles(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plug); !os.IsNotExist(err) {
		t.Errorf("plugin copy kept: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("another session's plugin copy was touched: %v", err)
	}
}

// The image directory is cleaned on its own: a session whose spool is already
// gone (or never existed) must not keep its images forever.
func TestImagesRemovedWithoutSpool(t *testing.T) {
	root := t.TempDir()
	imgs := images.New(root)
	e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) {
		c.LogDir, c.LogRetention, c.Images = t.TempDir(), time.Hour, imgs
	}, nil)
	ctx := t.Context()
	old := time.Now().Add(-2 * time.Hour)
	recent := time.Now().Add(-10 * time.Minute)
	for _, title := range []string{"b", "c"} {
		if _, err := e.st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}

	task := func(display string, state model.AgentState, finished *time.Time) string {
		a := (&imageEnv{startEnv: e}).session(t, display)
		if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &state, FinishedAt: finished}); err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	chat := func(n int, state model.AgentState, updated time.Time) string {
		a, err := e.st.CreateAgentChat(ctx, "tester", "MOD", model.NewAgentChat{
			ConversationID: newUUID(strings.Repeat("8", n)), Prompt: "p"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &state}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.st.DB().ExecContext(ctx, `UPDATE agent_sessions SET updated_at = ? WHERE id = ?`,
			updated.UTC().Format(time.RFC3339Nano), a.ID); err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	// save stores an image and sets its age. The session need not be in the store.
	save := func(sid string, mtime time.Time) string {
		info, err := imgs.Save(sid, pngBytes)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(root, "agent-images", sid, info.ID)
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		return info.ID
	}

	fin := model.AgentFinished
	cases := []struct {
		name  string
		sid   string
		mtime time.Time
		gone  bool
	}{
		{"finished past retention", task("MOD-1", fin, &old), recent, true},
		{"finished within retention", task("MOD-2", fin, &recent), old, false},
		{"running", task("MOD-3", model.AgentRunning, nil), old, false},
		{"chat stopped past retention", chat(1, model.AgentStopped, old), recent, true},
		{"chat failed past retention", chat(2, model.AgentFailed, old), recent, true},
		{"chat stopped within retention", chat(3, model.AgentStopped, recent), old, false},
		{"chat running", chat(4, model.AgentRunning, old), old, false},
		{"orphan with only old images", "01ORPHANOLD", old, true},
		{"orphan with a fresh image", "01ORPHANNEW", recent, false},
	}
	ids := make([]string, len(cases))
	for i, c := range cases {
		ids[i] = save(c.sid, c.mtime)
	}
	if err := e.m.RemoveOldFiles(ctx); err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
		if has := imgs.Has(c.sid, ids[i]); has == c.gone {
			t.Errorf("%s: Has = %v, want %v", c.name, has, !c.gone)
		}
	}
}
