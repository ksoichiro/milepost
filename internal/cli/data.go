package cli

import (
	"encoding/json"
	"fmt"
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
			snap, err := a.client.Export(ctx(cmd))
			if err != nil {
				return err
			}
			if format == "markdown" {
				return writeMarkdownExport(cmd, a, snap, projects, out)
			}
			if out == "-" {
				return printJSON(cmd.OutOrStdout(), snap)
			}
			f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
			if err != nil {
				return err
			}
			if err := printJSON(f, snap); err != nil {
				_ = f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), map[string]string{"exported": out})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "exported to %s\n", out)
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

// writeMarkdownExport overwrites files it renders and never deletes anything
// else in dir, so a hand-written note next to the export survives a re-run.
func writeMarkdownExport(cmd *cobra.Command, a *app, snap *model.Snapshot, projects []string, dir string) error {
	files, err := markdown.Render(snap, projects)
	if err != nil {
		return err
	}
	for _, f := range files {
		path := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, f.Content, 0o600); err != nil {
			return err
		}
	}
	n := markdown.TaskCount(files)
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
			text, err := readFileOrStdin(cmd, args[0])
			if err != nil {
				return err
			}
			var snap model.Snapshot
			if err := json.Unmarshal([]byte(text), &snap); err != nil {
				return fmt.Errorf("%s is not a valid snapshot: %w", args[0], err)
			}
			if err := a.client.Import(ctx(cmd), &snap); err != nil {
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
