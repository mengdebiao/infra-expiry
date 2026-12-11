// Package assetmanagement owns the expiry management rule shared by requests and jobs.
package assetmanagement

import "time"

const (
	Active   = "active"
	Retiring = "retiring"
	Archived = "archived"
)

// Effective archives retiring assets at their exact deadline.
func Effective(stored, expiry string, at time.Time) string {
	deadline, err := time.Parse(time.RFC3339Nano, expiry)
	if stored == Retiring && err == nil && !deadline.After(at) {
		return Archived
	}
	return stored
}

// SQL returns the same rule for SQL snapshots. Arguments are trusted expressions,
// never request input; at is normally a bound RFC3339 instant.
func SQL(stored, expiry, at string) string {
	return "CASE WHEN " + stored + "='retiring' AND infra_expiry_instant_expired(" + expiry + "," + at + ")=1 THEN 'archived' ELSE " + stored + " END"
}
