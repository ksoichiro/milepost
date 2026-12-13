package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/client"
)

// printJSON writes v as indented JSON followed by a newline.
func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// wideRanges are the East Asian wide/fullwidth ranges counted as two columns.
var wideRanges = [][2]rune{
	{0x1100, 0x115F}, {0x2E80, 0xA4CF}, {0xAC00, 0xD7A3}, {0xF900, 0xFAFF},
	{0xFE30, 0xFE4F}, {0xFF00, 0xFF60}, {0xFFE0, 0xFFE6}, {0x20000, 0x3FFFD},
}

// displayWidth is the number of terminal columns s occupies.
func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		n++
		for _, wr := range wideRanges {
			if r >= wr[0] && r <= wr[1] {
				n++
				break
			}
		}
	}
	return n
}

// printTable writes rows under headers, padding columns by display width.
// The last column is not padded, so lines carry no trailing spaces.
func printTable(w io.Writer, headers []string, rows [][]string) {
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = displayWidth(h)
	}
	for _, row := range rows {
		for i, c := range row {
			if cw := displayWidth(c); cw > widths[i] {
				widths[i] = cw
			}
		}
	}
	line := func(cells []string) {
		var b strings.Builder
		for i, c := range cells {
			b.WriteString(c)
			if i < len(cells)-1 {
				b.WriteString(strings.Repeat(" ", widths[i]-displayWidth(c)+2))
			}
		}
		_, _ = fmt.Fprintln(w, b.String())
	}
	line(headers)
	for _, row := range rows {
		line(row)
	}
}

// formatError renders err for the user; API errors show detail and status.
func formatError(err error) string {
	var ae *client.APIError
	if errors.As(err, &ae) {
		msg := ae.Detail
		if msg == "" {
			msg = ae.Title
		}
		return fmt.Sprintf("error: %s (HTTP %d)", msg, ae.Status)
	}
	return "error: " + err.Error()
}

// indent prefixes every line of s with two spaces.
func indent(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = "  " + l
		}
	}
	return strings.Join(lines, "\n")
}

// readFileOrStdin returns the contents of path, or all of stdin when path is "-".
func readFileOrStdin(cmd *cobra.Command, path string) (string, error) {
	var b []byte
	var err error
	if path == "-" {
		b, err = io.ReadAll(cmd.InOrStdin())
	} else {
		b, err = os.ReadFile(path)
	}
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// projectQuery prepends a project: filter for prefix to q.
func projectQuery(prefix, q string) string {
	if prefix == "" {
		return q
	}
	return strings.TrimSpace("project:" + prefix + " " + q)
}
