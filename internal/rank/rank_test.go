package rank

import "testing"

func mustBetween(t *testing.T, prev, next string) string {
	t.Helper()
	k, err := Between(prev, next)
	if err != nil {
		t.Fatalf("Between(%q, %q): %v", prev, next, err)
	}
	if prev != "" && Compare(prev, k) >= 0 {
		t.Fatalf("Between(%q, %q) = %q, not after prev", prev, next, k)
	}
	if next != "" && Compare(k, next) >= 0 {
		t.Fatalf("Between(%q, %q) = %q, not before next", prev, next, k)
	}
	return k
}

func TestBetweenOrders(t *testing.T) {
	// Front inserts.
	keys := []string{Initial()}
	for i := 0; i < 200; i++ {
		keys = append(keys, mustBetween(t, "", keys[len(keys)-1]))
	}
	// Back inserts.
	last := Initial()
	for i := 0; i < 200; i++ {
		last = mustBetween(t, last, "")
		keys = append(keys, last)
	}
	// Repeated inserts between two neighbours, both converging towards each side.
	lo, hi := mustBetween(t, "", Initial()), Initial()
	for i := 0; i < 200; i++ {
		k := mustBetween(t, lo, hi)
		keys = append(keys, k)
		if i%2 == 0 {
			lo = k
		} else {
			hi = k
		}
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			t.Fatalf("duplicate key %q", k)
		}
		seen[k] = true
	}
}

func TestBetweenErrors(t *testing.T) {
	if _, err := Between("a0", "a0"); err == nil {
		t.Error("Between(a0, a0) should fail")
	}
	if _, err := Between("a1", "a0"); err == nil {
		t.Error("Between(a1, a0) should fail")
	}
}

func TestInitial(t *testing.T) {
	if Initial() == "" {
		t.Fatal("Initial is empty")
	}
	if _, err := Between("", Initial()); err != nil {
		t.Error(err)
	}
	if _, err := Between(Initial(), ""); err != nil {
		t.Error(err)
	}
	if k, err := Between("", ""); err != nil || k != Initial() {
		t.Errorf("Between(\"\", \"\") = %q, %v", k, err)
	}
}
