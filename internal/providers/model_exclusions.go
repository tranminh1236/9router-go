package providers

import (
	json "encoding/json/v2"
	"strings"
)

// IndexModelExclusions normalizes saved selection filters without changing
// the storage buckets an operator uses to edit them.
func IndexModelExclusions(rows map[string]string) map[string]map[string]bool {
	indexed := make(map[string]map[string]bool, len(rows))
	for bucket, raw := range rows {
		var ids []string
		if err := json.Unmarshal([]byte(raw), &ids); err != nil {
			continue
		}
		canonical := ResolveAlias(bucket)
		alias := GetProviderAlias(canonical)
		set := indexed[canonical]
		if set == nil {
			set = make(map[string]bool, len(ids))
		}
		for _, id := range ids {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			set[id] = true
			// Accept qualification by the stored bucket, canonical ID or published
			// alias only. An unrelated or different legacy prefix stays literal.
			for _, key := range []string{bucket, canonical, alias} {
				if bare, ok := strings.CutPrefix(id, key+"/"); key != "" && ok && bare != "" {
					set[bare] = true
				}
			}
		}
		if len(set) != 0 {
			indexed[bucket], indexed[canonical], indexed[alias] = set, set, set
		}
	}
	return indexed
}

// ModelExcluded checks the persisted provider buckets for a model. A wildcard
// applies only to its own provider, including the qualified spelling Go
// already accepts. Other entries are exact IDs, even when they contain '*'.
func ModelExcluded(buckets map[string]map[string]bool, model string, keys ...string) bool {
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
