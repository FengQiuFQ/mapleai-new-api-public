package service

import (
	"crypto/rand"
	"fmt"
	"sync"

	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type cyberRealtimeRequest struct {
	key, eventID, responseID string
	counted                  bool
}

type cyberRealtimeState struct {
	mu       sync.Mutex
	next     uint64
	requests []cyberRealtimeRequest
}

// InitCyberPolicyRealtime runs before either socket reader starts.
func InitCyberPolicyRealtime(c *gin.Context) {
	c.Set("cyber_realtime", &cyberRealtimeState{})
}

// PrepareCyberPolicyRealtimeRequest correlates enabled creates without changing
// their business fields or replacing a caller's event ID.
func PrepareCyberPolicyRealtimeRequest(c *gin.Context, payload []byte) ([]byte, error) {
	policy := system_setting.GetGroupDisplay(cyberPolicyRouteGroup(c)).CyberPolicy
	if policy == nil || !policy.Enabled || gjson.GetBytes(payload, "type").String() != "response.create" {
		return payload, nil
	}
	value, ok := c.Get("cyber_realtime")
	if !ok {
		return payload, nil
	}
	event := gjson.GetBytes(payload, "event_id")
	eventID := event.String()
	if !event.Exists() {
		eventID = "evt_" + rand.Text()
		var err error
		payload, err = sjson.SetBytes(payload, "event_id", eventID)
		if err != nil {
			return nil, err
		}
	}
	state := value.(*cyberRealtimeState)
	state.mu.Lock()
	defer state.mu.Unlock()
	state.next++
	if len(eventID) > 128 {
		eventID = ""
	}
	// Keep recent correlation bounded on long-lived connections.
	if len(state.requests) == 128 {
		copy(state.requests, state.requests[1:])
		state.requests = state.requests[:127]
	}
	state.requests = append(state.requests, cyberRealtimeRequest{key: fmt.Sprintf("request:%d", state.next), eventID: eventID})
	return payload, nil
}

func cyberPolicyRealtimeTurn(c *gin.Context, payload []byte, created bool) string {
	value, ok := c.Get("cyber_realtime")
	if !ok {
		return c.GetString("cyber_response_id")
	}
	state := value.(*cyberRealtimeState)
	state.mu.Lock()
	defer state.mu.Unlock()
	responseID := gjson.GetBytes(payload, "response.id").String()
	if responseID == "" {
		responseID = gjson.GetBytes(payload, "response_id").String()
	}
	eventID := gjson.GetBytes(payload, "error.event_id").String()
	for i := range state.requests {
		request := &state.requests[i]
		if (eventID != "" && eventID == request.eventID) || (responseID != "" && responseID == request.responseID) {
			if !created {
				request.counted = true
			}
			return request.key
		}
	}
	if created && responseID != "" && len(responseID) <= 128 {
		for i := range state.requests {
			request := &state.requests[i]
			if request.responseID == "" && !request.counted {
				request.responseID = responseID
				request.key = "response:" + responseID
				return request.key
			}
		}
		key := "response:" + responseID
		if len(state.requests) == 128 {
			copy(state.requests, state.requests[1:])
			state.requests = state.requests[:127]
		}
		state.requests = append(state.requests, cyberRealtimeRequest{key: key, responseID: responseID})
		return key
	}
	// A rejection without correlation is not evidence against a newer request.
	return ""
}
