package model

import (
	"testing"
	"time"
)

func TestParseDisplayID(t *testing.T) {
	tests := []struct {
		in      string
		want    DisplayID
		wantErr bool
	}{
		{"MOD-42", DisplayID{"MOD", 42}, false},
		{"mod-42", DisplayID{"MOD", 42}, false},
		{"MOD-0", DisplayID{}, true},
		{"M-1", DisplayID{}, true},
		{"MOD42", DisplayID{}, true},
		{"MOD-", DisplayID{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ParseDisplayID(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
			if err == nil && got.String() != "MOD-42" {
				t.Errorf("String() = %q", got.String())
			}
		})
	}
}

func TestValidPrefix(t *testing.T) {
	for _, s := range []string{"MOD", "A1"} {
		if !ValidPrefix(s) {
			t.Errorf("ValidPrefix(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"mod", "M", "TOOLONGPREFX", "1AB"} {
		if ValidPrefix(s) {
			t.Errorf("ValidPrefix(%q) = true, want false", s)
		}
	}
}

func TestCategoryIsFinished(t *testing.T) {
	want := map[Category]bool{
		CategoryBacklog:    false,
		CategoryTodo:       false,
		CategoryInProgress: false,
		CategoryWaiting:    false,
		CategoryDone:       true,
		CategoryCanceled:   true,
	}
	for c, w := range want {
		if c.IsFinished() != w {
			t.Errorf("%s.IsFinished() = %v, want %v", c, !w, w)
		}
	}
}

func TestParseCategoryAndPriority(t *testing.T) {
	if c, err := ParseCategory("in_progress"); err != nil || c != CategoryInProgress {
		t.Errorf("ParseCategory = %v, %v", c, err)
	}
	if c, err := ParseCategory("waiting"); err != nil || c != CategoryWaiting {
		t.Errorf("ParseCategory(waiting) = %v, %v", c, err)
	}
	if _, err := ParseCategory("nope"); err == nil {
		t.Error("ParseCategory(nope) should fail")
	}
	if p, err := ParsePriority("P2"); err != nil || p != P2 {
		t.Errorf("ParsePriority = %v, %v", p, err)
	}
	if _, err := ParsePriority("P4"); err == nil {
		t.Error("ParsePriority(P4) should fail")
	}
}

func TestPRStatusText(t *testing.T) {
	at := time.Date(2026, 10, 31, 21, 40, 0, 0, time.UTC)
	s := func(v string) *string { return &v }
	tests := []struct {
		name string
		pr   PullRequest
		want string
	}{
		{"never checked", PullRequest{}, ""},
		{"open failing mergeable", PullRequest{State: s("OPEN"), Checks: s("failing"), Mergeable: s("MERGEABLE"), CheckedAt: &at},
			"open, checks failing, mergeable (checked 2026-10-31 21:40)"},
		{"draft", PullRequest{State: s("OPEN"), IsDraft: true, Checks: s("pending"), Mergeable: s("CONFLICTING"), CheckedAt: &at},
			"draft, checks pending, conflicts (checked 2026-10-31 21:40)"},
		{"no checks", PullRequest{State: s("OPEN"), Checks: s("none"), Mergeable: s("MERGEABLE"), CheckedAt: &at},
			"open, mergeable (checked 2026-10-31 21:40)"},
		{"unknown mergeability", PullRequest{State: s("OPEN"), Checks: s("passing"), Mergeable: s("UNKNOWN"), CheckedAt: &at},
			"open, checks passing, checking mergeability (checked 2026-10-31 21:40)"},
		{"merged", PullRequest{State: s("MERGED"), Checks: s("passing"), Mergeable: s("UNKNOWN"), CheckedAt: &at},
			"merged (checked 2026-10-31 21:40)"},
		{"closed", PullRequest{State: s("CLOSED"), Checks: s("failing"), Mergeable: s("CONFLICTING"), CheckedAt: &at},
			"closed (checked 2026-10-31 21:40)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PRStatusText(tt.pr, time.UTC); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
