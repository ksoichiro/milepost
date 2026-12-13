package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func scanFixture(t *testing.T) *Store {
	t.Helper()
	s := newTestStore(t)
	manualProject(t, s, "MOD")
	manualProject(t, s, "OTH")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "subject", Body: ptr("subject body")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "second", Body: ptr("second body")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "third"})
	mustTask(t, s, "OTH", model.CreateTaskInput{Title: "foreign"})
	return s
}

func TestRelationScanLifecycle(t *testing.T) {
	t.Parallel()
	s := scanFixture(t)
	id := mustDisplayID(t, "MOD-1")
	sc, err := s.CreateRelationScan(t.Context(), "owner", id, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if sc.State != model.ScanRunning || len(sc.Candidates) != 0 {
		t.Errorf("scan = %+v", sc)
	}
	if _, err := s.CreateRelationScan(t.Context(), "owner", id, "claude"); !errors.Is(err, ErrConflict) {
		t.Errorf("second running scan = %v, want ErrConflict", err)
	}
	if _, err := s.CreateRelationScan(t.Context(), "owner", mustDisplayID(t, "MOD-2"), "claude"); err != nil {
		t.Errorf("scan of another task: %v", err)
	}
	if err := s.LinkTasks(t.Context(), "owner", id, mustDisplayID(t, "MOD-3"), "related"); err != nil {
		t.Fatal(err)
	}
	n, err := s.FinishRelationScan(t.Context(), sc.ID, 2, []RelationCandidateDraft{
		{Other: "MOD-2", Kind: "duplicates", Reason: " same thing "},
		{Other: "MOD-2", Kind: "related", Reason: "repeat"},      // repeated task
		{Other: "MOD-1", Kind: "related", Reason: "itself"},      // the scanned task
		{Other: "MOD-3", Kind: "related", Reason: "linked"},      // already linked
		{Other: "OTH-1", Kind: "related", Reason: "foreign"},     // other project
		{Other: "MOD-99", Kind: "related", Reason: "unknown"},    // unknown
		{Other: "MOD-2", Kind: "blocks", Reason: "bad kind"},     // unsupported kind
		{Other: "not an id", Kind: "related", Reason: "garbage"}, // unparsable
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("stored = %d, want 1", n)
	}
	got, err := s.LatestRelationScan(t.Context(), id)
	if err != nil || got == nil {
		t.Fatalf("latest = %v, %v", got, err)
	}
	if got.State != model.ScanSucceeded || got.Compared != 2 || got.FinishedAt == nil || len(got.Candidates) != 1 {
		t.Fatalf("scan = %+v", got)
	}
	c := got.Candidates[0]
	if c.DisplayID != "MOD-2" || c.Title != "second" || c.Kind != "duplicates" || c.Reason != "same thing" || c.Status != "pending" {
		t.Errorf("candidate = %+v", c)
	}
	if err := s.FailRelationScan(t.Context(), sc.ID, "late"); !errors.Is(err, ErrConflict) {
		t.Errorf("fail finished = %v, want ErrConflict", err)
	}
	if got, err := s.LatestRelationScan(t.Context(), mustDisplayID(t, "MOD-3")); err != nil || got != nil {
		t.Errorf("never scanned = %v, %v, want nil", got, err)
	}
}

func TestRelationScanFailAndInterrupt(t *testing.T) {
	t.Parallel()
	s := scanFixture(t)
	id := mustDisplayID(t, "MOD-1")
	sc, err := s.CreateRelationScan(t.Context(), "owner", id, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FailRelationScan(t.Context(), sc.ID, "boom"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.LatestRelationScan(t.Context(), id)
	if got.State != model.ScanFailed || got.Error != "boom" {
		t.Errorf("scan = %+v", got)
	}
	// A failed scan frees the slot, and a restart fails a running one.
	if _, err := s.CreateRelationScan(t.Context(), "owner", id, "claude"); err != nil {
		t.Fatal(err)
	}
	n, err := s.InterruptRelationScans(t.Context())
	if err != nil || n != 1 {
		t.Fatalf("interrupt = %d, %v", n, err)
	}
	got, _ = s.LatestRelationScan(t.Context(), id)
	if got.State != model.ScanFailed || got.Error != "interrupted by a restart" {
		t.Errorf("scan = %+v", got)
	}
}

func TestUpdateRelationCandidateLinks(t *testing.T) {
	t.Parallel()
	s := scanFixture(t)
	id := mustDisplayID(t, "MOD-1")
	sc, _ := s.CreateRelationScan(t.Context(), "owner", id, "claude")
	if _, err := s.FinishRelationScan(t.Context(), sc.ID, 2, []RelationCandidateDraft{
		{Other: "MOD-2", Kind: "duplicates", Reason: "a"},
		{Other: "MOD-3", Kind: "related", Reason: "b"},
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.LatestRelationScan(t.Context(), id)
	dup, rel := got.Candidates[0], got.Candidates[1]

	c, err := s.UpdateRelationCandidate(t.Context(), "owner", dup.ID, model.UpdateRelationCandidateInput{Status: "linked"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != "linked" || c.DecidedAt == nil {
		t.Errorf("candidate = %+v", c)
	}
	rs, _ := s.ListRelated(t.Context(), id)
	if len(rs) != 1 || rs[0].DisplayID != "MOD-2" || rs[0].Kind != "duplicates" {
		t.Errorf("related = %+v", rs)
	}
	if _, err := s.UpdateRelationCandidate(t.Context(), "owner", dup.ID, model.UpdateRelationCandidateInput{Status: "pending"}); !errors.Is(err, ErrConflict) {
		t.Errorf("reopen linked = %v, want ErrConflict", err)
	}

	c, err = s.UpdateRelationCandidate(t.Context(), "owner", rel.ID, model.UpdateRelationCandidateInput{Status: "dismissed"})
	if err != nil || c.Status != "dismissed" {
		t.Fatalf("dismiss = %+v, %v", c, err)
	}
	if rs, _ := s.ListRelated(t.Context(), id); len(rs) != 1 {
		t.Errorf("dismiss linked something: %+v", rs)
	}
	c, err = s.UpdateRelationCandidate(t.Context(), "owner", rel.ID, model.UpdateRelationCandidateInput{Status: "pending"})
	if err != nil || c.Status != "pending" || c.DecidedAt != nil {
		t.Errorf("back to pending = %+v, %v", c, err)
	}
	if _, err := s.UpdateRelationCandidate(t.Context(), "owner", rel.ID, model.UpdateRelationCandidateInput{Status: "bogus"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bogus status = %v, want ErrInvalid", err)
	}
	if _, err := s.UpdateRelationCandidate(t.Context(), "owner", "nope", model.UpdateRelationCandidateInput{Status: "linked"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id = %v, want ErrNotFound", err)
	}
}

func TestUpdateRelationCandidateRefusedLinkStaysPending(t *testing.T) {
	t.Parallel()
	s := scanFixture(t)
	id := mustDisplayID(t, "MOD-1")
	sc, _ := s.CreateRelationScan(t.Context(), "owner", id, "claude")
	if _, err := s.FinishRelationScan(t.Context(), sc.ID, 1, []RelationCandidateDraft{{Other: "MOD-2", Kind: "duplicates", Reason: "a"}}); err != nil {
		t.Fatal(err)
	}
	// The owner records the opposite direction by hand meanwhile, so the
	// candidate's link would make each repeat the other and is refused.
	if err := s.LinkTasks(t.Context(), "owner", mustDisplayID(t, "MOD-2"), id, "duplicates"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.LatestRelationScan(t.Context(), id)
	_, err := s.UpdateRelationCandidate(t.Context(), "owner", got.Candidates[0].ID, model.UpdateRelationCandidateInput{Status: "linked"})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("link = %v, want ErrInvalid", err)
	}
	got, _ = s.LatestRelationScan(t.Context(), id)
	if got.Candidates[0].Status != "pending" {
		t.Errorf("status = %s, want pending", got.Candidates[0].Status)
	}
}

func TestRelationScanInput(t *testing.T) {
	t.Parallel()
	s := scanFixture(t)
	id := mustDisplayID(t, "MOD-1")
	long := strings.Repeat("x", 2000)
	if _, err := s.UpdateTask(t.Context(), "owner", mustDisplayID(t, "MOD-2"), model.UpdateTaskInput{Body: &long}); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"one", "Refine proposal\n\nnoise", "two", "three", "four"} {
		if _, err := s.AddComment(t.Context(), "claude-code", mustDisplayID(t, "MOD-2"), model.CreateCommentInput{Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.LinkTasks(t.Context(), "owner", id, mustDisplayID(t, "MOD-3"), "related"); err != nil {
		t.Fatal(err)
	}
	in, err := s.RelationScanInput(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if in.Subject.DisplayID != "MOD-1" || in.Subject.Body != "subject body" {
		t.Errorf("subject = %+v", in.Subject)
	}
	// MOD-3 is linked and OTH-1 is another project.
	if len(in.Others) != 1 || in.Others[0].DisplayID != "MOD-2" {
		t.Fatalf("others = %+v", in.Others)
	}
	o := in.Others[0]
	if len(o.Body) != 800 {
		t.Errorf("body length = %d, want 800", len(o.Body))
	}
	if len(o.Comments) != 3 || o.Comments[0] != "four" || o.Comments[2] != "two" {
		t.Errorf("comments = %q, want the newest three without the refine proposal", o.Comments)
	}
}
