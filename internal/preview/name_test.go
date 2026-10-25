package preview

import "testing"

func TestName(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "/x/wrathful-seal", want: "wrathful-seal"},
		{in: "/x/Fuda", want: "fuda"},
		{in: "/x/feat_DnD.v2", want: "feat-dnd-v2"},
		{in: "/x/--a--", want: "a"},
		{in: "/x/___", wantErr: true},
		{in: "/x/api", wantErr: true},
		{in: "/x/MCP", wantErr: true},
	}
	for _, tt := range tests {
		got, err := Name(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Errorf("Name(%q) = %q, want error", tt.in, got)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("Name(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
}
