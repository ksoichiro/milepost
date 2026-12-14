// Package milepost holds the user-facing documents that ship inside the binary,
// so an agent can answer "how do I configure milepost" without the repository.
// The package sits at the module root because go:embed cannot reach a parent
// directory, and a copy elsewhere could drift from the real files.
package milepost

import (
	_ "embed"
	"io/fs"
	"sort"
	"strings"

	"github.com/ksoichiro/milepost/plugins"
)

//go:embed README.md
var readme string

//go:embed docs/configuration.md
var configurationGuide string

//go:embed deploy/README.md
var deployReadme string

//go:embed docs/web-ui.md
var webUIGuide string

// Doc is one embedded document.
type Doc struct {
	Name    string // short key used to select it, such as "readme"
	Title   string // one line saying what the document covers
	Content string
}

// Docs returns the documents in a stable order. The workflow skill comes from
// the embedded plugin tree, so it is the same text agent sessions load.
func Docs() []Doc {
	skill, err := fs.ReadFile(plugins.FS(), "skills/milepost-workflow/SKILL.md")
	if err != nil {
		panic(err) // the plugin tree is embedded at build time and a test pins this path
	}
	return []Doc{
		{Name: "readme", Title: "README: overview, requirements, quickstart, export, Web UI basics, previews, agent plugins", Content: readme},
		{Name: "configuration", Title: "Configuration reference: Refine, agent sessions, Ask and Ask about milepost, with config file keys for refine, agent, github, repos, sort and push", Content: configurationGuide},
		{Name: "deploy", Title: "Deployment guide: install, launchd, Tailscale, config file keys such as token, url, data_dir and [updater], previews, updates", Content: deployReadme},
		{Name: "webui", Title: "Web UI guide: what each screen is for and how to use it (Tasks, Milestones, Labels, Schedules, Branches with its List, Graph and Merged views, Ask, Refine, Settings, Preferences, Help)", Content: webUIGuide},
		{Name: "skill", Title: "Agent workflow skill: task lifecycle and the CLI fallback", Content: string(skill)},
	}
}

// Get returns the document with the given name (case-insensitive).
func Get(name string) (Doc, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, d := range Docs() {
		if d.Name == name {
			return d, true
		}
	}
	return Doc{}, false
}

// Names lists the document names, sorted.
func Names() []string {
	var out []string
	for _, d := range Docs() {
		out = append(out, d.Name)
	}
	sort.Strings(out)
	return out
}

// Index renders the list of documents with their one-line descriptions.
func Index() string {
	var b strings.Builder
	for _, d := range Docs() {
		b.WriteString("- " + d.Name + ": " + d.Title + "\n")
	}
	return b.String()
}
