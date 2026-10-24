package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/fuda/internal/model"
)

func newDataCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "data", Short: "Export, import and back up data"}
	cmd.AddCommand(newDataExportCmd(a), newDataImportCmd(a), newDataBackupCmd(a))
	return cmd
}

func newDataExportCmd(a *app) *cobra.Command {
	var format, out string
	cmd := &cobra.Command{
		Use:   "export --out PATH",
		Short: "Export all data as a JSON snapshot ('-' for stdout)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if format != "json" {
				return fmt.Errorf("unsupported format %q: only json is supported, Markdown export is not yet supported", format)
			}
			snap, err := a.client.Export(ctx(cmd))
			if err != nil {
				return err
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
	f.StringVar(&format, "format", "json", "export format (json)")
	f.StringVar(&out, "out", "", "output file ('-' for stdout, required)")
	_ = cmd.MarkFlagRequired("out")
	return cmd
}

func newDataImportCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "import PATH",
		Short: "Import a JSON snapshot into an empty database ('-' for stdin)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var b []byte
			var err error
			if args[0] == "-" {
				b, err = io.ReadAll(cmd.InOrStdin())
			} else {
				b, err = os.ReadFile(args[0])
			}
			if err != nil {
				return err
			}
			var snap model.Snapshot
			if err := json.Unmarshal(b, &snap); err != nil {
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
