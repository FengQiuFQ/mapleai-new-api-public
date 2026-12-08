package service

import "encoding/json"

func verificationFieldsMatch(fields map[string]json.RawMessage, names ...string) bool {
	if len(fields) != len(names) {
		return false
	}
	for _, name := range names {
		if raw, ok := fields[name]; !ok || string(raw) == "null" {
			return false
		}
	}
	return true
}
