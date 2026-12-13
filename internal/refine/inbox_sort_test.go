package refine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// sortingRunner is a fakeRunner that can also sort inbox tasks.
type sortingRunner struct {
	*fakeRunner
	read    SortReadOutput
	readErr error
	out     SortOutput
	err     error
	reads   chan SortReadInput
	sorts   chan SortStepInput
}

func newSortingRunner() *sortingRunner {
	return &sortingRunner{fakeRunner: newFakeRunner(), reads: make(chan SortReadInput, 4), sorts: make(chan SortStepInput, 4),
		out: SortOutput{Decision: model.SortMove, Project: "AAA", Reason: "about AAA", Title: "Reply to Alice", Body: "Alice asks."}}
}

func (r *sortingRunner) SortRead(_ context.Context, in SortReadInput) (SortReadOutput, error) {
	r.reads <- in
	return r.read, r.readErr
}

func (r *sortingRunner) Sort(_ context.Context, in SortStepInput) (SortOutput, error) {
	r.sorts <- in
	return r.out, r.err
}

// inboxSetup makes the inbox IN with one task whose title is a URL, and the
// target project AAA.
func inboxSetup(t *testing.T) (*store.Store, model.DisplayID) {
	t.Helper()
	s := newStore(t)
	newProject(t, s, "IN", model.CreateProjectInput{})
	on := true
	if _, err := s.UpdateProject(t.Context(), "tester", "IN", model.UpdateProjectInput{Inbox: &on}); err != nil {
		t.Fatal(err)
	}
	newProject(t, s, "AAA", model.CreateProjectInput{})
	task, err := s.CreateTask(t.Context(), "tester", "IN", model.CreateTaskInput{Title: "https://example.com/thread"})
	if err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID(task.DisplayID)
	return s, id
}

func waitSort(t *testing.T, s *store.Store, id model.DisplayID, want string) *model.InboxSort {
	t.Helper()
	var x *model.InboxSort
	waitFor(t, "sort "+want, func() bool {
		var err error
		if x, err = s.LatestInboxSort(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		return x != nil && x.State == want
	})
	return x
}

func TestStartSortReadsAndMoves(t *testing.T) {
	s, id := inboxSetup(t)
	r := newSortingRunner()
	r.read = SortReadOutput{Opened: true, Text: "Alice asks for a reply."}
	m := newTestManager(t, s, r, Config{Language: "Japanese", Model: "sonnet", SortReadTools: []string{"WebFetch(domain:example.com)"}})
	x, err := m.StartSort(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if x.State != model.ScanRunning || x.Backend != model.RefineBackendClaude {
		t.Errorf("started = %+v", x)
	}
	got := waitSort(t, s, id, model.ScanSucceeded)
	if got.Outcome != model.SortMoved || got.MovedTo != "AAA-1" || got.ReadState != model.SortReadDone {
		t.Errorf("sort = %+v", got)
	}
	read := <-r.reads
	if read.Language != "Japanese" || read.Model != "sonnet" || len(read.Tools) != 1 {
		t.Errorf("read input = %+v", read)
	}
	sorted := <-r.sorts
	if sorted.ReadText != "Alice asks for a reply." || len(sorted.Projects) != 1 || sorted.Projects[0].Prefix != "AAA" {
		t.Errorf("sort input = %+v", sorted)
	}
}

func TestStartSortWithoutReadTools(t *testing.T) {
	s, id := inboxSetup(t)
	r := newSortingRunner()
	r.out = SortOutput{Decision: model.SortStay, Reason: "unclear", Title: "t", Body: "b"}
	m := newTestManager(t, s, r, Config{})
	if _, err := m.StartSort(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	got := waitSort(t, s, id, model.ScanSucceeded)
	if got.ReadState != model.SortReadUnavailable || got.Outcome != model.SortStayed || len(r.reads) != 0 {
		t.Errorf("sort = %+v, reads = %d", got, len(r.reads))
	}
	if in := <-r.sorts; in.ReadState != model.SortReadUnavailable {
		t.Errorf("sort input = %+v", in)
	}
}

func TestStartSortReadFailureStillSorts(t *testing.T) {
	s, id := inboxSetup(t)
	r := newSortingRunner()
	r.readErr = &Error{Kind: model.RefineErrorAPI, Reason: "boom"}
	m := newTestManager(t, s, r, Config{SortReadTools: []string{"mcp__slack__get_thread"}})
	if _, err := m.StartSort(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	got := waitSort(t, s, id, model.ScanSucceeded)
	if got.ReadState != model.SortReadFailed || got.Outcome != model.SortMoved {
		t.Errorf("sort = %+v", got)
	}
}

func TestStartSortFailure(t *testing.T) {
	s, id := inboxSetup(t)
	r := newSortingRunner()
	r.err = &Error{Kind: model.RefineErrorAuth, Reason: "Not signed in."}
	m := newTestManager(t, s, r, Config{})
	if _, err := m.StartSort(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	got := waitSort(t, s, id, model.ScanFailed)
	if got.ErrorKind != string(model.RefineErrorAuth) || !strings.Contains(got.ErrorDetail, "Not signed in.") {
		t.Errorf("sort = %+v", got)
	}
	// A failed run can be started again.
	r.err = nil
	if _, err := m.StartSort(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	waitSort(t, s, id, model.ScanSucceeded)
}

func TestStartSortRefusesTasksOutsideTheInbox(t *testing.T) {
	s, _ := inboxSetup(t)
	other := newTask(t, s, "AAA")
	m := newTestManager(t, s, newSortingRunner(), Config{})
	if _, err := m.StartSort(t.Context(), "owner", other); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestStartSortBackendWithoutSorter(t *testing.T) {
	s, id := inboxSetup(t)
	m := newTestManager(t, s, newFakeRunner(), Config{})
	if _, err := m.StartSort(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	got := waitSort(t, s, id, model.ScanFailed)
	if !strings.Contains(got.ErrorDetail, "cannot sort tasks") {
		t.Errorf("sort = %+v", got)
	}
}

func TestCodexReadNeedsCodexRead(t *testing.T) {
	m := &Manager{cfg: Config{SortReadTools: []string{"WebFetch"}}}
	if m.canRead(model.RefineBackendCodex) {
		t.Error("codex read without codex_read")
	}
	if !m.canRead(model.RefineBackendClaude) {
		t.Error("claude cannot read with read tools")
	}
	m.cfg = Config{SortCodexRead: true, SortReadTools: []string{"Bash"}}
	if !m.canRead(model.RefineBackendCodex) || m.canRead(model.RefineBackendClaude) {
		t.Error("codex_read must enable codex only, and Bash alone is no read tool")
	}
}
