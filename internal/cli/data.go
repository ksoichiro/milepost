package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/backupprune"
	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/datarestore"
	"github.com/ksoichiro/milepost/internal/export/markdown"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/snapshot"
)

func newDataCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "data", Short: "Export, import and back up data"}
	cmd.AddCommand(newDataExportCmd(a), newDataImportCmd(a), newDataBackupCmd(a), newDataRestoreCmd(), newDataPruneCmd())
	return cmd
}

func newDataExportCmd(a *app) *cobra.Command {
	var format, out string
	var projects []string
	cmd := &cobra.Command{
		Use:   "export --out PATH",
		Short: "Export all data as a JSON snapshot or a Markdown tree",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			switch format {
			case "json":
				if len(projects) > 0 {
					return fmt.Errorf("--project is only valid with --format markdown")
				}
			case "markdown":
				if out == "-" {
					return fmt.Errorf("--format markdown writes files, so --out must be a directory, not '-'")
				}
			default:
				return fmt.Errorf("unsupported format %q: accepted values are json and markdown", format)
			}
			if format == "markdown" {
				return writeMarkdownExport(cmd, a, projects, out)
			}
			if out == "-" {
				return a.client.ExportTo(ctx(cmd), cmd.OutOrStdout())
			}
			if err := writeJSONExport(ctx(cmd), a, out); err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), map[string]string{"exported": out})
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "exported to %s\n", out)
			return err
		},
	}
	f := cmd.Flags()
	f.StringVar(&format, "format", "json", "export format (json or markdown)")
	f.StringVar(&out, "out", "", "output file for json ('-' for stdout) or directory for markdown (required)")
	f.StringArrayVar(&projects, "project", nil, "only export this project prefix (markdown only, repeatable)")
	_ = cmd.MarkFlagRequired("out")
	return cmd
}

// writeJSONExport replaces the file at path once the whole snapshot has arrived,
// so a transfer that breaks off leaves an older export as it was.
func writeJSONExport(ctx context.Context, a *app, path string) error {
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		if !info.Mode().IsRegular() {
			// Something like /dev/stdout cannot be replaced.
			f, err := os.OpenFile(path, os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			return errors.Join(a.client.ExportTo(ctx, f), f.Close())
		}
		mode = info.Mode().Perm()
		// The rename must replace the file, not a link to it.
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".milepost-export-*")
	if err != nil {
		return err
	}
	err = a.client.ExportTo(ctx, f)
	if err == nil {
		err = f.Chmod(mode)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// tempFile returns an empty file in dir that has no name any more, so it is gone
// when it is closed or when the command dies.
func tempFile(dir string) (*os.File, error) {
	f, err := os.CreateTemp(dir, ".milepost-*")
	if err != nil {
		return nil, err
	}
	if err := os.Remove(f.Name()); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// existingDir returns dir or the closest directory above it that exists.
func existingDir(dir string) string {
	for {
		if _, err := os.Stat(dir); err == nil || filepath.Dir(dir) == dir {
			return dir
		}
		dir = filepath.Dir(dir)
	}
}

// writeMarkdownExport overwrites files it renders and never deletes anything
// else in dir, so a hand-written note next to the export survives a re-run.
func writeMarkdownExport(cmd *cobra.Command, a *app, projects []string, dir string) error {
	// The snapshot is read more than once. The copy is on the disk of the export,
	// because the directory for temporary files may be in memory.
	tmp, err := tempFile(existingDir(dir))
	if err != nil {
		return err
	}
	defer func() { _ = tmp.Close() }()
	if err := a.client.ExportTo(ctx(cmd), tmp); err != nil {
		return err
	}
	src, err := snapshot.Open(tmp)
	if err != nil {
		return fmt.Errorf("read the server's snapshot: %w", err)
	}
	r, err := markdown.NewRenderer(src, projects)
	if err != nil {
		return err
	}
	n := 0
	if err := r.Each(func(f markdown.File) error {
		path := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		n += markdown.TaskCount([]markdown.File{f})
		return os.WriteFile(path, f.Content, 0o600)
	}); err != nil {
		return err
	}
	if a.json {
		return printJSON(cmd.OutOrStdout(), map[string]any{"exported": dir, "tasks": n})
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "exported %d tasks to %s\n", n, dir)
	return err
}

func newDataImportCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "import PATH",
		Short: "Import a JSON snapshot into an empty database ('-' for stdin)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := openSnapshotFile(cmd, args[0])
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			if err := importSnapshot(ctx(cmd), a, args[0], f); err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), map[string]string{"imported": args[0]})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "imported %s\n", args[0])
			return err
		},
	}
}

