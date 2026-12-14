// Package markdown renders a milepost snapshot as a tree of Markdown files with
// YAML front matter. It is pure: no I/O, so the CLI decides where files go.
package markdown

import (
	"fmt"
	"strconv"
	"strings"
)

// kv is one front matter entry. value is a string, *string, []string or nil.
type kv struct {
	key   string
	value any
}

// quoteYAML returns s as a YAML double-quoted scalar. Go's escapes (\", \\,
// \n, \xNN, \uNNNN) are all valid in YAML double-quoted strings, and quoting
// every string avoids YAML's implicit typing (a title of "yes" or "1e3").
func quoteYAML(s string) string { return strconv.Quote(s) }

// frontMatter emits the pairs in the given order between "---" fences. Order
// is the caller's, so files diff cleanly between exports. A value of an
// unsupported type is a programming mistake and returns an error rather than
// being written as null.
func frontMatter(pairs []kv) (string, error) {
	var b strings.Builder
	b.WriteString("---\n")
	for _, pair := range pairs {
		b.WriteString(pair.key)
		b.WriteString(": ")
		switch v := pair.value.(type) {
		case nil:
			b.WriteString("null")
		case string:
			b.WriteString(quoteYAML(v))
		case *string:
			if v == nil {
				b.WriteString("null")
			} else {
				b.WriteString(quoteYAML(*v))
			}
		case []string:
			b.WriteString("[")
			for i, s := range v {
				if i > 0 {
					b.WriteString(", ")
				}
				b.WriteString(quoteYAML(s))
			}
			b.WriteString("]")
		default:
			return "", fmt.Errorf("front matter %q: unsupported value type %T", pair.key, pair.value)
		}
		b.WriteString("\n")
	}
	b.WriteString("---\n")
	return b.String(), nil
}
