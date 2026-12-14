// Package query parses the milepost filter language used by list and search.
package query

import (
	"strings"
	"unicode"

	"github.com/ksoichiro/milepost/internal/model"
)

// Term is one value of a filter key. Terms of the same key are OR-ed, negated
// terms exclude.
type Term struct {
	Value   string
	Negated bool
}

// Filter is a parsed filter string.
type Filter struct {
	Project, Status, Category, Type, Priority, Milestone, Parent []Term
	Label                                                        []Term
	PR, Branch                                                   []Term
	Open                                                         *bool
	// Blocked selects the tasks that wait for an unfinished prerequisite
	// (true) or do not (false).
	Blocked *bool
	// OpenAll is set by open:all (or open:any): no open/finished restriction
	// and no default open:true. Open is nil whenever OpenAll is set.
	OpenAll bool
	IDs     []model.DisplayID
	// PRRefs are bare "#<n>" or pull request URL tokens. They are kept out of
	// Text because they are matched against recorded pull requests, not the
	// full-text index.
	PRRefs []string
	// Words are the bare unquoted words of Text. Search also tries them as
	// exact branch names.
	Words []string
	Text  string
}

// SuppressesDefaultOpen reports whether the filter already says which tasks
// to show by state, which disables the default "open only" rule of listing:
// any category: or open: term (including open:all), or a positive status: term (the user named a
// status, possibly a finished one). A negated status: term names nothing to
// show, so it keeps the default.
func (f Filter) SuppressesDefaultOpen() bool {
	if len(f.Category) > 0 || f.Open != nil || f.OpenAll {
		return true
	}
	for _, t := range f.Status {
		if !t.Negated {
			return true
		}
	}
	return false
}

// ParseError reports a token that is not valid filter syntax.
type ParseError struct{ Token string }

func (e *ParseError) Error() string { return "invalid filter token: " + e.Token }

// Parse parses a whitespace-separated list of tokens.
func Parse(s string) (Filter, error) {
	var f Filter
	var text []string
	rs := []rune(s)
	for i := 0; i < len(rs); {
		if unicode.IsSpace(rs[i]) {
			i++
			continue
		}
		start, inQuote := i, false
		for i < len(rs) && (inQuote || !unicode.IsSpace(rs[i])) {
			if rs[i] == '"' {
				inQuote = !inQuote
			}
			i++
		}
		raw := string(rs[start:i])
		if inQuote {
			return Filter{}, &ParseError{Token: raw}
		}
		if err := f.addToken(raw, &text); err != nil {
			return Filter{}, err
		}
	}
	f.Text = strings.Join(text, " ")
	return f, nil
}

func (f *Filter) addToken(raw string, text *[]string) error {
	if isPRRef(raw) {
		f.PRRefs = append(f.PRRefs, raw)
		return nil
	}
	neg := false
	body := raw
	if strings.HasPrefix(body, "-") && len(body) > 1 {
		neg, body = true, body[1:]
	}
	key, val, ok := strings.Cut(body, ":")
	if !ok || key == "" || strings.Contains(key, `"`) {
		return f.addBare(raw, text)
	}
	if strings.HasPrefix(val, `"`) {
		if len(val) < 2 || !strings.HasSuffix(val, `"`) || strings.Count(val, `"`) != 2 {
			return &ParseError{Token: raw}
		}
		val = val[1 : len(val)-1]
	}
	if val == "" {
		return &ParseError{Token: raw}
	}
	t := Term{Value: val, Negated: neg}
	switch key {
	case "project":
		f.Project = append(f.Project, t)
	case "status":
		f.Status = append(f.Status, t)
	case "category":
		f.Category = append(f.Category, t)
	case "type":
		f.Type = append(f.Type, t)
	case "priority":
		f.Priority = append(f.Priority, t)
	case "milestone":
		f.Milestone = append(f.Milestone, t)
	case "parent":
		f.Parent = append(f.Parent, t)
	case "label":
		f.Label = append(f.Label, t)
	case "pr":
		f.PR = append(f.PR, t)
	case "branch":
		f.Branch = append(f.Branch, t)
	case "open":
		var b bool
		switch val {
		case "true":
			b = true
		case "false":
		case "all", "any":
			if neg {
				return &ParseError{Token: raw}
			}
			f.OpenAll, f.Open = true, nil
			return nil
		default:
			return &ParseError{Token: raw}
		}
		b = b != neg
		f.Open, f.OpenAll = &b, false
	case "blocked":
		if val != "true" && val != "false" {
			return &ParseError{Token: raw}
		}
		b := (val == "true") != neg
		f.Blocked = &b
	default:
		return &ParseError{Token: raw}
	}
	return nil
}

// addBare handles a token without a key: a display ID, a quoted phrase or a word.
func (f *Filter) addBare(raw string, text *[]string) error {
	if strings.HasPrefix(raw, `"`) {
		if len(raw) < 2 || !strings.HasSuffix(raw, `"`) || strings.Count(raw, `"`) != 2 {
			return &ParseError{Token: raw}
		}
		if inner := raw[1 : len(raw)-1]; inner != "" {
			*text = append(*text, inner)
		}
		return nil
	}
	if id, err := model.ParseDisplayID(raw); err == nil {
		f.IDs = append(f.IDs, id)
		return nil
	}
	*text = append(*text, raw)
	f.Words = append(f.Words, raw)
	return nil
}

// isPRRef reports whether a bare token looks like a pull request reference:
// "#<digits>" or an http(s) URL with a /pull/ segment. Only the shape is
// checked here, the store normalizes and validates it.
func isPRRef(raw string) bool {
	if n, ok := strings.CutPrefix(raw, "#"); ok {
		return n != "" && strings.Trim(n, "0123456789") == ""
	}
	return (strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")) && strings.Contains(raw, "/pull/")
}
