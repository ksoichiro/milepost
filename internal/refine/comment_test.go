package refine

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestProposalCommentFormat(t *testing.T) {
	got := ProposalComment(Output{Title: "T", Body: "## B\ntext"})
	want := "Refine proposal\n\n**Title:** T\n\n## B\ntext"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestProposalCommentWithObjection(t *testing.T) {
	for kind, label := range map[model.ObjectionKind]string{
		model.ObjectionResolved: "already resolved",
		model.ObjectionGone:     "target gone",
		model.ObjectionConflict: "conflicts with the repository",
	} {
		got := ProposalComment(Output{Title: "T", Body: "B", Objection: &model.Objection{Kind: kind, Reason: "R"}})
		want := "Refine proposal\n\n**Objection (" + label + "):** R\n\n**Title:** T\n\nB"
		if got != want {
			t.Errorf("%s: got %q want %q", kind, got, want)
		}
	}
}

func TestProposalCommentWithMultilineObjectionReason(t *testing.T) {
	reason := "- a\n- b"
	got := ProposalComment(Output{Title: "T", Body: "B", Objection: &model.Objection{Kind: model.ObjectionGone, Reason: reason}})
	want := "Refine proposal\n\n**Objection (target gone):**\n\n- a\n- b\n\n**Title:** T\n\nB"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestFailureCommentFormat(t *testing.T) {
	got := FailureComment(&Error{Kind: model.RefineErrorOther, Reason: "Refine failed."})
	if want := "Refine failed: Refine failed."; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	got = FailureComment(&Error{Kind: model.RefineErrorOther, Reason: "Boom.", Detail: "stderr text"})
	if want := "Refine failed: Boom.\n\n```\nstderr text\n```"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestFailureCommentTruncatesOnRuneBoundary(t *testing.T) {
	got := FailureComment(&Error{Reason: "x", Detail: strings.Repeat("あ", 1000)})
	if !utf8.ValidString(got) {
		t.Fatal("invalid UTF-8")
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(got, "Refine failed: x\n\n```\n"), "\n```")
	if len(inner) > 2048 || len(inner) < 2048-3 {
		t.Errorf("fenced detail is %d bytes", len(inner))
	}
}

func TestFailureCommentFenceOutgrowsBackticks(t *testing.T) {
	got := FailureComment(&Error{Reason: "x", Detail: "a ```` b\n"})
	want := "Refine failed: x\n\n`````\na ```` b\n`````"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestFailureCommentTrimsTrailingNewlines(t *testing.T) {
	got := FailureComment(&Error{Reason: "x", Detail: "err\n\n"})
	if want := "Refine failed: x\n\n```\nerr\n```"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestProposalCommentWithNote(t *testing.T) {
	got := ProposalComment(Output{Title: "T", Body: "B", Note: "Careful."})
	if want := "Refine proposal\n\n**Title:** T\n\nB\n\n> Note: Careful."; got != want {
		t.Errorf("comment = %q, want %q", got, want)
	}
}

func TestProposalCommentWithLabel(t *testing.T) {
	got := ProposalComment(Output{Title: "T", Body: "B", Label: "bug"})
	want := "Refine proposal\n\n**Title:** T\n\n**Label:** bug\n\nB"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}
