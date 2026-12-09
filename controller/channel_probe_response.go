package controller

import (
	"bytes"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

type probeTextPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}
type probeResponseEnvelope struct {
	Type       string          `json:"type"`
	Status     string          `json:"status"`
	Delta      any             `json:"delta"`
	StopReason string          `json:"stop_reason"`
	Content    []probeTextPart `json:"content"`
	Output     []struct {
		Content []probeTextPart `json:"content"`
	} `json:"output"`
	Response *probeResponseEnvelope `json:"response"`
	Choices  []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text    string `json:"text"`
				Thought bool   `json:"thought"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
}

// Only the final answer is graded. Reasoning text, partial streams and an HTTP
// 200 without a successful terminal event cannot establish a quality verdict.
func channelProbeAnswer(body []byte) (string, bool) {
	var text strings.Builder
	var finalText string
	complete, truncated := false, false
	consume := func(raw []byte) {
		var event probeResponseEnvelope
		if common.Unmarshal(raw, &event) != nil {
			return
		}
		outerType := event.Type
		if outerType == "response.completed" {
			complete = true
		}
		if outerType == "error" || outerType == "response.failed" || outerType == "response.incomplete" {
			truncated = true
		}
		if event.Response != nil {
			event = *event.Response
		}
		if event.Type == "error" || event.Status == "failed" || event.Status == "incomplete" {
			truncated = true
		}
		if event.Type == "message_stop" || event.Type == "response.completed" || event.Status == "completed" {
			complete = true
		}
		if event.StopReason == "max_tokens" {
			truncated = true
		}
		if event.StopReason == "end_turn" || event.StopReason == "stop_sequence" {
			complete = true
		}
		if event.Type == "response.output_text.delta" {
			if delta, ok := event.Delta.(string); ok {
				text.WriteString(delta)
			}
		}
		if delta, ok := event.Delta.(map[string]any); ok {
			if event.Type == "content_block_delta" && delta["type"] == "text_delta" {
				if value, ok := delta["text"].(string); ok {
					text.WriteString(value)
				}
			}
			if delta["stop_reason"] == "max_tokens" {
				truncated = true
			}
			if delta["stop_reason"] == "end_turn" || delta["stop_reason"] == "stop_sequence" {
				complete = true
			}
		}
		var final strings.Builder
		for _, part := range event.Content {
			if part.Type == "text" {
				final.WriteString(part.Text)
			}
		}
		for _, output := range event.Output {
			for _, part := range output.Content {
				if part.Type == "output_text" || part.Type == "text" {
					final.WriteString(part.Text)
				}
			}
		}
		for _, choice := range event.Choices {
			text.WriteString(choice.Delta.Content)
			final.WriteString(choice.Message.Content)
			if choice.FinishReason != nil {
				if *choice.FinishReason == "stop" {
					complete = true
				} else if *choice.FinishReason != "" {
					truncated = true
				}
			}
		}
		for _, candidate := range event.Candidates {
			for _, part := range candidate.Content.Parts {
				if !part.Thought {
					text.WriteString(part.Text)
				}
			}
			if candidate.FinishReason == "STOP" {
				complete = true
			} else if candidate.FinishReason != "" {
				truncated = true
			}
		}
		if final.Len() > 0 {
			finalText = final.String()
		}
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		consume(trimmed)
	} else {
		for line := range bytes.SplitSeq(body, []byte{'\n'}) {
			line = bytes.TrimSpace(line)
			if !bytes.HasPrefix(line, []byte("data:")) {
				continue
			}
			data := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
			if bytes.Equal(data, []byte("[DONE]")) {
				complete = true
				continue
			}
			consume(data)
		}
	}
	if finalText != "" {
		return strings.TrimSpace(finalText), complete && !truncated
	}
	return strings.TrimSpace(text.String()), complete && !truncated
}
