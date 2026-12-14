package document

import (
	"bytes"
	"encoding/json"
	"sort"
)

// metaPatch is a parsed partial meta payload: updates are shallow-merged into
// the stored object and removed keys are deleted from it.
type metaPatch struct {
	updates json.RawMessage
	removed []string
}

// parseMetaPatch splits a JSON object into non-null values to merge and keys
// whose value is null, which delete the stored key.
func parseMetaPatch(raw json.RawMessage) (metaPatch, error) {
	patch := metaPatch{updates: json.RawMessage(`{}`), removed: []string{}}
	if len(raw) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return patch, nil
	}
	var incoming map[string]json.RawMessage
	if err := json.Unmarshal(raw, &incoming); err != nil {
		return metaPatch{}, err
	}
	updates := map[string]json.RawMessage{}
	for k, v := range incoming {
		if isJSONNull(v) {
			patch.removed = append(patch.removed, k)
			continue
		}
		updates[k] = v
	}
	encoded, err := json.Marshal(updates)
	if err != nil {
		return metaPatch{}, err
	}
	patch.updates = encoded
	sort.Strings(patch.removed)
	return patch, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return string(bytes.TrimSpace(raw)) == "null"
}
