package helper

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
)

const (
	maxResponsesJSONDocuments = 16
	maxResponsesJSONBytes     = 16 << 20
)

// splitResponsesJSONDocuments repairs only concatenated, complete, typed
// Responses objects. Malformed JSON, missing event types and oversized input
// remain unchanged so the protocol handler retains its normal error policy.
func splitResponsesJSONDocuments(data string) []string {
	if len(data) > maxResponsesJSONBytes || !strings.Contains(data, "}") {
		return nil
	}
	// Avoid validating the common, single-object SSE payload a second time.
	mayHaveDocuments := false
	for closing := range len(data) {
		if data[closing] != '}' {
			continue
		}
		next := strings.TrimLeft(data[closing+1:], " \t\r\n")
		if strings.HasPrefix(next, "{") {
			mayHaveDocuments = true
			break
		}
	}
	if !mayHaveDocuments {
		return nil
	}

	var documents []string
	for remaining := strings.TrimSpace(data); remaining != ""; {
		if remaining[0] != '{' || len(documents) == maxResponsesJSONDocuments {
			return nil
		}
		depth, end := 0, 0
		quoted, escaped := false, false
		for i := range len(remaining) {
			b := remaining[i]
			if quoted {
				if escaped {
					escaped = false
				} else if b == '\\' {
					escaped = true
				} else if b == '"' {
					quoted = false
				}
				continue
			}
			switch b {
			case '"':
				quoted = true
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					end = i + 1
				}
			}
			if end != 0 {
				break
			}
		}
		if end == 0 {
			return nil
		}
		document := remaining[:end]
		var envelope struct {
			Type string `json:"type"`
		}
		if err := common.UnmarshalJsonStr(document, &envelope); err != nil || strings.TrimSpace(envelope.Type) == "" || strings.ContainsAny(envelope.Type, "\r\n") {
			return nil
		}
		documents = append(documents, document)
		remaining = strings.TrimSpace(remaining[end:])
	}
	if len(documents) < 2 {
		return nil
	}
	return documents
}
