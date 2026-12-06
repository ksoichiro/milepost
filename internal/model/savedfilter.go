package model

import (
	"errors"
	"strings"
	"time"
)

// MaxSavedFilterName and MaxSavedFilterQuery bound what a saved filter holds.
const (
	MaxSavedFilterName  = 80
	MaxSavedFilterQuery = 500
)

// SavedFilter is a named task-list filter query shared by all projects.
type SavedFilter struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Query     string    `json:"query"`
	// Text is the condition of a saved AI search, empty for a plain filter.
	Text string `json:"text"`
	// Judge is true when the AI search needs the AI to read the tasks, so
	// applying it runs a new search instead of applying Query.
	Judge     bool      `json:"judge"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CreateSavedFilterInput is the request body for saving a filter.
type CreateSavedFilterInput struct {
	Name  string `json:"name"`
	Query string `json:"query" required:"false"`
	Text  string `json:"text,omitempty" required:"false" doc:"Condition of an AI search"`
	Judge bool   `json:"judge,omitempty" required:"false" doc:"The AI search needs the AI to read the tasks"`
	// SearchID marks that AI search as saved.
	SearchID string `json:"search_id,omitempty" required:"false" doc:"AI search the filter is saved from"`
}

// UpdateSavedFilterInput is the request body for changing a saved filter.
type UpdateSavedFilterInput struct {
	Name  *string `json:"name,omitempty" required:"false"`
	Query *string `json:"query,omitempty" required:"false"`
}

// NormalizeSavedFilter trims the name, the query and the text and checks them.
// An empty query would save "show everything", which the unfiltered list
// already is, so a plain filter needs one. An AI search may have none: the AI
// judged the whole condition by reading the tasks.
func NormalizeSavedFilter(in CreateSavedFilterInput) (CreateSavedFilterInput, error) {
	in.Name, in.Query, in.Text = strings.TrimSpace(in.Name), strings.TrimSpace(in.Query), strings.TrimSpace(in.Text)
	if in.Text == "" {
		in.Judge = false
	}
	switch {
	case in.Name == "":
		return in, errors.New("saved filter name is required")
	case len([]rune(in.Name)) > MaxSavedFilterName:
		return in, errors.New("saved filter name is too long")
	case in.Query == "" && in.Text == "":
		return in, errors.New("saved filter query is required")
	case in.Query == "" && !in.Judge:
		return in, errors.New("saved filter query is required unless the AI search judges the tasks")
	case len([]rune(in.Text)) > MaxAISearchText:
		return in, errors.New("saved filter text is too long")
	case len([]rune(in.Query)) > MaxSavedFilterQuery:
		return in, errors.New("saved filter query is too long")
	}
	return in, nil
}
