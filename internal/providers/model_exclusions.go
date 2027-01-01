package providers

import "strings"

// ModelExcluded checks the persisted provider buckets for a model. A wildcard
// applies only to its own provider, including the qualified spelling Go
// already accepts. Other entries are exact IDs, even when they contain '*'.
func ModelExcluded[V bool | struct{}](buckets map[string]map[string]V, model string, keys ...string) bool {
	_, bare, _ := strings.Cut(model, "/")
	for _, bucket := range keys {
		if bucket == "" {
			continue
		}
		set := buckets[bucket]
		if set == nil {
			continue
		}
		if _, ok := set["*"]; ok {
			return true
		}
		if _, ok := set[model]; ok {
			return true
		}
		if _, ok := set[bare]; bare != "" && ok {
			return true
		}
		for _, prefix := range keys {
			if prefix == "" {
				continue
			}
			if _, ok := set[prefix+"/*"]; ok {
				return true
			}
			if _, ok := set[prefix+"/"+model]; ok {
				return true
			}
		}
	}
	return false
}
