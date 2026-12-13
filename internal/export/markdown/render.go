package markdown

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/model"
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

// Render lays out the snapshot. prefixes nil or empty means every project;
// otherwise only the listed prefixes (case-insensitive). Unknown prefixes are
// an error. Only the projects being exported are validated.
func Render(snap *model.Snapshot, prefixes []string) ([]File, error) {
	// The index spans every project so a relation to a task in a project that
	// prefixes filtered out still resolves to its display ID.
	index := map[string]*model.Task{}
	byPrefix := map[string]*model.ProjectSnapshot{}
	for i := range snap.Projects {
		p := &snap.Projects[i]
		byPrefix[strings.ToUpper(p.Prefix)] = p
		for j := range p.Tasks {
			index[p.Tasks[j].ID] = &p.Tasks[j].Task
		}
	}

	var selected []*model.ProjectSnapshot
	if len(prefixes) == 0 {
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
	// The prefix becomes a directory name. The snapshot comes over HTTP, so a
	// prefix like "../x" is refused here rather than trusted to have been
	// validated by the server. Projects that were filtered out are not checked,
	// so one broken project does not fail an export that excludes it.
	for _, p := range selected {
		if !model.ValidPrefix(p.Prefix) {
			return nil, fmt.Errorf("invalid project prefix %q", p.Prefix)
		}
	}
	// The prefix becomes a directory name. The snapshot comes over HTTP, so a
	// prefix like "../x" is refused here rather than trusted to have been
	// validated by the server. Projects that were filtered out are not checked,
	// so one broken project does not fail an export that excludes it.
	for _, p := range selected {
		if !model.ValidPrefix(p.Prefix) {
			return nil, fmt.Errorf("invalid project prefix %q", p.Prefix)
		}
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].Prefix < selected[j].Prefix })

	// related[task][key] lists the other ends of the task's links, where key
	// is the kind seen from that task. blocks and duplicates are directed, so
	// the other end sees them as blocked_by and duplicated_by. Any other kind
	// is listed as related, as before kinds existed.
	related := map[string]map[string][]string{}
	addLink := func(id, key, other string) {
		if related[id] == nil {
			related[id] = map[string][]string{}
		}
		related[id][key] = append(related[id][key], other)
	}
	for _, r := range snap.Relations {
		a, b := index[r.TaskAID], index[r.TaskBID]
		if a == nil || b == nil {
			continue
		}
		switch r.Kind {
		case "blocks":
			addLink(a.ID, "blocks", b.ID)
			addLink(b.ID, "blocked_by", a.ID)
		case "duplicates":
			addLink(a.ID, "duplicates", b.ID)
			addLink(b.ID, "duplicated_by", a.ID)
		default:
			addLink(a.ID, "related", b.ID)
			addLink(b.ID, "related", a.ID)
		}
	}

	// A parent may be in another project, so children are collected over the
	// whole snapshot, not only the selected projects.
	children := map[string][]string{}
	for _, p := range snap.Projects {
		for _, t := range p.Tasks {
			if t.ParentID != nil {
				children[*t.ParentID] = append(children[*t.ParentID], t.ID)
			}
		}
	}

	var files []File
	for _, p := range selected {
		files = append(files, File{p.Prefix + "/README.md", []byte(renderReadme(p))})

		tasks := append([]model.TaskSnapshot(nil), p.Tasks...)
		sort.Slice(tasks, func(i, j int) bool { return tasks[i].Number < tasks[j].Number })
		for _, t := range tasks {
			// The display ID becomes a file name, so it must be the project's
			// prefix, a hyphen and a number, in canonical form.
			if d, err := model.ParseDisplayID(t.DisplayID); err != nil || d.Prefix != p.Prefix || d.String() != t.DisplayID {
				return nil, fmt.Errorf("invalid task display id %q in project %s", t.DisplayID, p.Prefix)
			}
			links := map[string][]string{}
			for key, ids := range related[t.ID] {
				links[key] = displayIDs(index, ids)
			}
			content, err := renderTask(p, t, displayIDs(index, children[t.ID]), links)
			if err != nil {
				return nil, err
			}
			files = append(files, File{p.Prefix + "/" + t.DisplayID + ".md", []byte(content)})
			imgFiles, err := imageFiles(p, t)
			if err != nil {
				return nil, err
			}
			files = append(files, imgFiles...)
		}
	}
	return files, nil
}