// openSnapshotFile opens path, or stdin for "-", for reading it more than once.
func openSnapshotFile(cmd *cobra.Command, path string) (*os.File, error) {
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		if _, err := f.Seek(0, io.SeekStart); err == nil {
			return f, nil
		}
		// A pipe, such as the one of a process substitution.
		defer func() { _ = f.Close() }()
		return copyToTemp(f)
	}
	return copyToTemp(cmd.InOrStdin())
}

func copyToTemp(r io.Reader) (*os.File, error) {
	tmp, err := tempFile("")
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	return tmp, nil
}

// importSnapshot checks all of f and sends it on task by task. It goes through
// the model and not as it is: that fills in the keys an older file does not have
// and drops those this version does not know, and the server refuses both.
func importSnapshot(ctx context.Context, a *app, name string, f io.ReadSeeker) error {
	src, err := snapshot.Open(f)
	if err == nil {
		err = src.EachTask(func(int, *model.TaskSnapshot) error { return nil })
	}
	if err != nil {
		return fmt.Errorf("%s is not a valid snapshot: %w", name, err)
	}
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Without an error this is the end of the request body.
		_ = pw.CloseWithError(snapshot.Write(pw, src))
	}()
	err = a.client.ImportFrom(ctx, pr)
	// An answer before the end of the body leaves the writer waiting.
	_ = pr.Close()
	<-done
	return err
}

func newDataBackupCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "backup",
		Short: "Write a database backup on the server and print its path",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := a.client.Backup(ctx(cmd))
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), map[string]string{"path": path})
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), path)
			return err
		},
	}
}

// newDataRestoreCmd works on the files, not through the server: the server is
// stopped when a restore is needed (the updater's rollback runs it so), and it
// refuses to run while one answers.
func newDataRestoreCmd() *cobra.Command {
	var dataDir string
	cmd := &cobra.Command{
		Use:         "restore BACKUP",
		Short:       "Replace the database with a backup (the server must be stopped)",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("data-dir") {
				cfg.DataDir = dataDir
			}
			if cmd.Flags().Changed("url") {
				cfg.URL, _ = cmd.Flags().GetString("url")
			}
			replaced, err := datarestore.Restore(cfg.DataDir, args[0], cfg.URL, time.Now())
			if err != nil {
				return err
			}
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				return printJSON(cmd.OutOrStdout(), map[string]any{"restored": args[0], "replaced": replaced})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "restored %s (%d files kept as .replaced-*)\n", args[0], len(replaced))
			return err
		},
	}
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "data directory (env MILEPOST_DATA_DIR)")
	return cmd
}

func backupPolicy(cfg config.Config) backupprune.Policy {
	return backupprune.Policy{
		Daily: cfg.Backup.Daily, Weekly: cfg.Backup.Weekly, Monthly: cfg.Backup.Monthly,
		ReplacedRetention: time.Duration(cfg.Backup.ReplacedRetention),
	}
}

// newDataPruneCmd works on the files like restore does: it needs only the data
// directory, and the server prunes on its own after each backup, so this is
// for checking a policy (--dry-run) and for cleaning up by hand.
func newDataPruneCmd() *cobra.Command {
	var dataDir string
	var dryRun bool
	cmd := &cobra.Command{
		Use:         "prune",
		Short:       "Delete backups the [backup] retention settings no longer keep",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("data-dir") {
				cfg.DataDir = dataDir
			}
			res, err := backupprune.Prune(cfg.DataDir, filepath.Join(cfg.DataDir, "backups"), backupPolicy(cfg), time.Now(), dryRun)
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				if jerr := printJSON(cmd.OutOrStdout(), map[string]any{"dry_run": dryRun, "kept": nonNil(res.Kept), "removed": nonNil(res.Removed)}); jerr != nil {
					return jerr
				}
				return err
			}
			verb := "removed"
			if dryRun {
				verb = "would remove"
			}
			for _, p := range res.Removed {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", verb, p)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%d kept, %d %s\n", len(res.Kept), len(res.Removed), strings.TrimPrefix(verb, "would "))
			return err
		},
	}
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "data directory (env MILEPOST_DATA_DIR)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "list what would be removed and remove nothing")
	return cmd
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
