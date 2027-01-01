package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/updater/release"
)

// keepCommits is how many builds stay, besides those of generations. A release
// holds at most 1000 files, and each build has four.
const keepCommits = 150

// store is the release on GitHub.
type store interface {
	// list returns the names of the complete files.
	list(ctx context.Context) ([]string, error)
	get(ctx context.Context, name string) ([]byte, error)
	// put adds a file and replaces one of the same name.
	put(ctx context.Context, name string, content []byte) error
	remove(ctx context.Context, name string) error
}

// build is what one run publishes.
type build struct {
	manifest release.Manifest // without Files and BuiltAt
	binaries map[string][]byte
}

type publisher struct {
	store   store
	private []ed25519.PrivateKey
	public  []ed25519.PublicKey
	now     func() time.Time
	log     io.Writer
}

// publish adds the build, moves `latest` to it unless a newer one is there, and
// removes old builds. history is the first-parent history, newest first.
func (p publisher) publish(ctx context.Context, b build, history []string) error {
	raw, sig, err := p.add(ctx, b)
	if err != nil {
		return err
	}
	if err := p.moveLatest(ctx, b.manifest.Sequence, raw, sig); err != nil {
		return err
	}
	return p.prune(ctx, history, b.manifest.Protocol)
}

// add uploads the files of the commit and returns its manifest and signature.
// A build that is complete stays as it is: a run that is started again would
// otherwise replace files while a machine downloads them.
func (p publisher) add(ctx context.Context, b build) (raw, sig []byte, err error) {
	commit := b.manifest.Commit
	names, err := p.store.list(ctx)
	if err != nil {
		return nil, nil, err
	}
	if raw, sig, ok := p.published(ctx, names, commit); ok {
		p.logf("%s is published already", commit)
		return raw, sig, nil
	}

	m := b.manifest
	m.Format = release.Format
	m.BuiltAt = p.now().UTC().Format(time.RFC3339)
	m.Files = map[string]release.File{}
	packed := map[string][]byte{}
	for _, platform := range release.Platforms {
		binary, ok := b.binaries[platform]
		if !ok {
			return nil, nil, fmt.Errorf("no binary for %s", platform)
		}
		gz, err := pack(binary)
		if err != nil {
			return nil, nil, err
		}
		sum := sha256.Sum256(gz)
		name := release.BinaryName(commit, platform)
		packed[name] = gz
		m.Files[platform] = release.File{Name: name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(gz))}
	}
	if raw, err = json.Marshal(m); err != nil {
		return nil, nil, err
	}
	sig = release.Sign(raw, p.private...)
	// Every signing key must be one the source knows. Otherwise each machine
	// would refuse the build, and nobody would see it here.
	for _, k := range p.private {
		if _, err := release.OpenCommit(raw, release.Sign(raw, k), p.public, commit); err != nil {
			return nil, nil, fmt.Errorf("a signing key has no match in internal/updater/release/keys.go: %w", err)
		}
	}

	// The manifest goes last, so that it is there only when the rest is.
	for _, platform := range release.Platforms {
		name := release.BinaryName(commit, platform)
		if err := p.put(ctx, name, packed[name]); err != nil {
			return nil, nil, err
		}
	}
	if err := p.put(ctx, release.SignatureName(commit), sig); err != nil {
		return nil, nil, err
	}
	return raw, sig, p.put(ctx, release.ManifestName(commit), raw)
}

// published returns the manifest of a commit whose files are all there.
func (p publisher) published(ctx context.Context, names []string, commit string) (raw, sig []byte, ok bool) {
	want := []string{release.ManifestName(commit), release.SignatureName(commit)}
	for _, platform := range release.Platforms {
		want = append(want, release.BinaryName(commit, platform))
	}
	for _, n := range want {
		if !slices.Contains(names, n) {
			return nil, nil, false
		}
	}
	raw, sig, err := p.manifest(ctx, commit)
	if err != nil {
		return nil, nil, false
	}
	_, err = release.OpenCommit(raw, sig, p.public, commit)
	return raw, sig, err == nil
}