// displayIDs maps task IDs to display IDs, sorted by prefix then number, with
// duplicates removed (a pair linked with two relation kinds appears twice).
func displayIDs(index map[string]*model.Task, ids []string) []string {
	ts := make([]*model.Task, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if t := index[id]; t != nil && !seen[id] {
			seen[id] = true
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

// TaskCount is the number of task files in files (README.md files and image
// files excluded).
func TaskCount(files []File) int {
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f.Path, ".md") && !strings.HasSuffix(f.Path, "/README.md") {
			n++
		}
	}
	return n
}

// directedLinkKeys are the front matter keys written after related, only for
// tasks that have such links, so tasks without them keep their front matter.
var directedLinkKeys = []string{"blocked_by", "blocks", "duplicates", "duplicated_by"}

func renderTask(p *model.ProjectSnapshot, t model.TaskSnapshot, children []string, links map[string][]string) (string, error) {
	related := links["related"]
	if related == nil {
		related = []string{}
	}
	var priority *string
	if t.Priority != nil {
		s := string(*t.Priority)
		priority = &s
	}
	var b strings.Builder
	pairs := []kv{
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
	}
	for _, key := range directedLinkKeys {
		if len(links[key]) > 0 {
			pairs = append(pairs, kv{key, links[key]})
		}
	}
	pairs = append(pairs,
		kv{"created_at", formatTime(t.CreatedAt)},
		kv{"updated_at", formatTime(t.UpdatedAt)},
		kv{"completed_at", timePtr(t.CompletedAt)},
	)
	fm, err := frontMatter(pairs)
	if err != nil {
		return "", err
	}
	b.WriteString(fm)
	b.WriteString("\n# " + heading(t.Title) + "\n")
	if t.Body != nil && *t.Body != "" {
		b.WriteString("\n" + withNewline(*t.Body))
	}
	b.WriteString(imageLinks(t.DisplayID, t.Images, "## Images"))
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
			b.WriteString(imageLinks(t.DisplayID, c.Images, ""))
		}
	}
	return b.String(), nil
}

// imagePath is where an image file of a task is written, relative to the
// project directory.
func imagePath(displayID, imageID string) string {
	return "images/" + displayID + "/" + imageID
}

// imageLinks lists the images that have data as Markdown images, with a
// heading when one is given. Images without data (the file was gone at export)
// are left out, because nothing would be written for the link.
func imageLinks(displayID string, imgs []model.Image, heading string) string {
	var b strings.Builder
	for _, im := range imgs {
		if len(im.Data) == 0 {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("\n")
			if heading != "" {
				b.WriteString(heading + "\n\n")
			}
		}
		b.WriteString("![" + im.ID + "](" + imagePath(displayID, im.ID) + ")\n")
	}
	return b.String()
}

// imageFiles returns the files for the images of a task and its comments. The
// image ID becomes a file name and comes over HTTP, so only the canonical shape
// is accepted.
func imageFiles(p *model.ProjectSnapshot, t model.TaskSnapshot) ([]File, error) {
	var out []File
	seen := map[string]bool{}
	add := func(imgs []model.Image) error {
		for _, im := range imgs {
			if len(im.Data) == 0 || seen[im.ID] {
				continue
			}
			if images.MediaType(im.ID) == "" {
				return fmt.Errorf("invalid image id %q on task %s", im.ID, t.DisplayID)
			}
			seen[im.ID] = true
			out = append(out, File{p.Prefix + "/" + imagePath(t.DisplayID, im.ID), im.Data})
		}
		return nil
	}
	if err := add(t.Images); err != nil {
		return nil, err
	}
	for _, c := range t.Comments {
		if err := add(c.Images); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func withNewline(s string) string {
	if strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

func renderReadme(p *model.ProjectSnapshot) string {
	var b strings.Builder
	b.WriteString("# " + heading(p.Name) + "\n")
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

// heading flattens line breaks so a multi-line title cannot end its heading.
func heading(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

// cell escapes text for a Markdown table cell, where | would split the column
// and a newline would end the row. The backslash is escaped first, otherwise
// a title ending in \ before a | would turn the escaped pipe back into a
// column separator.
func cell(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "|", `\|`)
	return heading(s)
}
