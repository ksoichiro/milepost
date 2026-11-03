package markdown

import "testing"

func TestQuoteYAML(t *testing.T) {
	cases := map[string]string{
		`plain`:              `"plain"`,
		`He said "hi": \ ok`: `"He said \"hi\": \\ ok"`,
		"line1\nline2":       `"line1\nline2"`,
		"":                   `""`,
		"a\tb é \x00":        `"a\tb é \x00"`,
	}
	for in, want := range cases {
		if got := quoteYAML(in); got != want {
			t.Errorf("quoteYAML(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestFrontMatterValueKinds(t *testing.T) {
	s := "x"
	got, err := frontMatter([]kv{
		{"a", "one"},
		{"b", &s},
		{"c", (*string)(nil)},
		{"d", nil},
		{"e", []string{}},
		{"f", []string{"X-1", "X-2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "---\na: \"one\"\nb: \"x\"\nc: null\nd: null\ne: []\nf: [\"X-1\", \"X-2\"]\n---\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
