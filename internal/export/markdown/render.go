package markdown

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/snapshot"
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

// Renderer renders a snapshot one task at a time. It keeps only what the files
// of other tasks and the project pages need: no descriptions, comments or images.
type Renderer struct {
	src snapshot.Source
	// projects are those of src, with tasks reduced by outline.
	projects []model.ProjectSnapshot
	// selected are the indexes of the exported projects, sorted by prefix.
	selected []int
	index    map[string]*model.Task
	related  map[string]map[string][]string
	children map[string][]string
}

// outline is the part of a task that is kept.
func outline(t *model.TaskSnapshot) model.TaskSnapshot {
	return model.TaskSnapshot{Task: model.Task{
		ID: t.ID, Prefix: t.Prefix, Number: t.Number, DisplayID: t.DisplayID, Title: t.Title,
		StatusName: t.StatusName, Priority: t.Priority, Rank: t.Rank, ParentID: t.ParentID,
	}}
}

// NewRenderer reads src once. prefixes nil or empty means every project,
// otherwise only the listed prefixes (case-insensitive). Unknown prefixes are
// an error. Only the projects being exported are validated.
func NewRenderer(src snapshot.Source, prefixes []string) (*Renderer, error) {
	head := src.Head()
	r := &Renderer{
		src: src, projects: append([]model.ProjectSnapshot(nil), head.Projects...),
		index: map[string]*model.Task{}, related: map[string]map[string][]string{}, children: map[string][]string{},
	}
	byPrefix := map[string]int{}
	for i, p := range r.projects {
		byPrefix[strings.ToUpper(p.Prefix)] = i
	}
	if len(prefixes) == 0 {
		for i := range r.projects {
			r.selected = append(r.selected, i)
		}
	}
	for _, pre := range prefixes {
		i, ok := byPrefix[strings.ToUpper(pre)]
		if !ok {
			return nil, fmt.Errorf("unknown project prefix %q", pre)
		}
		if !slices.Contains(r.selected, i) {
			r.selected = append(r.selected, i)
		}
	}
	// The prefix becomes a directory name. The snapshot comes over HTTP, so a
	// prefix like "../x" is refused here rather than trusted to have been
	// validated by the server. Projects that were filtered out are not checked,
	// so one broken project does not fail an export that excludes it.
	for _, i := range r.selected {
		if p := r.projects[i].Prefix; !model.ValidPrefix(p) {
			return nil, fmt.Errorf("invalid project prefix %q", p)
		}
	}
	sort.Slice(r.selected, func(i, j int) bool {
		return r.projects[r.selected[i]].Prefix < r.projects[r.selected[j]].Prefix
	})

	if err := src.EachTask(func(i int, t *model.TaskSnapshot) error {
		p := &r.projects[i]
		if slices.Contains(r.selected, i) {
			if err := checkNames(p, t); err != nil {
				return err
			}
		}
		p.Tasks = append(p.Tasks, outline(t))
		return nil
	}); err != nil {
		return nil, err
	}
	// The index spans every project so a relation to a task in a project that
	// prefixes filtered out still resolves to its display ID. A parent may be in
	// another project too, so children are collected the same way.
	for i := range r.projects {
		for j := range r.projects[i].Tasks {
			t := &r.projects[i].Tasks[j].Task
			r.index[t.ID] = t
			if t.ParentID != nil {
				r.children[*t.ParentID] = append(r.children[*t.ParentID], t.ID)
			}
		}
	}
	r.addRelations(head.Relations)
	return r, nil
}

// addRelations fills related: related[task][key] lists the other ends of the
// task's links, where key is the kind seen from that task. blocks and duplicates
// are directed, so the other end sees them as blocked_by and duplicated_by. Any
// other kind is listed as related, as before kinds existed.
func (r *Renderer) addRelations(relations []model.Relation) {
	addLink := func(id, key, other string) {
		if r.related[id] == nil {
			r.related[id] = map[string][]string{}
		}
		r.related[id][key] = append(r.related[id][key], other)
	}
	for _, rel := range relations {
		a, b := r.index[rel.TaskAID], r.index[rel.TaskBID]
		if a == nil || b == nil {
			continue
		}
		switch rel.Kind {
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
}

// checkNames refuses a task whose files could not be named safely.
func checkNames(p *model.ProjectSnapshot, t *model.TaskSnapshot) error {
	// The display ID becomes a file name, so it must be the project's
	// prefix, a hyphen and a number, in canonical form.
	if d, err := model.ParseDisplayID(t.DisplayID); err != nil || d.Prefix != p.Prefix || d.String() != t.DisplayID {
		return fmt.Errorf("invalid task display id %q in project %s", t.DisplayID, p.Prefix)
	}
	_, err := imageFiles(p, *t)
	return err
}

// Each calls fn with every file and reads the source once more for that: first
// the project pages, then the files of each task in the order of the source.
func (r *Renderer) Each(fn func(File) error) error {
	for _, i := range r.selected {
		if err := fn(readmeFile(&r.projects[i])); err != nil {
			return err
		}
	}
	return r.src.EachTask(func(i int, t *model.TaskSnapshot) error {
		if !slices.Contains(r.selected, i) {
			return nil
		}
		files, err := r.taskFiles(&r.projects[i], *t)
		if err != nil {
			return err
		}
		for _, f := range files {
			if err := fn(f); err != nil {
				return err
			}
		}
		return nil
	})
}

func readmeFile(p *model.ProjectSnapshot) File {
	return File{p.Prefix + "/README.md", []byte(renderReadme(p))}
}

// taskFiles returns the file of a task and those of its images.
func (r *Renderer) taskFiles(p *model.ProjectSnapshot, t model.TaskSnapshot) ([]File, error) {
	links := map[string][]string{}
	for key, ids := range r.related[t.ID] {
		links[key] = displayIDs(r.index, ids)
	}
	content, err := renderTask(p, t, displayIDs(r.index, r.children[t.ID]), links)
	if err != nil {
		return nil, err
	}
	imgs, err := imageFiles(p, t)
	if err != nil {
		return nil, err
	}
	return append([]File{{p.Prefix + "/" + t.DisplayID + ".md", []byte(content)}}, imgs...), nil
}

// Render is a Renderer for a snapshot that is in memory. It returns the files
// by project, and in each one by task number.
func Render(snap *model.Snapshot, prefixes []string) ([]File, error) {
	r, err := NewRenderer(snapshot.FromModel(snap), prefixes)
	if err != nil {
		return nil, err
	}
	var files []File
	for _, i := range r.selected {
		p := &r.projects[i]
		files = append(files, readmeFile(p))
		tasks := append([]model.TaskSnapshot(nil), snap.Projects[i].Tasks...)
		sort.Slice(tasks, func(i, j int) bool { return tasks[i].Number < tasks[j].Number })
		for _, t := range tasks {
			fs, err := r.taskFiles(p, t)
			if err != nil {
				return nil, err
			}
			files = append(files, fs...)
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
