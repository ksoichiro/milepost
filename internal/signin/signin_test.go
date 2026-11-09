package signin

import "testing"

func TestFailure(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"Failed to authenticate: this login reached its time limit and cannot be renewed. Run claude auth login to sign in again, or use claude setup-token", true},
		{"Not logged in · Please run /login", true},
		{"unexpected status 401 Unauthorized: Missing bearer or basic authentication in header", true},
		{"Claude usage limit reached|resets at 3pm (Asia/Tokyo)", false},
		{"Credit balance is too low", false},
		{"", false},
	} {
		if got := Failure(tc.text); got != tc.want {
			t.Errorf("Failure(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}
