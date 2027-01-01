package refine

import (
	"reflect"
	"testing"
	"unicode/utf8"
)

func labels(bs []Blank) []string {
	var out []string
	for _, b := range bs {
		out = append(out, b.Label)
	}
	return out
}

func TestFindBlanksLabelRule(t *testing.T) {
	tests := []struct {
		body string
		want []string
	}{
		{"a **[要確認: 保存先]** b **[TBD：x]** c", []string{"保存先", "x"}},
		{"**[`a:b` を使うか]**", []string{"`a:b` を使うか"}},
		{"**[理由]**", []string{"理由"}},
		{"**太字**", nil},
		{"**[]**", nil},
		{"**[要確認: ]**", nil},
	}
	for _, tt := range tests {
		got := labels(FindBlanks(tt.body))
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("FindBlanks(%q) labels = %q, want %q", tt.body, got, tt.want)
		}
	}
}

func TestFindBlanksOffsets(t *testing.T) {
	body := "x **[要確認:  保存先 ]** y"
	bs := FindBlanks(body)
	if len(bs) != 1 {
		t.Fatalf("got %d blanks", len(bs))
	}
	if got := body[bs[0].LabelStart:bs[0].LabelEnd]; got != "保存先" {
		t.Errorf("offsets select %q", got)
	}
}

func TestFindBlanksSkipsCode(t *testing.T) {
	body := "`**[要確認: a]**` and\n```\n**[要確認: b]**\n```\n**[要確認: c]**"
	got := labels(FindBlanks(body))
	if !reflect.DeepEqual(got, []string{"c"}) {
		t.Errorf("labels = %q, want [c]", got)
	}
}

func TestReplaceLabels(t *testing.T) {
	body := "x **[要確認: どちらにするか]** y **[要確認: 版]** z"
	got := ReplaceLabels(body, FindBlanks(body), map[int]string{1: "保存先は SQLite と JSON のどちらにするか"})
	want := "x **[要確認: 保存先は SQLite と JSON のどちらにするか]** y **[要確認: 版]** z"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	body = "**[理由]**"
	got = ReplaceLabels(body, FindBlanks(body), map[int]string{1: "削除する理由"})
	if got != "**[削除する理由]**" {
		t.Errorf("got %q", got)
	}
}

func TestReplaceLabelsDropsUnsafe(t *testing.T) {
	body := "**[要確認: a]** and **[要確認: b]**"
	bs := FindBlanks(body)
	if got := ReplaceLabels(body, bs, map[int]string{1: "a]b", 2: "ok"}); got != "**[要確認: a]** and **[要確認: ok]**" {
		t.Errorf("got %q", got)
	}
	for _, bad := range []string{"a**b", "a\nb", "a\rb", "  ", ""} {
		if got := ReplaceLabels(body, bs, map[int]string{1: bad}); got != body {
			t.Errorf("rewrite %q applied: %q", bad, got)
		}
	}
	for _, idx := range []int{0, 3} {
		if got := ReplaceLabels(body, bs, map[int]string{idx: "ok"}); got != body {
			t.Errorf("index %d applied: %q", idx, got)
		}
	}
	got := ReplaceLabels(body, bs, map[int]string{1: "`config.toml` の値"})
	if got != "**[要確認: `config.toml` の値]** and **[要確認: b]**" {
		t.Errorf("got %q", got)
	}
}

func TestFindBlanksUnicodeSpace(t *testing.T) {
	body := "**[要確認：\u3000保存先\u3000]**"
	bs := FindBlanks(body)
	if len(bs) != 1 || bs[0].Label != "保存先" {
		t.Fatalf("blanks = %+v", bs)
	}
	if got := body[bs[0].LabelStart:bs[0].LabelEnd]; got != bs[0].Label {
		t.Errorf("offsets select %q, want %q", got, bs[0].Label)
	}
	got := ReplaceLabels(body, bs, map[int]string{1: "保存先の種類"})
	if !utf8.ValidString(got) || got != "**[要確認：\u3000保存先の種類\u3000]**" {
		t.Errorf("got %q", got)
	}
}

func TestReplaceLabelsDropsUnbalancedBacktick(t *testing.T) {
	// The lone backtick opens a code span that would swallow "]**" and make the
	// marker stop being a blank.
	body := "a **[要確認: x]** b `c` d **[要確認: y]**"
	bs := FindBlanks(body)
	want := "a **[要確認: x]** b `c` d **[要確認: ok]**"
	if got := ReplaceLabels(body, bs, map[int]string{1: "`a", 2: "ok"}); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestReplaceLabelsDropsColonInPrefixlessBlank(t *testing.T) {
	// Without a prefix, a colon in the rewrite would make the text after it the
	// label.
	body := "**[理由]** and **[版]**"
	bs := FindBlanks(body)
	for _, colon := range []string{"理由: 削除", "理由：削除"} {
		want := "**[理由]** and **[新しい版]**"
		if got := ReplaceLabels(body, bs, map[int]string{1: colon, 2: "新しい版"}); got != want {
			t.Errorf("rewrite %q: got %q, want %q", colon, got, want)
		}
	}
}

func TestFindBlanksDuringWork(t *testing.T) {
	tests := []struct {
		body string
		want bool
	}{
		{"**[Ask during work: which layout]**", true},
		{"**[ask During Work : which layout]**", true},
		{"**[実行中に確認: どちらの配置にするか]**", true},
		{"**[実行中に確認：どちらの配置にするか]**", true},
		{"**[TBD: which layout]**", false},
		{"**[要確認: 実行中に確認: どちらにするか]**", false},
		{"**[実行中に確認]**", false},
		{"**[which layout to ask during work]**", false},
	}
	for _, tt := range tests {
		bs := FindBlanks(tt.body)
		if len(bs) != 1 {
			t.Fatalf("FindBlanks(%q) = %d blanks, want 1", tt.body, len(bs))
		}
		if bs[0].DuringWork != tt.want {
			t.Errorf("FindBlanks(%q) DuringWork = %v, want %v", tt.body, bs[0].DuringWork, tt.want)
		}
	}
}

func TestReplaceLabelsKeepsDuringWorkMarker(t *testing.T) {
	body := "**[実行中に確認: どちらにするか]**"
	got := ReplaceLabels(body, FindBlanks(body), map[int]string{1: "一覧の配置を縦と横のどちらにするか"})
	if want := "**[実行中に確認: 一覧の配置を縦と横のどちらにするか]**"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
