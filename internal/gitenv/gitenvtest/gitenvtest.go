// Package gitenvtest helps tests check that git commands get the base
// environment of package gitenv: a fake signing program that only that
// environment's PATH finds, as gpg under launchd.
package gitenvtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/gitenv"
)

// GPGProgram is the name of the fake gpg. It is unique so the real gpg on a
// developer's PATH is never found by mistake.
const GPGProgram = "milepost-test-gpg"

// fakeGPG prints the status line git looks for and a dummy signature.
const fakeGPG = `#!/bin/sh
cat >/dev/null
printf '\n[GNUPG:] SIG_CREATED D 1 8 00 0 TEST\n' >&2
printf -- '-----BEGIN PGP SIGNATURE-----\n\nfake\n-----END PGP SIGNATURE-----\n'
`

// SigningConfig is git config that signs every commit with the fake gpg.
var SigningConfig = [][2]string{
	{"commit.gpgsign", "true"},
	{"gpg.program", GPGProgram},
	{"user.signingkey", "TEST"},
}

// WriteGlobalConfig writes SigningConfig to a file to use as
// GIT_CONFIG_GLOBAL and returns its path.
func WriteGlobalConfig(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "gitconfig")
	cfg := "[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = " + GPGProgram + "\n[user]\n\tsigningkey = TEST\n"
	if err := os.WriteFile(p, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// UseLoginPath sets the gitenv base to the process environment with a
// directory holding the fake gpg in front of PATH, as the login shell's PATH
// holds the owner's gpg, and restores the default at cleanup. The test must
// not be parallel: the base is process-wide.
func UseLoginPath(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, GPGProgram), []byte(fakeGPG), 0o755); err != nil {
		t.Fatal(err)
	}
	env := os.Environ()
	found := false
	for i, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			env[i] = "PATH=" + dir + string(os.PathListSeparator) + v
			found = true
		}
	}
	if !found {
		env = append(env, "PATH="+dir)
	}
	gitenv.Set(env)
	t.Cleanup(func() { gitenv.Set(nil) })
}
