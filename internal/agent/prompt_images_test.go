package agent_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

type promptImageEnv struct {
	*startEnv
	pending *images.Store
	session *images.Store
	root    string
}

func newPromptImageEnv(t *testing.T) *promptImageEnv {
	t.Helper()
	dir := t.TempDir()
	pe := &promptImageEnv{pending: images.NewPendingStore(dir), session: images.New(dir), root: dir}
	pe.startEnv = newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) {
		c.Images, c.PendingImages = pe.session, pe.pending
	}, hostSpawner(t))
	return pe
}

func (e *promptImageEnv) upload(t *testing.T, prefix string, data []byte) string {
	t.Helper()
	info, err := e.m.SavePendingImage(t.Context(), prefix, data)
	if err != nil {
		t.Fatal(err)
	}
	return info.ID
}

func TestStartChatSendsPromptImages(t *testing.T) {
	e := newPromptImageEnv(t)
	id := e.upload(t, "MOD", pngBytes)
	a, err := e.m.StartChat(t.Context(), "tester", "MOD", agent.ChatInput{Prompt: "What is this?", ImageIDs: []string{id, id}})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	// The image moved to the session and left the pending directory.
	if !e.session.Has(a.ID, id) {
		t.Error("the image is not in the session's directory")
	}
	p, _ := e.st.GetProject(t.Context(), "MOD")
	if e.pending.Has(p.ID, id) {
		t.Error("the image is still pending")
	}
	// The first message reaches the agent as one message with a reference.
	if !e.hasEvent(t, a.ID, "What is this?") || !e.hasEvent(t, a.ID, `"milepost_ref"`) || !e.hasEvent(t, a.ID, id) {
		t.Error("the first message lacks the image reference")
	}
}

func TestStartChatRejectsBadPromptImages(t *testing.T) {
	e := newPromptImageEnv(t)
	ctx := t.Context()
	addChatProject(t, e.startEnv)
	foreign := e.upload(t, "CHT", pngBytes)
	six := make([]string, 6)
	for i := range six {
		six[i] = e.upload(t, "MOD", append(append([]byte{}, pngBytes...), byte(i)))
	}
	for name, ids := range map[string][]string{
		"unknown":         {strings.Repeat("a", 64) + ".png"},
		"malformed":       {"../x"},
		"another project": {foreign},
		"six":             six,
	} {
		_, err := e.m.StartChat(ctx, "tester", "MOD", agent.ChatInput{Prompt: "hi", ImageIDs: ids})
		if !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%s: StartChat = %v, want ErrInvalid", name, err)
		}
	}
	if chats, err := e.st.ListAgentChats(ctx, "MOD", ""); err != nil || len(chats) != 0 {
		t.Errorf("chats = %+v, %v", chats, err)
	}
}

func TestStartSendsPromptImages(t *testing.T) {
	e := newPromptImageEnv(t)
	id := e.upload(t, "MOD", pngBytes)
	a, err := startTask(t, e.startEnv, agent.StartInput{Prompt: "Look at this", ImageIDs: []string{id}})
	if err != nil {
		t.Fatal(err)
	}
	if !e.session.Has(a.ID, id) {
		t.Error("the image is not in the session's directory")
	}
	waitFor(t, "image event", func() bool { return e.hasEvent(t, a.ID, id) })
	if _, err := startTask(t, e.startEnv, agent.StartInput{Prompt: "again", ImageIDs: []string{id}}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("a sent image is not pending any more: Start = %v, want ErrInvalid", err)
	}
}

func TestPendingImagesSweptByAge(t *testing.T) {
	e := newPromptImageEnv(t)
	old := e.upload(t, "MOD", pngBytes)
	fresh := e.upload(t, "MOD", append(append([]byte{}, pngBytes...), 1))
	p, _ := e.st.GetProject(t.Context(), "MOD")
	dir := filepath.Join(e.root, "agent-images-pending", p.ID)
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, old), past, past); err != nil {
		t.Fatal(err)
	}
	e.m.RemovePendingImages(time.Hour)
	if e.pending.Has(p.ID, old) || !e.pending.Has(p.ID, fresh) {
		t.Errorf("old kept = %v, fresh kept = %v", e.pending.Has(p.ID, old), e.pending.Has(p.ID, fresh))
	}
}
