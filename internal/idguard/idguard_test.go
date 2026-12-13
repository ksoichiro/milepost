package idguard

import (
	"reflect"
	"strings"
	"testing"
)

func TestScan(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []string
	}{
		{"plain", "fix MOD-42 now", []string{"MOD-42"}},
		{"lowercase branch", "implement-mod-9", []string{"mod-9"}},
		{"several, deduplicated", "MOD-1, MOD-2 and MOD-1", []string{"MOD-1", "MOD-2"}},
		{"line edges", "MOD-7", []string{"MOD-7"}},
		{"other prefix", "UTF-8 SHA-256 CVE-2024-1234", nil},
		{"embedded in a word", "REMOD-4 and MODX-4 and MOD-4x", nil},
		{"no number", "MOD- and MOD-abc", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Scan("MOD", tt.text)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Scan = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestScanPrefixWithDigit(t *testing.T) {
	got := Scan("A1", "see A1-3")
	if !reflect.DeepEqual(got, []string{"A1-3"}) {
		t.Errorf("got %v", got)
	}
}

func TestClassify(t *testing.T) {
	tests := []struct {
		name      string
		command   string
		push      bool
		textHas   string
		bodyFiles []string
	}{
		{"unrelated", "ls -la", false, "", nil},
		{"push", "git push -u origin feat/x", true, "feat/x", nil},
		{"push after other command", "make ci && git push", true, "", nil},
		{"other command mentioning an ID is not scanned", "fuda comment add MOD-1 -m x && git push origin b", true, "origin b", nil},
		{"gh pr create", `gh pr create --title "t MOD-1" --body-file .pr-body.local.md`, false, "t MOD-1", []string{".pr-body.local.md"}},
		{"gh pr edit short flag", "gh pr edit 3 -F body.md", false, "", []string{"body.md"}},
		{"gh pr view is ignored", "gh pr view 3", false, "", nil},
		{"body file from stdin", "gh pr create --body-file -", false, "", nil},
		{"quoted body file", `gh pr create --body-file "a b.md"`, false, "", []string{"a b.md"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := Classify(tt.command)
			if c.Push != tt.push {
				t.Errorf("Push = %v, want %v", c.Push, tt.push)
			}
			if tt.textHas != "" && !strings.Contains(c.Text, tt.textHas) {
				t.Errorf("Text = %q lacks %q", c.Text, tt.textHas)
			}
			if tt.textHas == "" && c.Text != "" && tt.command == "fuda comment add MOD-1 -m x && git push" {
				t.Errorf("Text = %q", c.Text)
			}
			if !reflect.DeepEqual(c.BodyFiles, tt.bodyFiles) {
				t.Errorf("BodyFiles = %v, want %v", c.BodyFiles, tt.bodyFiles)
			}
		})
	}
}

func TestClassifyPushTextStopsAtSeparator(t *testing.T) {
	c := Classify("git push origin b && fuda comment add MOD-1 -m done")
	if Scan("MOD", c.Text) != nil {
		t.Errorf("Text = %q should not include the later command", c.Text)
	}
}

func TestAllowed(t *testing.T) {
	if Allowed("git push", "") {
		t.Error("allowed without the switch")
	}
	if !Allowed("git push", "1") {
		t.Error("env switch ignored")
	}
	if !Allowed("MILEPOST_ALLOW_TASK_IDS=1 git push", "") {
		t.Error("inline switch ignored")
	}
	if !Allowed("FUDA_ALLOW_TASK_IDS=1 git push", "") {
		t.Error("inline switch under its old name ignored")
	}
}
