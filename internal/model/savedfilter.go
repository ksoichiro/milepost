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
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CreateSavedFilterInput is the request body for saving a filter.
type CreateSavedFilterInput struct {
	Name  string `json:"name"`
	Query string `json:"query"`
}

// UpdateSavedFilterInput is the request body for changing a saved filter.
type UpdateSavedFilterInput struct {
	Name  *string `json:"name,omitempty" required:"false"`
	Query *string `json:"query,omitempty" required:"false"`
}

// NormalizeSavedFilter trims the name and the query and checks them. An empty
// query would save "show everything", which the unfiltered list already is.
func NormalizeSavedFilter(in CreateSavedFilterInput) (CreateSavedFilterInput, error) {
	in.Name, in.Query = strings.TrimSpace(in.Name), strings.TrimSpace(in.Query)
	switch {
	case in.Name == "":
		return in, errors.New("saved filter name is required")
	case len([]rune(in.Name)) > MaxSavedFilterName:
		return in, errors.New("saved filter name is too long")
	case in.Query == "":
		return in, errors.New("saved filter query is required")
	case len([]rune(in.Query)) > MaxSavedFilterQuery:
		return in, errors.New("saved filter query is too long")
	}
	return in, nil
}
