package refine

import (
	"bytes"
	_ "embed"
	"text/template"
)

//go:embed prompt.tmpl
var promptTmpl string

// The task text reaches the template as data, never as template source, so a
// body containing "{{" is printed as is.
var prompt = template.Must(template.New("prompt").Parse(promptTmpl))

// Prompt renders the instructions and the task text that go to claude on stdin.
func Prompt(in Input) (string, error) {
	var buf bytes.Buffer
	if err := prompt.Execute(&buf, in); err != nil {
		return "", err
	}
	return buf.String(), nil
}
