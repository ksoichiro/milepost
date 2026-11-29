package rank

import "testing"

// FuzzBetween checks the package invariant for arbitrary bounds: when both
// bounds are valid and ordered, the result is valid and strictly between them,
// and it can be used as a bound again.
func FuzzBetween(f *testing.F) {
	for _, s := range [][2]string{
		{"", ""}, {"", "a0"}, {"a0", ""}, {"a0", "a1"}, {"a0", "a0V"},
		{"Zz", "a0"}, {"a0", "b00"}, {"az", "b00"}, {"Zz", "a1"},
		{"A00000000000000000000000000V", "A00000000000000000000000001"},
		{"a1", "a0"}, {"a0", "a0"}, {"a00", "a1"}, {"!", "~"},
	} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, prev, next string) {
		k, err := Between(prev, next)
		if err != nil {
			// Invalid or unordered bounds are rejected by design.
			if validBound(prev) && validBound(next) && (prev == "" || next == "" || prev < next) {
				t.Fatalf("Between(%q, %q) failed on valid ordered bounds: %v", prev, next, err)
			}
			return
		}
		if validate(k) != nil {
			t.Fatalf("Between(%q, %q) = %q, which is not a valid key", prev, next, k)
		}
		if prev != "" && Compare(prev, k) >= 0 {
			t.Fatalf("Between(%q, %q) = %q, not after prev", prev, next, k)
		}
		if next != "" && Compare(k, next) >= 0 {
			t.Fatalf("Between(%q, %q) = %q, not before next", prev, next, k)
		}
		// The new key must keep working as a bound on both sides.
		if _, err := Between(prev, k); prev != "" && err != nil {
			t.Fatalf("Between(%q, %q): %v", prev, k, err)
		}
		if _, err := Between(k, next); next != "" && err != nil {
			t.Fatalf("Between(%q, %q): %v", k, next, err)
		}
	})
}

func validBound(k string) bool { return k == "" || validate(k) == nil }
