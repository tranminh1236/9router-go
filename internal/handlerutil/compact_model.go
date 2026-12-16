package handlerutil

import "strings"

const CompactModelHeader = "X-9router-Compact-Model"

// ValidCompactModel restricts the preference to one printable header value.
func ValidCompactModel(model string) bool {
	if len(model) > 512 || strings.Contains(model, ",") {
		return false
	}
	for i := range len(model) {
		if model[i] < ' ' || model[i] > '~' {
			return false
		}
	}
	trimmed := strings.TrimSpace(strings.ToLower(model))
	return strings.TrimSpace(strings.TrimSuffix(trimmed, "[1m]")) != ""
}
