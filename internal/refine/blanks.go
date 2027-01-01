package refine

import (
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Blank is a blank left in a refined body: strong text in square brackets.
// LabelStart and LabelEnd are byte offsets of the label text inside the body,
// after the prefix, its colon and any spaces, and before the closing "]".
type Blank struct {
	Label                string
	LabelStart, LabelEnd int
	// DuringWork marks a question that only a result of the work can answer. It
	// does not have to be answered before the work starts.
	DuringWork bool
}

// duringWorkPrefixes are the texts before the colon that mark a question to ask
// during the work. They are fixed, not translated like "TBD": a prefix that is
// not listed here is an open question. Keep in step with
// web/src/features/refine/blanks.ts.
var duringWorkPrefixes = []string{"ask during work", "実行中に確認"}

// FindBlanks returns the blanks in body, in body order, with the same labels
// the web UI shows (web/src/features/refine/blanks.ts). It scans the text
// instead of parsing Markdown: a fresh proposal has no Original text fold, so
// only code needs skipping (spec 4.2), which a line scan does without a
// Markdown dependency.
func FindBlanks(body string) []Blank {
	var blanks []Blank
	inFence := false
	offset := 0
	for _, line := range strings.SplitAfter(body, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
		} else if !inFence {
			blanks = appendLineBlanks(blanks, line, offset)
		}
		offset += len(line)
	}
	return blanks
}

func appendLineBlanks(blanks []Blank, line string, offset int) []Blank {
	for i := 0; i < len(line); {
		switch {
		case line[i] == '`':
			i = skipCodeSpan(line, i)
		case strings.HasPrefix(line[i:], "**["):
			innerStart := i + 3
			end := findClose(line, innerStart)
			if end < 0 {
				i += 3
				continue
			}
			if b, ok := labelOf(line, innerStart, end); ok {
				b.LabelStart += offset
				b.LabelEnd += offset
				blanks = append(blanks, b)
			}
			i = end + 3
		default:
			i++
		}
	}
	return blanks
}

// skipCodeSpan returns the index after the code span opening at i. A span
// closes at the next run of exactly as many backticks; without one the run is
// literal text.
func skipCodeSpan(line string, i int) int {
	n := runLen(line, i)
	for j := i + n; j < len(line); {
		if line[j] != '`' {
			j++
			continue
		}
		m := runLen(line, j)
		if m == n {
			return j + m
		}
		j += m
	}
	return i + n
}

func runLen(s string, i int) int {
	n := 0
	for i+n < len(s) && s[i+n] == '`' {
		n++
	}
	return n
}

// findClose returns the index of the "]**" that closes a blank whose inner
// text starts at from, skipping code spans, or -1.
func findClose(line string, from int) int {
	for j := from; j < len(line); {
		switch {
		case line[j] == '`':
			j = skipCodeSpan(line, j)
		case strings.HasPrefix(line[j:], "]**"):
			return j
		default:
			j++
		}
	}
	return -1
}

// labelOf cuts the label out of line[start:end]: the part after the first
// colon (ASCII or full-width) that comes before the first backtick, else all
// of it, trimmed. The prefix never contains code, so a colon inside a code
// span is content.
func labelOf(line string, start, end int) (Blank, bool) {
	inner := line[start:end]
	head := inner
	if tick := strings.IndexByte(inner, '`'); tick >= 0 {
		head = inner[:tick]
	}
	from := start
	duringWork := false
	if c := strings.IndexAny(head, ":："); c >= 0 {
		_, size := utf8.DecodeRuneInString(head[c:])
		from = start + c + size
		duringWork = slices.Contains(duringWorkPrefixes, strings.ToLower(strings.TrimSpace(head[:c])))
	}
	// One trim function on both sides keeps the offsets on rune boundaries
	// when the label is padded with Unicode spaces such as U+3000.
	label := strings.TrimRightFunc(strings.TrimLeftFunc(line[from:end], unicode.IsSpace), unicode.IsSpace)
	lead := len(line[from:end]) - len(strings.TrimLeftFunc(line[from:end], unicode.IsSpace))
	if label == "" {
		return Blank{}, false
	}
	return Blank{Label: label, LabelStart: from + lead, LabelEnd: from + lead + len(label), DuringWork: duringWork}, true
}

// ReplaceLabels returns body with the labels of blanks replaced. Keys of
// rewrites are 1-based indexes into blanks. A rewrite is dropped when it is
// empty after trimming, has a character that would break the marker ("]",
// "**" or a line break), or has an index outside blanks, or would leave the
// body with a different number of blanks or a different label for that blank.
func ReplaceLabels(body string, blanks []Blank, rewrites map[int]string) string {
	var idx []int
	clean := map[int]string{}
	for i, text := range rewrites {
		text = strings.TrimSpace(text)
		if i < 1 || i > len(blanks) || text == "" || strings.ContainsAny(text, "]\n\r") || strings.Contains(text, "**") {
			continue
		}
		idx = append(idx, i)
		clean[i] = text
	}
	// Last to first so earlier offsets stay valid. Each splice is checked by
	// scanning the result again: a backtick can open a code span that swallows
	// the closing "]**", and a colon in a prefix-less blank moves the label
	// start. Such a rewrite would make an open question vanish or change.
	sort.Sort(sort.Reverse(sort.IntSlice(idx)))
	for _, i := range idx {
		b := blanks[i-1]
		next := body[:b.LabelStart] + clean[i] + body[b.LabelEnd:]
		got := FindBlanks(next)
		if len(got) != len(blanks) || got[i-1].Label != clean[i] {
			continue
		}
		body = next
	}
	return body
}
