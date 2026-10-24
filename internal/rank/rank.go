// Package rank generates fractional-index ordering keys.
//
// Keys follow the fractional-indexing scheme (https://github.com/rocicorp/fractional-indexing)
// with base62 digits (0-9A-Za-z). A key is an integer part, whose first
// character encodes its length, followed by fractional digits. Keys compare
// bytewise, so ordering needs no collation.
//
// Invariant: Between(prev, next) returns a key k with prev < k < next
// (an empty bound means open end). It never needs to touch other keys, so no
// rebalancing is required. Between fails if prev >= next.
package rank

import (
	"errors"
	"fmt"
	"strings"
)

const (
	digits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	zero   = '0'
	// smallestInteger is the lowest valid integer part and is never a valid key.
	smallestInteger = "A00000000000000000000000000"
)

// Initial returns the key for the first item in an empty list.
func Initial() string { return "a0" }

// Compare compares two keys bytewise and returns -1, 0 or 1.
func Compare(a, b string) int { return strings.Compare(a, b) }

// Between returns a key strictly between prev and next. An empty string means
// an open end, so Between("", "") returns Initial().
func Between(prev, next string) (string, error) {
	if prev != "" {
		if err := validate(prev); err != nil {
			return "", err
		}
	}
	if next != "" {
		if err := validate(next); err != nil {
			return "", err
		}
	}
	if prev != "" && next != "" && prev >= next {
		return "", fmt.Errorf("rank: prev %q must be less than next %q", prev, next)
	}

	switch {
	case prev == "" && next == "":
		return Initial(), nil
	case prev == "":
		ib := integerPart(next)
		fb := next[len(ib):]
		if ib == smallestInteger {
			return ib + midpoint("", fb), nil
		}
		if ib < next {
			return ib, nil
		}
		d, ok := decrement(ib)
		if !ok {
			return "", errors.New("rank: cannot decrement past the smallest key")
		}
		return d, nil
	case next == "":
		ia := integerPart(prev)
		fa := prev[len(ia):]
		if i, ok := increment(ia); ok {
			return i, nil
		}
		return ia + midpoint(fa, ""), nil
	}

	ia := integerPart(prev)
	fa := prev[len(ia):]
	ib := integerPart(next)
	fb := next[len(ib):]
	if ia == ib {
		return ia + midpoint(fa, fb), nil
	}
	if i, ok := increment(ia); ok && i < next {
		return i, nil
	}
	return ia + midpoint(fa, ""), nil
}

// midpoint returns a fractional string strictly between a and b. b == ""
// means no upper bound. a must be lower than b and neither may end in zero.
func midpoint(a, b string) string {
	if b != "" {
		n := 0
		for n < len(b) && charAt(a, n) == b[n] {
			n++
		}
		if n > 0 {
			return b[:n] + midpoint(sliceFrom(a, n), b[n:])
		}
	}
	digitA := 0
	if a != "" {
		digitA = strings.IndexByte(digits, a[0])
	}
	digitB := len(digits)
	if b != "" {
		digitB = strings.IndexByte(digits, b[0])
	}
	if digitB-digitA > 1 {
		// Round half up, matching the reference implementation.
		return string(digits[(digitA+digitB+1)/2])
	}
	if len(b) > 1 {
		return b[:1]
	}
	return string(digits[digitA]) + midpoint(sliceFrom(a, 1), "")
}

func charAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return zero
}

func sliceFrom(s string, n int) string {
	if n >= len(s) {
		return ""
	}
	return s[n:]
}

func integerLength(head byte) int {
	switch {
	case head >= 'a' && head <= 'z':
		return int(head-'a') + 2
	case head >= 'A' && head <= 'Z':
		return int('Z'-head) + 2
	}
	return 0
}

func integerPart(key string) string {
	return key[:integerLength(key[0])]
}

func validate(key string) error {
	if key == "" {
		return errors.New("rank: empty key")
	}
	n := integerLength(key[0])
	if n == 0 || n > len(key) {
		return fmt.Errorf("rank: invalid key %q", key)
	}
	if key[:n] == smallestInteger {
		return fmt.Errorf("rank: invalid key %q", key)
	}
	for i := 0; i < len(key); i++ {
		if strings.IndexByte(digits, key[i]) < 0 {
			return fmt.Errorf("rank: invalid key %q", key)
		}
	}
	if key[len(key)-1] == zero && len(key) > n {
		return fmt.Errorf("rank: invalid key %q", key)
	}
	return nil
}

// increment returns the next integer part, or false if x is the largest.
func increment(x string) (string, bool) {
	head, digs := x[0], []byte(x[1:])
	carry := true
	for i := len(digs) - 1; carry && i >= 0; i-- {
		d := strings.IndexByte(digits, digs[i]) + 1
		if d == len(digits) {
			digs[i] = zero
		} else {
			digs[i] = digits[d]
			carry = false
		}
	}
	if carry {
		if head == 'Z' {
			return "a" + string(zero), true
		}
		if head == 'z' {
			return "", false
		}
		h := head + 1
		if h > 'a' {
			digs = append(digs, zero)
		} else {
			digs = digs[:len(digs)-1]
		}
		return string(h) + string(digs), true
	}
	return string(head) + string(digs), true
}

// decrement returns the previous integer part, or false if x is the smallest.
func decrement(x string) (string, bool) {
	head, digs := x[0], []byte(x[1:])
	borrow := true
	for i := len(digs) - 1; borrow && i >= 0; i-- {
		d := strings.IndexByte(digits, digs[i]) - 1
		if d == -1 {
			digs[i] = digits[len(digits)-1]
		} else {
			digs[i] = digits[d]
			borrow = false
		}
	}
	if borrow {
		if head == 'a' {
			return "Z" + string(digits[len(digits)-1]), true
		}
		if head == 'A' {
			return "", false
		}
		h := head - 1
		if h < 'Z' {
			digs = append(digs, digits[len(digits)-1])
		} else {
			digs = digs[:len(digs)-1]
		}
		return string(h) + string(digs), true
	}
	return string(head) + string(digs), true
}
