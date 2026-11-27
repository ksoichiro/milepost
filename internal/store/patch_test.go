package store

import (
	"errors"
	"testing"
)

func TestPatch(t *testing.T) {
	v := 1
	patch(&v, nil)
	if v != 1 {
		t.Fatalf("nil input changed the value to %d", v)
	}
	n := 2
	patch(&v, &n)
	if v != 2 {
		t.Fatalf("value = %d, want 2", v)
	}
}

func TestPatchNormalized(t *testing.T) {
	upper := func(s string) (string, error) { return s + "!", nil }
	fail := func(string) (string, error) { return "", ErrInvalid }

	v := "keep"
	if err := patchNormalized(&v, nil, fail); err != nil || v != "keep" {
		t.Fatalf("nil input: v = %q, err = %v", v, err)
	}
	in := "new"
	if err := patchNormalized(&v, &in, upper); err != nil || v != "new!" {
		t.Fatalf("normalized: v = %q, err = %v", v, err)
	}
	if err := patchNormalized(&v, &in, fail); !errors.Is(err, ErrInvalid) || v != "new!" {
		t.Fatalf("failing normalizer: v = %q, err = %v", v, err)
	}
}
