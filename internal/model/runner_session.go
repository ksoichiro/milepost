package model

import "strings"

// SessionTokenPrefix starts the token of an agent session on a runner.
const SessionTokenPrefix = "mpst_"

// IsSessionToken tells a session token from the other kinds by its form. It does
// not say that the token is valid.
func IsSessionToken(token string) bool { return strings.HasPrefix(token, SessionTokenPrefix) }
