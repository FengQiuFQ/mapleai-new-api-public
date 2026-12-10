package helper

import (
	"bufio"
	"strings"

	"github.com/MoeForge/moego/ojson"
)

// streamSSEFrames adapts the reference frame parser to providers that omit the
// blank separator after a complete JSON data line. Partial JSON is joined at an
// event boundary, with a bound on the whole frame as well as each scanner line.
type streamSSEFrames struct {
	limit   int
	event   string
	data    strings.Builder
	hasData bool
	depth   int
	quoted  bool
	escaped bool
}

func (p *streamSSEFrames) add(line string, emit func(string) bool) (bool, error) {
	if line == "" {
		return p.finish(emit), nil
	}
	if strings.HasPrefix(line, ":") {
		return true, nil
	}
	if event, ok := strings.CutPrefix(line, "event:"); ok {
		// Some relays glue the next named event to an unfinished prior event.
		// Keep the prior data separate so an error cannot become JSON suffix.
		if p.hasData && !p.finish(emit) {
			return false, nil
		}
		p.event = strings.TrimSpace(event)
		return true, nil
	}
	data, ok := strings.CutPrefix(line, "data:")
	if !ok {
		if strings.TrimSpace(line) == "[DONE]" {
			if !p.finish(emit) {
				return false, nil
			}
			return emit("[DONE]"), nil
		}
		return true, nil
	}
	data = strings.TrimSpace(data)
	if data == "[DONE]" {
		if !p.finish(emit) {
			return false, nil
		}
		return emit(data), nil
	}
	if p.data.Len()+len(data)+1 > p.limit {
		return false, bufio.ErrTooLong
	}
	if !p.hasData && data != "" && (ojson.Valid(data) || (data[0] != '{' && data[0] != '[')) {
		payload := p.withEvent(data)
		p.event = ""
		return emit(payload), nil
	}
	if p.hasData {
		p.data.WriteByte('\n')
	}
	p.hasData = true
	p.data.WriteString(data)
	closed := false
	for i := range len(data) {
		b := data[i]
		if p.quoted {
			if p.escaped {
				p.escaped = false
			} else if b == '\\' {
				p.escaped = true
			} else if b == '"' {
				p.quoted = false
			}
			continue
		}
		switch b {
		case '"':
			p.quoted = true
		case '{', '[':
			p.depth++
		case '}', ']':
			p.depth--
			if p.depth == 0 {
				closed = true
			}
		}
	}
	if closed && p.depth == 0 && !p.quoted {
		// A balanced invalid payload is a complete provider error/document,
		// rather than the prefix of the next data line (e.g. [DONE]extra).
		return p.finish(emit), nil
	}
	return true, nil
}

func (p *streamSSEFrames) finish(emit func(string) bool) bool {
	data := strings.TrimSpace(p.data.String())
	p.data.Reset()
	p.hasData, p.quoted, p.escaped = false, false, false
	p.depth = 0
	payload := p.withEvent(data)
	p.event = ""
	return payload == "" || emit(payload)
}

func (p *streamSSEFrames) withEvent(data string) string {
	if p.event == "" || data == "" || data == "[DONE]" || !ojson.Valid(data) || !ojson.Parse(data).IsObject() {
		return data
	}
	if kind := ojson.Get(data, "type"); kind.String() != "" {
		return data
	}
	patched, err := ojson.Set(data, "type", p.event)
	if err == nil {
		return patched
	}
	return data
}

// IsStreamHeartbeat identifies wire keepalives that carry no generated output.
func IsStreamHeartbeat(data string) bool {
	if parsed := ojson.Parse(data); parsed.IsObject() && len(parsed.Map()) == 0 && ojson.Valid(data) {
		return true
	}
	switch ojson.Get(data, "type").String() {
	case "ping", "response.created", "response.in_progress", "response.queued":
		return true
	}
	return false
}

// IsStreamFirstResponse excludes protocol metadata and failed/empty events from
// first-token timing. It does not filter forwarding or change idle deadlines.
func IsStreamFirstResponse(data string) bool {
	if IsStreamHeartbeat(data) || !ojson.Valid(data) {
		return false
	}
	root := ojson.Parse(data)
	if !root.IsObject() || (root.Get("error").Exists() && root.Get("error").Type != ojson.Null) ||
		(root.Get("response.error").Exists() && root.Get("response.error").Type != ojson.Null) {
		return false
	}
	kind := root.Get("type").String()
	switch kind {
	case "error", "response.failed", "response.error", "response.cancelled", "response.canceled",
		"message_start", "message_delta", "message_stop", "content_block_stop":
		return false
	case "content_block_start":
		return streamDeltaHasOutput(root.Get("content_block"))
	case "content_block_delta":
		return streamDeltaHasOutput(root.Get("delta"))
	}
	if choices := root.Get("choices"); choices.IsArray() {
		for _, choice := range choices.Array() {
			if streamDeltaHasOutput(choice.Get("delta")) || streamDeltaHasOutput(choice.Get("message")) || streamValueHasOutput(choice.Get("text")) {
				return true
			}
		}
		return false
	}
	if strings.HasPrefix(kind, "response.") {
		switch {
		case strings.HasSuffix(kind, ".delta"):
			return streamValueHasOutput(root.Get("delta"))
		case kind == "response.image_generation_call.partial_image":
			return streamValueHasOutput(root.Get("partial_image_b64"))
		case kind == "response.output_item.added" || kind == "response.output_item.done":
			return streamDeltaHasOutput(root.Get("item"))
		case kind == "response.content_part.added" || kind == "response.content_part.done":
			return streamDeltaHasOutput(root.Get("part"))
		case kind == "response.completed" || kind == "response.done" || kind == "response.incomplete":
			for _, item := range root.Get("response.output").Array() {
				if streamDeltaHasOutput(item) {
					return true
				}
			}
		case strings.HasSuffix(kind, ".done"):
			return streamDeltaHasOutput(root)
		}
		return false
	}
	if candidates := root.Get("candidates"); candidates.IsArray() {
		for _, candidate := range candidates.Array() {
			for _, part := range candidate.Get("content.parts").Array() {
				if streamDeltaHasOutput(part) || streamValueHasOutput(part.Get("functionCall")) || streamValueHasOutput(part.Get("inlineData.data")) {
					return true
				}
			}
		}
		return false
	}
	if streamDeltaHasOutput(root) {
		return true
	}
	if root.Get("usage").Exists() || root.Get("usageMetadata").Exists() {
		return false
	}
	// Other adapters have provider-specific output shapes. Preserve their
	// existing first-event timing once a nonempty valid document arrives.
	return len(root.Map()) > 0
}

func streamDeltaHasOutput(delta ojson.Result) bool {
	for _, path := range []string{"content", "text", "thinking", "reasoning_content", "reasoning", "reasoning_summary", "refusal", "transcript", "audio.data", "audio.transcript", "tool_calls", "function_call", "function.name", "function.arguments", "name", "arguments", "input", "partial_json"} {
		if streamValueHasOutput(delta.Get(path)) {
			return true
		}
	}
	return false
}

func streamValueHasOutput(value ojson.Result) bool {
	switch {
	case value.IsArray():
		for _, item := range value.Array() {
			if streamValueHasOutput(item) {
				return true
			}
		}
		return false
	case value.IsObject():
		return streamDeltaHasOutput(value)
	case value.Type == ojson.String:
		return value.String() != ""
	default:
		return false
	}
}
