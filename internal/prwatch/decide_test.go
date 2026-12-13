package prwatch_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/prwatch"
)

func rd(checks, mergeable, head string, runs ...int64) model.PRCheck {
	return model.PRCheck{State: model.PRStateOpen, Checks: checks, Mergeable: mergeable, HeadSHA: head, FailedRuns: runs}
}

func TestDecide(t *testing.T) {
	asked := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	ptr := func(c model.PRCheck) *model.PRCheck { return &c }
	merged := rd("passing", "MERGEABLE", "h1")
	merged.State = "MERGED"
	closed := rd("failing", "CONFLICTING", "h1", 1)
	closed.State = "CLOSED"
	draft := rd("failing", "CONFLICTING", "h1", 1)
	draft.IsDraft = true
	running := rd("failing", "MERGEABLE", "h1", 1)
	running.Running = true
	requested := model.PRReaction{ResolveRequests: 1, ResolveRequestedAt: &asked, ResolveHead: "h1"}
	stale1 := requested
	stale1.StaleConflictReads = 1
	fixAsked := model.PRReaction{RerunSHA: "h1", FixRequests: 1, FixRequestedAt: &asked, FixHead: "h1"}
	fixStale1 := fixAsked
	fixStale1.StaleFixReads = 1
	fixCleared := func(t *testing.T, r model.PRReaction) {
		t.Helper()
		if r.FixRequestedAt != nil || r.FixHead != "" || r.StaleFixReads != 0 {
			t.Errorf("fix record not cleared: %+v", r)
		}
	}

	cases := []struct {
		name         string
		prev         *model.PRCheck
		cur          model.PRCheck
		react        model.PRReaction
		turnEnded    bool
		fixTurnEnded bool
		want         []prwatch.Action
		check        func(*testing.T, model.PRReaction)
	}{
		{name: "fix requested, turn running", prev: ptr(rd("failing", "MERGEABLE", "h1", 5)), cur: rd("failing", "MERGEABLE", "h1", 5),
			react: fixAsked},
		{name: "fix requested, first stale read", prev: ptr(rd("failing", "MERGEABLE", "h1", 5)), cur: rd("failing", "MERGEABLE", "h1", 5),
			react: fixAsked, fixTurnEnded: true,
			check: func(t *testing.T, r model.PRReaction) {
				if r.StaleFixReads != 1 || r.FixRequestedAt == nil {
					t.Errorf("reaction %+v", r)
				}
			}},
		{name: "fix requested, second stale read", prev: ptr(rd("failing", "MERGEABLE", "h1", 5)), cur: rd("failing", "MERGEABLE", "h1", 5),
			react: fixStale1, fixTurnEnded: true,
			want: []prwatch.Action{prwatch.ActAttentionCINoPush}},
		{name: "fix requested, checks running again are not a stale read",
			prev: ptr(rd("failing", "MERGEABLE", "h1", 5)), cur: running,
			react: fixAsked, fixTurnEnded: true},
		{name: "fix requested, turn ended on a conflict request only", prev: ptr(rd("failing", "MERGEABLE", "h1", 5)), cur: rd("failing", "MERGEABLE", "h1", 5),
			react: fixAsked, turnEnded: true},
		{name: "fix requested, agent pushed", prev: ptr(rd("failing", "MERGEABLE", "h1", 5)), cur: rd("pending", "MERGEABLE", "h2"),
			react: fixStale1, fixTurnEnded: true, check: fixCleared},
		{name: "fix requested, passing clears the record", prev: ptr(rd("pending", "MERGEABLE", "h1")), cur: rd("passing", "MERGEABLE", "h1"),
			react: fixAsked, fixTurnEnded: true,
			want: []prwatch.Action{prwatch.ActReportPassed}, check: fixCleared},
		{name: "fix requested, new head failing asks through the usual cycle", prev: ptr(rd("pending", "MERGEABLE", "h2")), cur: rd("failing", "MERGEABLE", "h2", 6),
			react: fixStale1, fixTurnEnded: true,
			want: []prwatch.Action{prwatch.ActRerun}, check: fixCleared},
		{name: "first conflicting", cur: rd("none", "CONFLICTING", "h1"),
			want: []prwatch.Action{prwatch.ActRequestResolve},
			check: func(t *testing.T, r model.PRReaction) {
				if r.ResolveRequests != 1 || r.ResolveHead != "h1" {
					t.Errorf("reaction %+v", r)
				}
			}},
		{name: "first failing with runs", cur: rd("failing", "MERGEABLE", "h1", 5),
			want: []prwatch.Action{prwatch.ActRerun},
			check: func(t *testing.T, r model.PRReaction) {
				if r.RerunSHA != "h1" {
					t.Errorf("RerunSHA %q", r.RerunSHA)
				}
			}},
		{name: "first passing", cur: rd("passing", "MERGEABLE", "h1")},
		{name: "pending to passing", prev: ptr(rd("pending", "MERGEABLE", "h1")), cur: rd("passing", "MERGEABLE", "h1"),
			react: model.PRReaction{FixRequests: 1},
			want:  []prwatch.Action{prwatch.ActReportPassed},
			check: func(t *testing.T, r model.PRReaction) {
				if r.FixRequests != 0 {
					t.Errorf("FixRequests %d", r.FixRequests)
				}
			}},
		{name: "none to passing is not a completion", prev: ptr(rd("none", "MERGEABLE", "h1")), cur: rd("passing", "MERGEABLE", "h1")},
		{name: "pending to failing after rerun", prev: ptr(rd("pending", "MERGEABLE", "h1")), cur: rd("failing", "MERGEABLE", "h1", 5),
			react: model.PRReaction{RerunSHA: "h1"},
			want:  []prwatch.Action{prwatch.ActRequestFix},
			check: func(t *testing.T, r model.PRReaction) {
				if r.FixRequests != 1 {
					t.Errorf("FixRequests %d", r.FixRequests)
				}
			}},
		{name: "failing without Actions runs", cur: rd("failing", "MERGEABLE", "h1"),
			want: []prwatch.Action{prwatch.ActRequestFix}},
		{name: "failing unchanged, head unknown before", prev: ptr(rd("failing", "MERGEABLE", "")), cur: rd("failing", "MERGEABLE", "h1", 5)},
		{name: "failing unchanged", prev: ptr(rd("failing", "MERGEABLE", "h1", 5)), cur: rd("failing", "MERGEABLE", "h1", 5)},
		{name: "failing after two fixes on a new head", prev: ptr(rd("pending", "MERGEABLE", "h2")), cur: rd("failing", "MERGEABLE", "h2", 5),
			react: model.PRReaction{RerunSHA: "h1", FixRequests: 2},
			want:  []prwatch.Action{prwatch.ActRerun}},
		{name: "failing after two fixes, rerun done", prev: ptr(rd("pending", "MERGEABLE", "h2")), cur: rd("failing", "MERGEABLE", "h2", 5),
			react: model.PRReaction{RerunSHA: "h2", FixRequests: 2},
			want:  []prwatch.Action{prwatch.ActAttentionCI}},
		{name: "failing while running", cur: running},
		{name: "failing running to failing done", prev: ptr(running), cur: rd("failing", "MERGEABLE", "h1", 1),
			want: []prwatch.Action{prwatch.ActRerun}},
		{name: "draft to ready while conflicting", prev: ptr(draft), cur: rd("none", "CONFLICTING", "h1"),
			want: []prwatch.Action{prwatch.ActRequestResolve}},
		{name: "conflicting requested turn running", prev: ptr(rd("none", "CONFLICTING", "h1")), cur: rd("none", "CONFLICTING", "h1"),
			react: requested},
		{name: "first stale read", prev: ptr(rd("none", "CONFLICTING", "h1")), cur: rd("none", "CONFLICTING", "h1"),
			react: requested, turnEnded: true,
			check: func(t *testing.T, r model.PRReaction) {
				if r.StaleConflictReads != 1 {
					t.Errorf("StaleConflictReads %d", r.StaleConflictReads)
				}
			}},
		{name: "second stale read", prev: ptr(rd("none", "CONFLICTING", "h1")), cur: rd("none", "CONFLICTING", "h1"),
			react: stale1, turnEnded: true,
			want: []prwatch.Action{prwatch.ActAttentionConflict}},
		{name: "head changed, second read, asks again", prev: ptr(rd("none", "CONFLICTING", "h2")), cur: rd("none", "CONFLICTING", "h2"),
			react: stale1,
			want:  []prwatch.Action{prwatch.ActRequestResolve},
			check: func(t *testing.T, r model.PRReaction) {
				if r.ResolveRequests != 2 || r.ResolveHead != "h2" || r.StaleConflictReads != 0 {
					t.Errorf("reaction %+v", r)
				}
			}},
		{name: "head changed, requests used up", prev: ptr(rd("none", "CONFLICTING", "h3")), cur: rd("none", "CONFLICTING", "h3"),
			react: model.PRReaction{ResolveRequests: 2, ResolveRequestedAt: &asked, ResolveHead: "h2", StaleConflictReads: 1},
			want:  []prwatch.Action{prwatch.ActAttentionConflict}},
		{name: "conflicting with no request left", prev: ptr(rd("none", "MERGEABLE", "h1")), cur: rd("none", "CONFLICTING", "h1"),
			react: model.PRReaction{ResolveRequests: 2},
			want:  []prwatch.Action{prwatch.ActAttentionConflict}},
		{name: "mergeable clears the record", prev: ptr(rd("none", "CONFLICTING", "h1")), cur: rd("none", "MERGEABLE", "h1"),
			react: stale1,
			check: func(t *testing.T, r model.PRReaction) {
				if r.ResolveRequests != 0 || r.ResolveRequestedAt != nil || r.ResolveHead != "" || r.StaleConflictReads != 0 {
					t.Errorf("reaction %+v", r)
				}
			}},
		{name: "merged", cur: merged},
		{name: "closed", cur: closed},
		{name: "draft", cur: draft},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			acts, next := prwatch.Decide(prwatch.Input{Prev: tc.prev, Cur: tc.cur, Reaction: tc.react,
				TurnEnded: tc.turnEnded, FixTurnEnded: tc.fixTurnEnded})
			if !reflect.DeepEqual(acts, tc.want) {
				t.Errorf("actions = %v, want %v", acts, tc.want)
			}
			if tc.check != nil {
				tc.check(t, next)
			} else if len(tc.want) == 0 && !reflect.DeepEqual(next, tc.react) {
				t.Errorf("reaction changed: %+v, was %+v", next, tc.react)
			}
		})
	}
}

func TestDecideUnknownKeepsConflictRecord(t *testing.T) {
	asked := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	react := model.PRReaction{ResolveRequests: 1, ResolveRequestedAt: &asked, ResolveHead: "h1"}
	conflicting := rd("none", "CONFLICTING", "h1")
	unknown := rd("none", "UNKNOWN", "h1")
	acts, react := prwatch.Decide(prwatch.Input{Prev: &conflicting, Cur: unknown, Reaction: react})
	if len(acts) != 0 {
		t.Fatalf("unknown: %v", acts)
	}
	acts, _ = prwatch.Decide(prwatch.Input{Prev: &unknown, Cur: conflicting, Reaction: react})
	if len(acts) != 0 {
		t.Errorf("conflicting again sent %v", acts)
	}
}
