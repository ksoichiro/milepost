package mcp

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

const timeLayout = "2006-01-02 15:04 MST"

func taskLine(t model.Task) string {
	return fmt.Sprintf("%s [%s] %s", t.DisplayID, t.StatusName, t.Title)
}

func taskLines(ts []model.Task) string {
	var b strings.Builder
	for _, t := range ts {
		fmt.Fprintf(&b, "- %s\n", taskLine(t))
	}
	return orNone(b.String())
}

func labelList(ls []model.TaskLabel) string {
	names := make([]string, len(ls))
	for i, l := range ls {
		names[i] = l.Name
	}
	return strings.Join(names, ", ")
}

func milestoneSuffix(m model.Milestone) string {
	var parts []string
	if m.TargetDate != nil {
		parts = append(parts, "target "+*m.TargetDate)
	}
	if m.CompletedAt != nil {
		parts = append(parts, "completed")
	}
	if len(parts) == 0 {
		return ""
	}
	return " [" + strings.Join(parts, ", ") + "]"
}

// renderTask renders a task as Markdown: header, fields, body, children,
// related tasks, then comments and activity merged in time order.
func renderTask(d *model.TaskDetail) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s: %s\n\n", d.DisplayID, d.Title)
	fmt.Fprintf(&b, "- Type: %s\n", d.TypeName)
	fmt.Fprintf(&b, "- Status: %s (%s)\n", d.StatusName, d.StatusCategory)
	if d.Priority != nil {
		fmt.Fprintf(&b, "- Priority: %s\n", *d.Priority)
	}
	if d.MilestoneName != nil {
		fmt.Fprintf(&b, "- Milestone: %s\n", *d.MilestoneName)
	}
	if len(d.Labels) > 0 {
		fmt.Fprintf(&b, "- Labels: %s\n", labelList(d.Labels))
	}
	if d.ParentDisplayID != nil {
		fmt.Fprintf(&b, "- Parent: %s\n", *d.ParentDisplayID)
	}
	if d.Body != nil && *d.Body != "" {
		fmt.Fprintf(&b, "\n%s\n", *d.Body)
	}
	b.WriteString(renderImages(d.Images))
	if len(d.Children) > 0 {
		b.WriteString("\n## Children\n\n")
		b.WriteString(taskLines(d.Children))
	}
	if len(d.Related) > 0 {
		b.WriteString("\n## Related\n\n")
		for _, r := range d.Related {
			fmt.Fprintf(&b, "- %s %s\n", r.DisplayID, r.Title)
		}
	}
	if len(d.PullRequests) > 0 {
		b.WriteString("\n## Pull requests\n\n")
		b.WriteString(renderPullRequests(d.PullRequests))
	}
	if len(d.Branches) > 0 {
		b.WriteString("\n## Branches\n\n")
		b.WriteString(renderBranches(d.Branches))
	}

	type entry struct {
		at   time.Time
		text string
	}
	var log []entry
	for _, c := range d.Comments {
		log = append(log, entry{c.CreatedAt, fmt.Sprintf("### Comment by %s, %s (comment ID %s)\n\n%s\n", c.Actor, c.CreatedAt.Format(timeLayout), c.ID, c.Body+renderImages(c.Images))})
	}
	for _, a := range d.Activity {
		// The store keeps the whole body before and after in these rows (the web
		// UI draws its diff from them), but a full copy would only repeat the
		// body here, so show the change without values.
		if a.Field == "body" {
			log = append(log, entry{a.At, fmt.Sprintf("- Activity: %s changed description, %s\n",
				a.Actor, a.At.Format(timeLayout))})
			continue
		}
		if a.Field == "images" {
			log = append(log, entry{a.At, fmt.Sprintf("- Activity: %s changed the description images, %s\n",
				a.Actor, a.At.Format(timeLayout))})
			continue
		}
		log = append(log, entry{a.At, fmt.Sprintf("- Activity: %s changed %s from %s to %s, %s\n",
			a.Actor, a.Field, quoteVal(a.OldValue), quoteVal(a.NewValue), a.At.Format(timeLayout))})
	}
	sort.SliceStable(log, func(i, j int) bool { return log[i].at.Before(log[j].at) })
	if len(log) > 0 {
		b.WriteString("\n## Comments and activity\n\n")
		for _, e := range log {
			b.WriteString(e.text)
		}
	}
	return b.String()
}

func quoteVal(v *string) string {
	if v == nil {
		return "(none)"
	}
	return fmt.Sprintf("%q", *v)
}

func renderPullRequests(prs []model.PullRequest) string {
	var b strings.Builder
	for _, p := range prs {
		fmt.Fprintf(&b, "- %s (id %s)", p.URL, p.ID)
		if p.Branch != "" {
			fmt.Fprintf(&b, ", branch %s", p.Branch)
		}
		if p.AgentID != "" {
			fmt.Fprintf(&b, ", agent %s", p.AgentID)
		}
		if t := model.PRStatusText(p, time.Local); t != "" {
			fmt.Fprintf(&b, ": %s", t)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func renderBranches(bs []model.TaskBranch) string {
	var b strings.Builder
	for _, br := range bs {
		fmt.Fprintf(&b, "- %s (id %s)", br.Branch, br.ID)
		if br.AgentID != "" {
			fmt.Fprintf(&b, ", agent %s", br.AgentID)
		}
		fmt.Fprintf(&b, ": %s\n", model.BranchStatusText(br))
	}
	return b.String()
}
