package query

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func terms(vals ...string) []Term {
	out := make([]Term, 0, len(vals))
	for _, v := range vals {
		out = append(out, Term{Value: v})
	}
	return out
}

func TestParseKeys(t *testing.T) {
	f, err := Parse(`project:MOD status:"In Progress" -category:done type:Feature priority:P1 milestone:"0.3" parent:MOD-12 open:true`)
	if err != nil {
		t.Fatal(err)
	}
	open := true
	want := Filter{
		Project:   terms("MOD"),
		Status:    terms("In Progress"),
		Category:  []Term{{Value: "done", Negated: true}},
		Type:      terms("Feature"),
		Priority:  terms("P1"),
		Milestone: terms("0.3"),
		Parent:    terms("MOD-12"),
		Open:      &open,
	}
	if !reflect.DeepEqual(f, want) {
		t.Errorf("Parse = %+v, want %+v", f, want)
	}
}

func TestParseTextAndIDs(t *testing.T) {
	f, err := Parse(`portal lighting MOD-42 mod-7 "exact phrase"`)
	if err != nil {
		t.Fatal(err)
	}
	if f.Text != "portal lighting exact phrase" {
		t.Errorf("Text = %q", f.Text)
	}
	want := []model.DisplayID{{Prefix: "MOD", Number: 42}, {Prefix: "MOD", Number: 7}}
	if !reflect.DeepEqual(f.IDs, want) {
		t.Errorf("IDs = %v, want %v", f.IDs, want)
	}
}

func TestParseOpenFalseAndRepeatedKeys(t *testing.T) {
	f, err := Parse(`open:false status:a status:b -status:c`)
	if err != nil {
		t.Fatal(err)
	}
	if f.Open == nil || *f.Open {
		t.Errorf("Open = %v, want false", f.Open)
	}
	want := []Term{{Value: "a"}, {Value: "b"}, {Value: "c", Negated: true}}
	if !reflect.DeepEqual(f.Status, want) {
		t.Errorf("Status = %v", f.Status)
	}
	if !f.SuppressesDefaultOpen() {
		t.Error("SuppressesDefaultOpen should be true when Open is set")
	}
}

func TestParseErrors(t *testing.T) {
	for _, tc := range []struct{ in, token string }{
		{`foo:bar`, "foo:bar"},
		{`ok status:"open`, `status:"open`},
		{`open:maybe`, "open:maybe"},
		{`status:`, "status:"},
	} {
		_, err := Parse(tc.in)
		var pe *ParseError
		if !errors.As(err, &pe) {
			t.Errorf("Parse(%q) err = %v, want *ParseError", tc.in, err)
			continue
		}
		if pe.Token != tc.token || !strings.Contains(err.Error(), tc.token) {
			t.Errorf("Parse(%q) token = %q, err = %q", tc.in, pe.Token, err)
		}
	}
}

func TestParseEmpty(t *testing.T) {
	for _, in := range []string{"", "   \t "} {
		f, err := Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(f, Filter{}) || f.SuppressesDefaultOpen() {
			t.Errorf("Parse(%q) = %+v", in, f)
		}
	}
}

func TestSuppressesDefaultOpen(t *testing.T) {
	for in, want := range map[string]bool{
		"":                     false,
		"type:Bug":             false,
		"-status:Backlog":      false,
		"status:Done":          true,
		`status:"In Progress"`: true,
		"-category:done":       true,
		"category:todo":        true,
		"open:false":           true,
	} {
		f, err := Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.SuppressesDefaultOpen(); got != want {
			t.Errorf("Parse(%q).SuppressesDefaultOpen() = %v, want %v", in, got, want)
		}
	}
}

func TestParseOpenAll(t *testing.T) {
	for _, in := range []string{"open:all", "open:any", "open:true open:all"} {
		f, err := Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", in, err)
		}
		if !f.OpenAll || f.Open != nil {
			t.Errorf("Parse(%q) OpenAll = %v Open = %v, want true, nil", in, f.OpenAll, f.Open)
		}
		if !f.SuppressesDefaultOpen() {
			t.Errorf("Parse(%q) should suppress the default open filter", in)
		}
	}
	f, err := Parse("open:all open:false")
	if err != nil {
		t.Fatal(err)
	}
	if f.OpenAll || f.Open == nil || *f.Open {
		t.Errorf("later open:false: OpenAll = %v Open = %v", f.OpenAll, f.Open)
	}
	var pe *ParseError
	if _, err := Parse("-open:all"); !errors.As(err, &pe) {
		t.Errorf("-open:all err = %v, want *ParseError", err)
	}
}

func TestParsePullRequestTokens(t *testing.T) {
	f, err := Parse(`pr:33 -pr:#33 branch:feature/x`)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Term{{Value: "33"}, {Value: "#33", Negated: true}}; !reflect.DeepEqual(f.PR, want) {
		t.Errorf("PR = %+v", f.PR)
	}
	if !reflect.DeepEqual(f.Branch, terms("feature/x")) {
		t.Errorf("Branch = %+v", f.Branch)
	}

	f, err = Parse(`#33 https://github.com/o/r/pull/33 docs-x 33`)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"#33", "https://github.com/o/r/pull/33"}; !reflect.DeepEqual(f.PRRefs, want) {
		t.Errorf("PRRefs = %v", f.PRRefs)
	}
	if f.Text != "docs-x 33" {
		t.Errorf("Text = %q", f.Text)
	}
	if want := []string{"docs-x", "33"}; !reflect.DeepEqual(f.Words, want) {
		t.Errorf("Words = %v", f.Words)
	}
}

func TestParseLabel(t *testing.T) {
	f, err := Parse(`label:bug -label:"needs design" label:ui`)
	if err != nil {
		t.Fatal(err)
	}
	want := []Term{{Value: "bug"}, {Value: "needs design", Negated: true}, {Value: "ui"}}
	if !reflect.DeepEqual(f.Label, want) {
		t.Errorf("Label = %+v, want %+v", f.Label, want)
	}
}

func TestParseBlocked(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]bool{"blocked:true": true, "blocked:false": false, "-blocked:true": false, "-blocked:false": true} {
		f, err := Parse(in)
		if err != nil || f.Blocked == nil || *f.Blocked != want {
			t.Errorf("Parse(%q) = %+v, %v; want Blocked %v", in, f, err, want)
		}
	}
	var pe *ParseError
	if _, err := Parse("blocked:maybe"); !errors.As(err, &pe) {
		t.Errorf("blocked:maybe err = %v, want ParseError", err)
	}
}
