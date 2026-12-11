package assets

import "time"

const expiryFormat = "2006-01-02T15:04:05.000000000Z"

func normalizeExpiry(value any) (string, error) {
	text, ok := value.(string)
	if !ok {
		return "", bad("Expiry must be RFC3339 with a timezone")
	}
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return "", bad("Expiry must be RFC3339 with a timezone")
	}
	return at.UTC().Format(expiryFormat), nil
}

// Detection verifies the current instant; it never selects a separate effective expiry.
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
