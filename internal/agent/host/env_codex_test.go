package host

import (
	"slices"
	"testing"
)

func TestCodexEnvDropsOpenAICredentialsAndNamesCodex(t *testing.T) {
	got := CodexEnv([]string{"PATH=/bin", "OPENAI_API_KEY=k", "CODEX_API_KEY=k", "OPENAI_BASE_URL=u", "MILEPOST_ACTOR=claude-code", "MILEPOST_AGENT_ID=s"})
	want := []string{"PATH=/bin", "MILEPOST_AGENT_ID=s", "MILEPOST_ACTOR=codex"}
	if !slices.Equal(got, want) {
		t.Errorf("env = %v, want %v", got, want)
	}
}

func TestCodexPnpmStoreUsesPnpmHome(t *testing.T) {
	env, store := CodexPnpmStore([]string{"HOME=/Users/o", "PNPM_HOME=/opt/pnpm", "PATH=/bin"}, "darwin")
	wantEnv := []string{"HOME=/Users/o", "PNPM_HOME=/opt/pnpm", "PATH=/bin", "pnpm_config_store_dir=/opt/pnpm/store"}
	if !slices.Equal(env, wantEnv) {
		t.Errorf("env = %v, want %v", env, wantEnv)
	}
	if store != "/opt/pnpm/store" {
		t.Errorf("store = %q", store)
	}
}

func TestCodexPnpmStoreDefaultsPerOS(t *testing.T) {
	for _, tc := range []struct {
		goos string
		env  []string
		want string
	}{
		{"darwin", []string{"HOME=/Users/o"}, "/Users/o/Library/pnpm/store"},
		{"linux", []string{"HOME=/home/o"}, "/home/o/.local/share/pnpm/store"},
		{"linux", []string{"HOME=/home/o", "XDG_DATA_HOME=/data"}, "/data/pnpm/store"},
	} {
		env, store := CodexPnpmStore(tc.env, tc.goos)
		if got := env[len(env)-1]; got != "pnpm_config_store_dir="+tc.want {
			t.Errorf("%s %v: last env = %q, want store %s", tc.goos, tc.env, got, tc.want)
		}
		if store != tc.want {
			t.Errorf("%s %v: store = %q", tc.goos, tc.env, store)
		}
	}
}

func TestCodexPnpmStoreKeepsOwnersStoreDir(t *testing.T) {
	in := []string{"HOME=/Users/o", "pnpm_config_store_dir=/Volumes/x/store"}
	env, store := CodexPnpmStore(in, "darwin")
	if !slices.Equal(env, in) {
		t.Errorf("env = %v, want %v unchanged", env, in)
	}
	if store != "/Volumes/x/store" {
		t.Errorf("store = %q", store)
	}
}

func TestCodexPnpmStoreWithoutHomeDoesNothing(t *testing.T) {
	in := []string{"PATH=/bin"}
	env, store := CodexPnpmStore(in, "darwin")
	if !slices.Equal(env, in) || store != "" {
		t.Errorf("env = %v, store = %q, want env unchanged and no store", env, store)
	}
}

func TestCodexGoCaches(t *testing.T) {
	for _, tc := range []struct {
		name string
		goos string
		env  []string
		want []string
	}{
		{"darwin defaults", "darwin", []string{"HOME=/Users/o"}, []string{"/Users/o/Library/Caches/go-build", "/Users/o/go/pkg/mod"}},
		{"linux defaults", "linux", []string{"HOME=/home/o"}, []string{"/home/o/.cache/go-build", "/home/o/go/pkg/mod"}},
		{"linux xdg", "linux", []string{"HOME=/home/o", "XDG_CACHE_HOME=/c"}, []string{"/c/go-build", "/home/o/go/pkg/mod"}},
		{"explicit", "darwin", []string{"HOME=/Users/o", "GOCACHE=/x/b", "GOMODCACHE=/x/m"}, []string{"/x/b", "/x/m"}},
		{"gopath", "darwin", []string{"HOME=/Users/o", "GOPATH=/g1:/g2"}, []string{"/Users/o/Library/Caches/go-build", "/g1/pkg/mod"}},
		{"no home", "darwin", []string{"PATH=/bin"}, nil},
	} {
		if got := CodexGoCaches(tc.env, tc.goos); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCodexWritableRootsIsOneOverride(t *testing.T) {
	got := CodexWritableRoots("/a", "", "/b")
	want := []string{"-c", `sandbox_workspace_write.writable_roots=["/a","/b"]`}
	if !slices.Equal(got, want) {
		t.Errorf("args = %q, want %q", got, want)
	}
	if CodexWritableRoots("") != nil {
		t.Error("want nil without roots")
	}
}
