package model

import "time"

// AgentMessage is a message to a session on a Remote Runner that its host has
// not taken yet.
type AgentMessage struct {
	ID        string    `json:"id"`
	SessionID string    `json:"-"`
	Text      string    `json:"text"`
	ImageIDs  []string  `json:"image_ids"`
	CreatedAt time.Time `json:"created_at"`
}

// What became of a stored message.
const (
	MessageDelivered = "delivered"
	MessageWithdrawn = "withdrawn"
	MessageFailed    = "failed"
)
