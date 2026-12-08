package service

import (
	"errors"
	"net/http"
	"testing"

	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/assert"
	"github.com/tidwall/gjson"
)

func TestMapleErrorPrivacyIgnoresSuccessScanSwitch(t *testing.T) {
	mapleShieldTestSetup(t)
	for _, enabled := range []bool{false, true} {
		system_setting.GetMapleShieldSetting().Enabled = enabled
		for _, event := range []string{
			`{"type":"error","event_id":"evt_1","status":429,"error":{"code":"rate_limit_exceeded","message":"retry later","cause":{"raw":"operator-secret"}},"debug":{"body":"operator-secret"}}`,
			`{"type":"error","error":{"code":"RATE_LIMITED","message":"retry later"},"debug":"operator-secret"}`,
			`{"type":"error","response_id":"resp_cancelled","error":{"code":"response_rejected","message":"Not in replies","event_id":"evt_input"},"debug":"operator-secret"}`,
			`{"type":"response.failed","sequence_number":3,"response":{"id":"resp_1","status":"failed","error":{"message":"temporary failure"},"usage":{"input_tokens":2,"output_tokens":0,"debug":"operator-secret"},"metadata":{"raw":"operator-secret"}},"headers":{"Authorization":"operator-secret"}}`,
		} {
			body := MapleGuardWSMessage(nil, []byte(event))
			assert.NotContains(t, string(body), "operator-secret", "enabled=%v", enabled)
			assert.True(t, gjson.ValidBytes(body))
			if gjson.Get(event, "response_id").Exists() {
				assert.Equal(t, "resp_cancelled", gjson.GetBytes(body, "response_id").String())
				assert.Equal(t, "evt_input", gjson.GetBytes(body, "error.event_id").String())
				assert.Equal(t, "UPSTREAM_ERROR", gjson.GetBytes(body, "error.code").String(), "a provider cannot claim a host requestplugin code")
			}
			if gjson.Get(event, "type").String() == "response.failed" {
				assert.Equal(t, "resp_1", gjson.GetBytes(body, "response.id").String())
				assert.Equal(t, int64(2), gjson.GetBytes(body, "response.usage.input_tokens").Int())
				assert.True(t, gjson.GetBytes(body, "response.usage.output_tokens").Exists())
			}
		}
		task := &taskdto.TaskError{Code: "invalid_request", Message: "prompt is required", StatusCode: http.StatusBadRequest,
			LocalError: true, NoRetry: true, Error: errors.New("operator-secret"), Data: map[string]any{"cause": "operator-secret"}}
		public := MapleSanitizeTaskError(task)
		assert.Equal(t, "prompt is required", public.Message)
		assert.Equal(t, http.StatusBadRequest, public.StatusCode)
		assert.True(t, public.NoRetry)
		assert.Nil(t, public.Data)
		assert.Nil(t, public.Error)
		assert.NotNil(t, task.Error, "the raw diagnostic remains available internally")
		stopped := MapleSanitizeTaskError(&taskdto.TaskError{Code: "response_rejected", Message: "Not in replies (code: reply.blocked)", StatusCode: http.StatusBadRequest, LocalError: true})
		assert.Equal(t, "response_rejected", stopped.Code)
		assert.Equal(t, "Not in replies (code: reply.blocked)", stopped.Message)
	}
}

func TestMapleProviderErrorCodesDoNotGrantLocalProvenance(t *testing.T) {
	mapleShieldTestSetup(t)
	system_setting.GetMapleShieldSetting().Enabled = false
	for _, code := range []string{"INVALID_REQUEST", "RATE_LIMITED", "request_rejected", "response_rejected", "request_plugin_failed"} {
		event := []byte(`{"type":"error","status":400,"error":{"code":"` + code + `","message":"group balance is 73 credits"}}`)
		ws := MapleGuardWSMessage(nil, event)
		assert.NotContains(t, string(ws), "73 credits", code)
		_, body := MapleSanitizeErrorBody(nil, types.RelayFormatOpenAI, http.StatusBadRequest, event)
		assert.NotContains(t, string(body), "73 credits", code)
		frame, _ := MapleStreamErrorReplacement(nil, types.RelayFormatOpenAIResponses, append(append([]byte("data: "), event...), []byte("\n\n")...))
		assert.NotContains(t, string(frame), "73 credits", code)
	}
}

func TestMapleFailedTaskProjectionDropsRawSnapshots(t *testing.T) {
	mapleShieldTestSetup(t)
	system_setting.GetMapleShieldSetting().Enabled = false
	task := &model.Task{
		TaskID: "task_public", Status: model.TaskStatusFailure,
		FailReason: "request failed at https://operator.invalid/path?key=sk-private-0123456789",
		Data:       []byte(`{"cause":{"body":"operator-secret"}}`),
	}
	view, err := BuildTaskPluginView(task)
	assert.NoError(t, err)
	assert.Equal(t, task.TaskID, view.TaskID)
	assert.Equal(t, string(model.TaskStatusFailure), view.Status)
	assert.Nil(t, view.Data)
	assert.NotContains(t, view.FailReason, "operator.invalid")
	assert.NotContains(t, view.FailReason, "sk-private")
	public := &taskdto.TaskDto{
		TaskID: task.TaskID, Status: string(task.Status), ChannelId: 9, FailReason: task.FailReason,
		Data: task.Data, Properties: map[string]any{"operator": "operator-secret"},
		ResultURL: "https://operator.invalid/secret", AdminInfo: &taskdto.TaskAdminInfo{RequestID: "raw"},
		RootInfo: &taskdto.TaskRootInfo{UpstreamTaskID: "private-id"},
	}
	MapleProjectUserTask(public)
	assert.Equal(t, task.TaskID, public.TaskID)
	assert.Equal(t, 0, public.ChannelId)
	assert.Nil(t, public.Data)
	assert.Nil(t, public.Properties)
	assert.Empty(t, public.ResultURL)
	assert.Nil(t, public.AdminInfo)
	assert.Nil(t, public.RootInfo)
	assert.NotEmpty(t, task.Data, "projection must preserve the stored diagnostic")
}
