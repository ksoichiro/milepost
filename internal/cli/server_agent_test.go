package cli

import (
	"testing"

	"github.com/ksoichiro/fuda/internal/config"
)

func TestHostServerURL(t *testing.T) {
	for _, tc := range []struct{ listen, base, want string }{
		{"127.0.0.1:3832", "/", "http://127.0.0.1:3832"},
		{"0.0.0.0:3832", "/", "http://127.0.0.1:3832"},
		{":3832", "/", "http://127.0.0.1:3832"},
		{"127.0.0.1:4000", "/pv/x/", "http://127.0.0.1:4000/pv/x"},
	} {
		got := hostServerURL(config.Config{Listen: tc.listen, BasePath: tc.base})
		if got != tc.want {
			t.Errorf("hostServerURL(%q, %q) = %q, want %q", tc.listen, tc.base, got, tc.want)
		}
	}
}
