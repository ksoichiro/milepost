// Command publish signs the binaries that CI built from main and puts them into
// the GitHub release `builds`, where servers and runners fetch them. See
// deploy/README.md, "Signed builds".
//
//	publish run -dir bin          sign and publish (the publish job)
//	publish key                   print a new signing key (once, by the owner)
//	publish check [-out DIR] [COMMIT]   download a build and verify it
//	publish skew -server BIN -out DIR   download the builds that the skew job runs
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/ksoichiro/milepost/internal/updater/release"
)

const defaultRepo = "ksoichiro/milepost"

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "publish:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: publish run|key|check|skew")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	repo := fs.String("repo", defaultRepo, "GitHub repository")
	base := func() string { return "https://github.com/" + *repo + "/releases/download/" + release.Tag + "/" }
	switch args[0] {
	case "run":
		dir := fs.String("dir", "bin", "directory with the binaries milepost-<platform>")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		keys, err := signingKeys(os.Getenv("BUILDS_SIGNING_KEY"), os.Getenv("BUILDS_SIGNING_KEY_NEXT"))
		if err != nil {
			return err
		}
		b, history, err := describe(ctx, *dir)
		if err != nil {
			return err
		}
		store := &ghStore{repo: *repo}
		if err := store.open(ctx); err != nil {
			return err
		}
		p := publisher{store: store, private: keys, public: release.PublicKeys(), now: time.Now, log: os.Stdout}
		return p.publish(ctx, b, history)
	case "key":
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if info, err := os.Stdout.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			return errors.New("this prints a private key: pipe it into `gh secret set`, see deploy/README.md")
		}
		return newKey(os.Stdout, os.Stderr)
	case "check":
		out := fs.String("out", "", "also unpack the verified binaries into this directory")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		commit := release.Latest
		if fs.NArg() > 0 {
			commit = fs.Arg(0)
		}
		return check(ctx, base(), commit, *out, release.PublicKeys(), os.Stdout)
	case "skew":
		server := fs.String("server", "", "milepost binary of the server, which says the current protocol")
		out := fs.String("out", "", "directory for the builds, one directory each")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *server == "" || *out == "" {
			return errors.New("usage: publish skew -server BIN -out DIR")
		}
		return retry(os.Stdout, 10*time.Second, func() error {
			store := &ghStore{repo: *repo}
			if err := store.find(ctx); err != nil {
				return err
			}
			p := publisher{store: store, public: release.PublicKeys(), log: os.Stdout}
			return p.skew(ctx, base(), *server, *out)
		})
	}
	return fmt.Errorf("unknown command %q", args[0])
}

// newKey writes the private key, as its base64 seed, to private and the public
// one to public, so that a pipe carries only the secret.
func newKey(private, public io.Writer) error {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(private, base64.StdEncoding.EncodeToString(priv.Seed())); err != nil {
		return err
	}
	_, err = fmt.Fprintf(public, "Public key: %s\n", base64.StdEncoding.EncodeToString(pub))
	return err
}

// signingKeys reads the seeds of the keys that are set. The errors never
// contain the value.
func signingKeys(seeds ...string) ([]ed25519.PrivateKey, error) {
	var keys []ed25519.PrivateKey
	for i, s := range seeds {
		if s == "" {
			continue
		}
		seed, err := base64.StdEncoding.DecodeString(s)
		if err != nil || len(seed) != ed25519.SeedSize {
			return nil, fmt.Errorf("signing key %d is not a base64 seed of %d bytes", i+1, ed25519.SeedSize)
		}
		keys = append(keys, ed25519.NewKeyFromSeed(seed))
	}
	if len(keys) == 0 {
		return nil, errors.New("no signing key: set the secret BUILDS_SIGNING_KEY of the environment `builds`")
	}
	return keys, nil
}
