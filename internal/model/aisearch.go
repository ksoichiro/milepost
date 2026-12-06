package model

import (
	"errors"
	"strings"
	"time"
)

// Bounds of an AI search.
const (
	// MaxAISearchText is the longest condition, in characters.
	MaxAISearchText = 1000
	// MaxAISearchMatches is the most matches one search keeps.
	MaxAISearchMatches = 100
	// MaxAISearchCandidates is the most tasks the judge step reads.
	MaxAISearchCandidates = 500
	// AISearchKeep is how many searches the server keeps; older ones are
	// deleted when a new one is created.
	AISearchKeep = 1000
	// MaxAISearchRemainder bounds the stored remainder, in bytes.
	MaxAISearchRemainder = 1000
)

// AISearch is one run of the Tasks view AI search: a condition in the owner's
// words, the filter an AI wrote for it, and the tasks it picked when the
// filter could not say everything.
type AISearch struct {
	ID string `json:"id"`
	// Project is the prefix of the project searched.
	Project string `json:"project"`
	Actor   string `json:"actor"`
	Backend string `json:"backend"`
	Text    string `json:"text"`
	// Query is the filter the AI wrote, empty when it wrote none.
	Query string `json:"query"`
	// Judged is true when the AI read the candidate tasks to pick the matches
	// (the filter did not say the whole condition).
	Judged bool `json:"judged"`
	// Remainder is what the filter could not say, judged by reading the tasks.
	Remainder string `json:"remainder"`
	// Compared is how many candidate tasks the judge step was shown.
	Compared int    `json:"compared"`
	State    string `json:"state" enum:"running,succeeded,failed"`
	Error    string `json:"error"`
	// SavedFilterID is the saved filter the run was started from, if any.
	SavedFilterID string `json:"saved_filter_id"`
	// Saved is true once a saved filter was created from this search.
	Saved      bool       `json:"saved"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
	// Matches are in the order the AI gave. Never null.
	Matches []AISearchMatch `json:"matches"`
}

// AISearchMatch is one task the AI picked.
type AISearchMatch struct {
	TaskID    string `json:"task_id" doc:"Task ULID"`
	DisplayID string `json:"display_id"`
	Title     string `json:"title" doc:"Current title of the task"`
	Reason    string `json:"reason"`
}

// StartAISearchInput is the request body for starting an AI search.
type StartAISearchInput struct {
	Text          string `json:"text" minLength:"1" maxLength:"1000"`
	SavedFilterID string `json:"saved_filter_id,omitempty" required:"false" doc:"Saved filter the search runs from"`
}

// NormalizeAISearchText trims the condition and checks its length.
func NormalizeAISearchText(s string) (string, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return s, errors.New("the search text is required")
	case len([]rune(s)) > MaxAISearchText:
		return s, errors.New("the search text is too long")
	}
	return s, nil
}

// AISearchVocabulary is what the translate step tells the AI about the
// project: the names the filter keys accept.
type AISearchVocabulary struct {
	// Statuses are "name (category)".
	Statuses, Types, Labels, Milestones []string
}
