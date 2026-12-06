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

// MaxAISearchStatsDays bounds the period of the AI search stats.
const MaxAISearchStatsDays = 365

// AISearchStats sums up the recorded AI searches of a project, so the owner
// can see which conditions could become filters and why searches fail.
type AISearchStats struct {
	Searches int `json:"searches"`
	// Oldest and Newest are the created times of the searches counted.
	Oldest    *time.Time `json:"oldest"`
	Newest    *time.Time `json:"newest"`
	Succeeded int        `json:"succeeded"`
	Failed    int        `json:"failed"`
	Running   int        `json:"running"`
	// FilterOnly and Judged split the succeeded searches by whether the AI
	// read the tasks.
	FilterOnly      int `json:"filter_only"`
	Judged          int `json:"judged"`
	Saved           int `json:"saved"`
	FromSavedFilter int `json:"from_saved_filter"`
	// AverageSeconds and LongestSeconds are over the finished searches.
	AverageSeconds float64             `json:"average_seconds"`
	LongestSeconds float64             `json:"longest_seconds"`
	Backends       []AISearchCount     `json:"backends"`
	Conditions     []AISearchCondition `json:"conditions"`
	// JudgedSearches are the succeeded searches the AI read the tasks for,
	// newest first, with their matches.
	JudgedSearches []AISearch        `json:"judged_searches"`
	Failures       []AISearchFailure `json:"failures"`
}

// AISearchCount is a value and how many searches had it.
type AISearchCount struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

// AISearchCondition is one distinct condition and how its runs went.
type AISearchCondition struct {
	Text  string `json:"text"`
	Count int    `json:"count"`
	// Queries are the distinct filters it was translated to, most used first.
	Queries         []string  `json:"queries"`
	Judged          int       `json:"judged"`
	Saved           bool      `json:"saved"`
	FromSavedFilter int       `json:"from_saved_filter"`
	LastAt          time.Time `json:"last_at"`
}

// AISearchFailure is one distinct error and how many searches failed with it.
type AISearchFailure struct {
	Error  string    `json:"error"`
	Count  int       `json:"count"`
	LastAt time.Time `json:"last_at"`
}