func (p publisher) manifest(ctx context.Context, commit string) (raw, sig []byte, err error) {
	if raw, err = p.store.get(ctx, release.ManifestName(commit)); err != nil {
		return nil, nil, err
	}
	sig, err = p.store.get(ctx, release.SignatureName(commit))
	return raw, sig, err
}

// moveLatest replaces the copy of the newest manifest, but never with an older
// one: runs can end in another order than their commits. A copy that does not
// verify counts as absent, or a broken one would stay for good.
func (p publisher) moveLatest(ctx context.Context, sequence int, raw, sig []byte) error {
	names, err := p.store.list(ctx)
	if err != nil {
		return err
	}
	if slices.Contains(names, release.ManifestName(release.Latest)) && slices.Contains(names, release.SignatureName(release.Latest)) {
		oldRaw, oldSig, err := p.manifest(ctx, release.Latest)
		if err != nil {
			return err
		}
		if old, err := release.Open(oldRaw, oldSig, p.public); err == nil && old.Sequence >= sequence {
			p.logf("latest stays at %s (sequence %d)", old.Commit, old.Sequence)
			return nil
		}
	}
	if err := p.put(ctx, release.ManifestName(release.Latest), raw); err != nil {
		return err
	}
	return p.put(ctx, release.SignatureName(release.Latest), sig)
}

var commitFile = regexp.MustCompile(`^([0-9a-f]{40})[.-]`)

