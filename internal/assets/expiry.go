package assets

// Detection verifies the current date; it never selects a separate effective date.
func domainExpiryVerification(current, detected, status any) string {
	if current == nil {
		return "unknown"
	}
	if status != "succeeded" || detected == nil {
		return "pending"
	}
	if current == detected {
		return "matched"
	}
	return "conflict"
}
