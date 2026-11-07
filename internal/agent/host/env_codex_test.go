package host

import (
	"slices"
	"testing"
)

func TestCodexEnvDropsOpenAICredentialsAndNamesCodex(t *testing.T) {
	got := CodexEnv([]string{"PATH=/bin", "OPENAI_API_KEY=k", "CODEX_API_KEY=k", "OPENAI_BASE_URL=u", "FUDA_ACTOR=claude-code", "FUDA_AGENT_ID=s"})
	want := []string{"PATH=/bin", "FUDA_AGENT_ID=s", "FUDA_ACTOR=codex"}
	if !slices.Equal(got, want) {
		t.Errorf("env = %v, want %v", got, want)
	}
}

func TestCodexPnpmStoreUsesPnpmHome(t *testing.T) {
	env, args := CodexPnpmStore([]string{"HOME=/Users/o", "PNPM_HOME=/opt/pnpm", "PATH=/bin"}, "darwin")
	wantEnv := []string{"HOME=/Users/o", "PNPM_HOME=/opt/pnpm", "PATH=/bin", "pnpm_config_store_dir=/opt/pnpm/store"}
	if !slices.Equal(env, wantEnv) {
		t.Errorf("env = %v, want %v", env, wantEnv)
	}
	wantArgs := []string{"-c", `sandbox_workspace_write.writable_roots=["/opt/pnpm/store"]`}
	if !slices.Equal(args, wantArgs) {
		t.Errorf("args = %q, want %q", args, wantArgs)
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
		env, args := CodexPnpmStore(tc.env, tc.goos)
		if got := env[len(env)-1]; got != "pnpm_config_store_dir="+tc.want {
			t.Errorf("%s %v: last env = %q, want store %s", tc.goos, tc.env, got, tc.want)
		}
		if len(args) != 2 || args[1] != `sandbox_workspace_write.writable_roots=["`+tc.want+`"]` {
			t.Errorf("%s %v: args = %q", tc.goos, tc.env, args)
		}
	}
}

func TestCodexPnpmStoreKeepsOwnersStoreDir(t *testing.T) {
	in := []string{"HOME=/Users/o", "pnpm_config_store_dir=/Volumes/x/store"}
	env, args := CodexPnpmStore(in, "darwin")
	if !slices.Equal(env, in) {
		t.Errorf("env = %v, want %v unchanged", env, in)
	}
	if len(args) != 2 || args[1] != `sandbox_workspace_write.writable_roots=["/Volumes/x/store"]` {
		t.Errorf("args = %q", args)
	}
}

func TestCodexPnpmStoreWithoutHomeDoesNothing(t *testing.T) {
	in := []string{"PATH=/bin"}
	env, args := CodexPnpmStore(in, "darwin")
	if !slices.Equal(env, in) || args != nil {
		t.Errorf("env = %v, args = %q, want env unchanged and no args", env, args)
	}
}
