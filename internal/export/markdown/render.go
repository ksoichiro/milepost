package markdown

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
)

// File is one output file, Path relative to the export root with forward slashes.
type File struct {
	Path    string
	Content []byte
}

const timeLayout = "2006-01-02T15:04:05Z07:00"

func formatTime(t time.Time) string { return t.UTC().Format(timeLayout) }

func timePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := formatTime(*t)
	return &s
}

// Render lays out the snapshot. prefixes nil means every project; otherwise
// only the listed prefixes (case-insensitive). Unknown prefixes are an error.
func Render(snap *model.Snapshot, prefixes []string) ([]File, error) {
	// The index spans every project so a relation to a task in a project that
	// prefixes filtered out still resolves to its display ID.
	index := map[string]*model.Task{}
	byPrefix := map[string]*model.ProjectSnapshot{}
	for i := range snap.Projects {
		p := &snap.Projects[i]
		// The prefix becomes a directory name. The snapshot comes over HTTP,
		// so a prefix like "../x" is refused here rather than trusted to have
		// been validated by the server.
		if !model.ValidPrefix(p.Prefix) {
			return nil, fmt.Errorf("invalid project prefix %q", p.Prefix)
		}
		byPrefix[strings.ToUpper(p.Prefix)] = p
		for j := range p.Tasks {
			index[p.Tasks[j].ID] = &p.Tasks[j].Task
		}
	}

	var selected []*model.ProjectSnapshot
	if prefixes == nil {
		for i := range snap.Projects {
			selected = append(selected, &snap.Projects[i])
		}
	} else {
		seen := map[string]bool{}
		for _, pre := range prefixes {
			name := strings.ToUpper(pre)
			p, ok := byPrefix[name]
			if !ok {
				return nil, fmt.Errorf("unknown project prefix %q", pre)
			}
			if !seen[name] {
				seen[name] = true
				selected = append(selected, p)
			}
		}
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].Prefix < selected[j].Prefix })

	related := map[string][]string{}
	for _, r := range snap.Relations {
		a, b := index[r.TaskAID], index[r.TaskBID]
		if a == nil || b == nil {
			continue
		}
		related[a.ID] = append(related[a.ID], b.ID)
		related[b.ID] = append(related[b.ID], a.ID)
	}

	var files []File
	for _, p := range selected {
		files = append(files, File{p.Prefix + "/README.md", []byte(renderReadme(p))})

		tasks := append([]model.TaskSnapshot(nil), p.Tasks...)
		sort.Slice(tasks, func(i, j int) bool { return tasks[i].Number < tasks[j].Number })
		children := map[string][]string{}
		for _, t := range tasks {
			if t.ParentID != nil {
				children[*t.ParentID] = append(children[*t.ParentID], t.ID)
			}
		}
		for _, t := range tasks {
			files = append(files, File{
				p.Prefix + "/" + t.DisplayID + ".md",
				[]byte(renderTask(p, t, displayIDs(index, children[t.ID]), displayIDs(index, related[t.ID]))),
			})
		}
	}
	return files, nil
}

// displayIDs maps task IDs to display IDs, sorted by prefix then number.
func displayIDs(index map[string]*model.Task, ids []string) []string {
	ts := make([]*model.Task, 0, len(ids))
	for _, id := range ids {
		if t := index[id]; t != nil {
			ts = append(ts, t)
		}
	}
	sort.Slice(ts, func(i, j int) bool {
		if ts[i].Prefix != ts[j].Prefix {
			return ts[i].Prefix < ts[j].Prefix
		}
		return ts[i].Number < ts[j].Number
	})
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.DisplayID
	}
	return out
}

// TaskCount is the number of task files in files (README.md files excluded).
func TaskCount(files []File) int {
	n := 0
	for _, f := range files {
		if !strings.HasSuffix(f.Path, "/README.md") {
			n++
		}
	}
	return n
}

func renderTask(p *model.ProjectSnapshot, t model.TaskSnapshot, children, related []string) string {
	var priority *string
	if t.Priority != nil {
		s := string(*t.Priority)
		priority = &s
	}
	var b strings.Builder
	b.WriteString(frontMatter([]kv{
		{"id", t.DisplayID},
		{"project", p.Prefix},
		{"title", t.Title},
		{"type", t.TypeName},
		{"status", t.StatusName},
		{"status_category", string(t.StatusCategory)},
		{"priority", priority},
		{"milestone", t.MilestoneName},
		{"parent", t.ParentDisplayID},
		{"children", children},
		{"related", related},
		{"created_at", formatTime(t.CreatedAt)},
		{"updated_at", formatTime(t.UpdatedAt)},
		{"completed_at", timePtr(t.CompletedAt)},
	}))
	b.WriteString("\n# " + t.Title + "\n")
	if t.Body != nil && *t.Body != "" {
		b.WriteString("\n" + withNewline(*t.Body))
	}
	if len(t.PullRequests) > 0 {
		b.WriteString("\n## Pull requests\n\n")
		for _, pr := range t.PullRequests {
			b.WriteString("- " + pr.URL)
			if pr.Branch != "" {
				b.WriteString(" (" + pr.Branch + ")")
			}
			b.WriteString("\n")
		}
	}
	if len(t.Comments) > 0 {
		b.WriteString("\n## Comments\n")
		for _, c := range t.Comments {
			b.WriteString("\n### " + c.Actor + ", " + formatTime(c.CreatedAt) + "\n\n" + withNewline(c.Body))
		}
	}
	return b.String()
}

func withNewline(s string) string {
	if strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

func renderReadme(p *model.ProjectSnapshot) string {
	var b strings.Builder
	b.WriteString("# " + p.Name + "\n")
	if p.Description != "" {
		b.WriteString("\n" + withNewline(p.Description))
	}
	b.WriteString("\n## Statuses\n\n")
	for _, s := range p.Statuses {
		fmt.Fprintf(&b, "- %s (%s)\n", s.Name, s.Category)
	}
	b.WriteString("\n## Task types\n\n")
	for _, tt := range p.TaskTypes {
		b.WriteString("- " + tt.Name + "\n")
	}
	b.WriteString("\n## Milestones\n\n")
	for _, m := range p.Milestones {
		date := "no date"
		if m.TargetDate != nil {
			date = *m.TargetDate
		}
		fmt.Fprintf(&b, "- %s (%s)\n", m.Name, date)
	}

	tasks := append([]model.TaskSnapshot(nil), p.Tasks...)
	sort.SliceStable(tasks, func(i, j int) bool { return tasks[i].Rank < tasks[j].Rank })
	b.WriteString("\n## Tasks\n\n| ID | Status | Priority | Title |\n| --- | --- | --- | --- |\n")
	for _, t := range tasks {
		priority := "-"
		if t.Priority != nil {
			priority = string(*t.Priority)
		}
		fmt.Fprintf(&b, "| [%s](%s.md) | %s | %s | %s |\n", t.DisplayID, t.DisplayID,
			cell(t.StatusName), priority, cell(t.Title))
	}
	return b.String()
}

// cell escapes text for a Markdown table cell, where | would split the column
// and a newline would end the row.
func cell(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	return strings.ReplaceAll(s, "\n", " ")
}
