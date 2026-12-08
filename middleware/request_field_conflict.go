package middleware

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// Relay request controls must have one meaning for the route selector, billing
// expressions, typed DTOs and an upstream receiving the original body. JSON
// path readers take the first duplicate while DTO decoders usually take the last.
// Only protocol control objects are inspected; free-form tool arguments, input
// documents and message content keep their own JSON semantics.
var relayControlFields = map[string]string{
	"model": "model", "group": "group", "service_tier": "service_tier", "speed": "speed",
	"reasoning": "reasoning", "reasoning_effort": "reasoning_effort", "output_config": "output_config", "thinking": "thinking",
	"max_tokens": "max_tokens", "max_completion_tokens": "max_completion_tokens", "max_output_tokens": "max_output_tokens",
	"stream": "stream", "stream_options": "stream_options", "background": "background", "store": "store",
	"n": "n", "size": "size", "quality": "quality", "parameters": "parameters",
	"generationconfig": "generationConfig", "generation_config": "generation_config",
	"generatecontentrequest": "generateContentRequest",
	"response":               "response", "session": "session", "type": "type", "event_id": "event_id", "stream_id": "stream_id", "generate": "generate",
}

var relayNestedControlFields = map[string]map[string]string{
	"reasoning":         {"effort": "effort"},
	"output_config":     {"effort": "effort"},
	"thinking":          {"type": "type", "budget_tokens": "budget_tokens"},
	"generationConfig":  {"maxoutputtokens": "maxOutputTokens", "candidatecount": "candidateCount", "thinkingconfig": "thinkingConfig"},
	"generation_config": {"max_output_tokens": "max_output_tokens", "candidate_count": "candidate_count", "thinking_config": "thinking_config"},
	"thinkingConfig":    {"thinkingbudget": "thinkingBudget", "thinkinglevel": "thinkingLevel"},
	"thinking_config":   {"thinking_budget": "thinking_budget", "thinking_level": "thinking_level"},
	"parameters":        {"n": "n", "samplecount": "sampleCount", "batch_size": "batch_size", "num_outputs": "num_outputs"},
}

type relayJSONControlObject struct {
	fields       map[string]string
	seen         map[string]bool
	key          string
	expectingKey bool
}

// relayRequestKeyCounter is a streaming observer of an independently validated
// JSON document. Key storage is bounded (including fully escaped known keys),
// so a large disk-cached request is never copied into memory for this check.
type relayRequestKeyCounter struct {
	objects                  []relayJSONControlObject
	inString, escaped, isKey bool
	key                      [160]byte
	keyLen                   int
	err                      error
}

func (c *relayRequestKeyCounter) Write(data []byte) (int, error) {
	if c.err != nil {
		return len(data), nil
	}
	for _, current := range data {
		if c.inString {
			if c.isKey {
				if c.keyLen < len(c.key) {
					c.key[c.keyLen] = current
				}
				c.keyLen++
			}
			if c.escaped {
				c.escaped = false
				continue
			}
			if current == '\\' {
				c.escaped = true
				continue
			}
			if current != '"' {
				continue
			}
			c.inString = false
			if c.isKey {
				object := &c.objects[len(c.objects)-1]
				object.key, object.expectingKey = "", false
				var key string
				if c.keyLen <= len(c.key) && common.Unmarshal(c.key[:c.keyLen], &key) == nil {
					canonical := object.fields[strings.ToLower(key)]
					if canonical == "" && strings.IndexFunc(key, func(char rune) bool { return char > 127 }) >= 0 {
						for _, name := range object.fields {
							if strings.EqualFold(key, name) {
								canonical = name
								break
							}
						}
					}
					if canonical != "" {
						if object.seen == nil {
							object.seen = make(map[string]bool)
						}
						if object.seen[canonical] {
							c.err = fmt.Errorf("%s must be provided once", canonical)
							return len(data), nil
						}
						object.seen[canonical], object.key = true, canonical
						if key != canonical {
							c.err = fmt.Errorf("field %s must use its documented spelling", canonical)
							return len(data), nil
						}
					}
				}
			}
			continue
		}
		switch current {
		case '"':
			c.inString = true
			c.isKey = len(c.objects) > 0 && c.objects[len(c.objects)-1].expectingKey
			if c.isKey {
				c.key[0], c.keyLen = '"', 1
			}
		case '{', '[':
			var fields map[string]string
			if current == '{' {
				if len(c.objects) == 0 {
					fields = relayControlFields
				} else if parent := &c.objects[len(c.objects)-1]; parent.fields != nil {
					if parent.key == "response" || parent.key == "session" || parent.key == "generateContentRequest" {
						fields = relayControlFields
					} else {
						fields = relayNestedControlFields[parent.key]
					}
				}
			}
			c.objects = append(c.objects, relayJSONControlObject{fields: fields, expectingKey: current == '{'})
		case '}', ']':
			if len(c.objects) > 0 {
				c.objects = c.objects[:len(c.objects)-1]
			}
		case ',':
			if len(c.objects) > 0 {
				c.objects[len(c.objects)-1].expectingKey = true
			}
		}
	}
	return len(data), nil
}

// ValidateRelayRequestFields shares HTTP control-field semantics with each raw
// Responses WS envelope, before envelope decoding can discard duplicates.
// Callers validate the JSON syntax separately.
func ValidateRelayRequestFields(body []byte) error {
	var fields relayRequestKeyCounter
	_, _ = fields.Write(body)
	return fields.err
}