// prune removes the builds that are older than the newest keepCommits. A commit
// outside the history is newer than this run, or nothing this tool knows, and
// stays. So do the builds that the skew job needs, whatever their age.
func (p publisher) prune(ctx context.Context, history []string, protocol int) error {
	names, err := p.store.list(ctx)
	if err != nil {
		return err
	}
	files := map[string][]string{}
	for _, n := range names {
		if m := commitFile.FindStringSubmatch(n); m != nil {
			files[m[1]] = append(files[m[1]], n)
		}
	}
	var old []string
	kept := 0
	for _, commit := range history {
		if len(files[commit]) == 0 {
			continue
		}
		if kept < keepCommits {
			kept++
			continue
		}
		old = append(old, commit)
	}
	if len(old) == 0 {
		return nil
	}
	previous, first, err := p.generations(ctx, withManifest(names, history), protocol)
	if err != nil {
		return err
	}
	for _, commit := range old {
		if previous != nil && previous.Commit == commit || first != nil && first.Commit == commit {
			continue
		}
		// The signature and the manifest go first, so that a build that is half
		// gone does not look complete.
		slices.Sort(files[commit])
		slices.Reverse(files[commit])
		for _, n := range files[commit] {
			p.logf("remove %s", n)
			if err := p.store.remove(ctx, n); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p publisher) put(ctx context.Context, name string, content []byte) error {
	p.logf("upload %s (%d bytes)", name, len(content))
	return p.store.put(ctx, name, content)
}

func (p publisher) logf(format string, args ...any) {
	_, _ = fmt.Fprintf(p.log, format+"\n", args...)
}

func pack(binary []byte) ([]byte, error) {
	var b bytes.Buffer
	w, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(binary); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// describe reads the binaries and what the checkout and the Linux binary say
// about them.
func describe(ctx context.Context, dir string) (build, []string, error) {
	b := build{binaries: map[string][]byte{}}
	for _, platform := range release.Platforms {
		content, err := os.ReadFile(filepath.Join(dir, "milepost-"+platform))
		if err != nil {
			return b, nil, err
		}
		b.binaries[platform] = content
	}
	history, err := firstParents(ctx)
	if err != nil {
		return b, nil, err
	}
	message, err := output(ctx, "git", "log", "-1", "--format=%B")
	if err != nil {
		return b, nil, err
	}

	// An artifact loses the executable bit on its way between two jobs.
	linux := filepath.Join(dir, "milepost-"+release.Platforms[0])
	if err := os.Chmod(linux, 0o755); err != nil {
		return b, nil, err
	}
	if linux, err = filepath.Abs(linux); err != nil {
		return b, nil, err
	}
	out, err := output(ctx, linux, "version", "--json")
	if err != nil {
		return b, nil, err
	}
	b.manifest, err = manifestFor([]byte(out), history, message)
	return b, history, err
}

// manifestFor checks that the binary is a clean build of the newest commit of
// the history and fills in the manifest.
func manifestFor(versionJSON []byte, history []string, message string) (release.Manifest, error) {
	var info struct {
		Version  string
		Commit   string
		Clean    bool
		Protocol int
	}
	if err := json.Unmarshal(versionJSON, &info); err != nil {
		return release.Manifest{}, fmt.Errorf("read the version of the binary: %w", err)
	}
	if len(history) == 0 || info.Commit != history[0] {
		return release.Manifest{}, fmt.Errorf("the binary is of commit %q, not of the checkout", info.Commit)
	}
	if !info.Clean {
		return release.Manifest{}, errors.New("the binary was built with local changes")
	}
	return release.Manifest{
		Commit: info.Commit, Sequence: len(history), Version: info.Version,
		Subject: subject(message), Protocol: info.Protocol,
	}, nil
}

// subject is the title of a change. GitHub puts the title of a pull request
// below "Merge pull request #1 from ...", which says nothing about the change.
func subject(message string) string {
	first, rest, _ := strings.Cut(strings.TrimSpace(message), "\n")
	if strings.HasPrefix(first, "Merge pull request #") {
		if title, _, _ := strings.Cut(strings.TrimSpace(rest), "\n"); title != "" {
			return title
		}
	}
	return first
}

func output(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", filepath.Base(name), strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// ghStore is the release, through the gh CLI, which every GitHub runner has.
type ghStore struct {
	repo string
	id   string
	ids  map[string]string
}

func (s *ghStore) find(ctx context.Context) error {
	id, err := output(ctx, "gh", "api", "repos/"+s.repo+"/releases/tags/"+release.Tag, "--jq", ".id")
	if err == nil {
		_, err = strconv.ParseInt(id, 10, 64)
	}
	s.id = id
	return err
}

// open finds the release, or creates it on the first run.
func (s *ghStore) open(ctx context.Context) error {
	if s.find(ctx) == nil {
		return nil
	}
	// When the release was there and only the request failed, this fails too.
	if _, err := output(ctx, "gh", "release", "create", release.Tag, "--repo", s.repo, "--prerelease", "--latest=false",
		"--title", "Builds of main",
		"--notes", "Signed builds of main, for the update of a milepost server and its runners. Not a version to install by hand."); err != nil {
		return err
	}
	return s.find(ctx)
}

func (s *ghStore) list(ctx context.Context) ([]string, error) {
	// An upload that broke off leaves a file in another state.
	out, err := output(ctx, "gh", "api", "--paginate", "repos/"+s.repo+"/releases/"+s.id+"/assets?per_page=100",
		"--jq", `.[] | select(.state == "uploaded") | "\(.id) \(.name)"`)
	if err != nil {
		return nil, err
	}
	s.ids = map[string]string{}
	var names []string
	for line := range strings.Lines(out) {
		id, name, _ := strings.Cut(strings.TrimSpace(line), " ")
		s.ids[name] = id
		names = append(names, name)
	}
	return names, nil
}

func (s *ghStore) asset(name string) (string, error) {
	id, ok := s.ids[name]
	if !ok {
		return "", fmt.Errorf("%s is not in the release", name)
	}
	return "repos/" + s.repo + "/releases/assets/" + id, nil
}

func (s *ghStore) get(ctx context.Context, name string) ([]byte, error) {
	path, err := s.asset(name)
	if err != nil {
		return nil, err
	}
	// Not through output: a signature covers every byte, so nothing is trimmed.
	cmd := exec.CommandContext(ctx, "gh", "api", "-H", "Accept: application/octet-stream", path)
	cmd.Stderr = os.Stderr
	return cmd.Output()
}

func (s *ghStore) put(ctx context.Context, name string, content []byte) error {
	dir, err := os.MkdirTemp("", "milepost-publish-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return err
	}
	_, err = output(ctx, "gh", "release", "upload", release.Tag, path, "--clobber", "--repo", s.repo)
	return err
}

func (s *ghStore) remove(ctx context.Context, name string) error {
	path, err := s.asset(name)
	if err != nil {
		return err
	}
	_, err = output(ctx, "gh", "api", "-X", "DELETE", path)
	return err
}
