package query

import (
	"errors"
	"testing"
)

// FuzzParse checks that Parse never panics and returns either a filter or a
// *ParseError, whatever a person or an agent types.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		``,
		`project:MOD status:"In Progress" -category:done type:Feature priority:P1 milestone:"0.3" parent:MOD-12 open:true`,
		`portal lighting MOD-42 mod-7 "exact phrase"`,
		`open:false status:a status:b -status:c`,
		`open:all open:false`,
		`-open:all`,
		`pr:33 -pr:#33 branch:feature/x`,
		`#33 https://github.com/o/r/pull/33 docs-x 33`,
		`label:bug -label:"needs design" label:ui`,
		`status:"unterminated`,
		`unknown:key`,
		`:`, `-`, `"`, `""`, `a:`, `-:x`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		_, err := Parse(in)
		if err != nil {
			var pe *ParseError
			if !errors.As(err, &pe) {
				t.Fatalf("Parse(%q) err = %T %v, want *ParseError", in, err, err)
			}
		}
	})
}
