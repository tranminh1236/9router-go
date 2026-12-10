package handlerutil

import "strings"

// BuildSystemoneURL joins a saved host override with the registry path
// without doubling a "/v1" or "/v1/systemone" the host already includes
// (upstream buildSystemoneUrl). An override with no registry path keeps the
// lane's "/systemone" suffix; one that already names the endpoint is used
// as-is.
func BuildSystemoneURL(override, cfgURL, cfgPath string) string {
	base := strings.TrimRight(strings.TrimSpace(override), "/")
	if base == "" {
		return cfgURL
	}
	if strings.HasSuffix(base, "/systemone") {
		return base
	}
	if cfgPath == "" {
		return base + "/systemone"
	}
	path := strings.TrimRight(cfgPath, "/")
	if strings.HasSuffix(base, path) {
		return base
	}
	prefix := path[:strings.LastIndex(path, "/")]
	if prefix != "" && strings.HasSuffix(base, prefix) {
		return base + path[len(prefix):]
	}
	return base + path
}
