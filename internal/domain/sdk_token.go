package domain

import "time"

// SDKToken is the metadata for an environment-scoped SDK credential.
type SDKToken struct {
	ID            string
	EnvironmentID string
	Name          string
	CreatedAt     time.Time
}
