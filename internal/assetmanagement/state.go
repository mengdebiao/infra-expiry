// Package assetmanagement owns the civil-date management rule shared by requests and jobs.
package assetmanagement

const (
	Active   = "active"
	Retiring = "retiring"
	Archived = "archived"
)

// Effective derives automatic archival strictly after the registered expiry day.
// Unknown expiry is represented by an empty string. Dates are validated YYYY-MM-DD values.
func Effective(stored, expiry, businessToday string) string {
	if stored == Retiring && expiry != "" && expiry < businessToday {
		return Archived
	}
	return stored
}

// SQL returns the same rule for SQL snapshots. Arguments are trusted expressions,
// never request input; businessToday is normally a bound parameter.
func SQL(stored, expiry, businessToday string) string {
	return "CASE WHEN " + stored + "='retiring' AND " + expiry + " IS NOT NULL AND " + expiry + "!='' AND " + expiry + "<" + businessToday + " THEN 'archived' ELSE " + stored + " END"
}
