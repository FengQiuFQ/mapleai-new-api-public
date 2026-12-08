package service

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
)

// BuildTaskPluginView converts a persisted task into the deliberately narrow
// public shape permitted at JavaScript plugin boundaries.
func BuildTaskPluginView(task *model.Task) (dto.TaskView, error) {
	createdAt := task.CreatedAt
	if createdAt == 0 {
		createdAt = task.SubmitTime
	}
	view := dto.TaskView{
		TaskID:     task.TaskID,
		Platform:   string(task.Platform),
		Status:     string(task.Status),
		Progress:   task.Progress,
		FailReason: MapleScrubMessage(task.FailReason),
		CreatedAt:  createdAt,
		UpdatedAt:  task.UpdatedAt,
		FinishedAt: task.FinishTime,
	}
	if task.Status == model.TaskStatusFailure {
		view.FailReason = MapleFuseReplacement(http.StatusBadGateway).Message
		return view, nil
	}
	if len(task.Data) > 0 {
		if err := common.Unmarshal(task.Data, &view.Data); err != nil {
			return dto.TaskView{}, err
		}
		view.Data = replacePrivateTaskID(view.Data, task.PrivateData.UpstreamTaskID, task.TaskID)
	}
	return view, nil
}

// MapleProjectNativeTaskReply retains the presenter's task containers and
// successful entries. A failed entry may publish only its host-owned identity,
// terminal state and fixed error; unknown presenter diagnostics are discarded.
func MapleProjectNativeTaskReply(value any, tasks []*model.Task) any {
	byID := make(map[string]*model.Task, len(tasks))
	for _, task := range tasks {
		byID[task.TaskID] = task
	}
	if wrapper, ok := value.(map[string]any); ok {
		if _, wrapped := wrapper["__status"]; wrapped {
			projected := make(map[string]any, len(wrapper))
			for key, member := range wrapper {
				projected[key] = member
			}
			projected["__body"] = MapleProjectNativeTaskReply(wrapper["__body"], tasks)
			return projected
		}
	}
	if projected, found := mapleNativeTaskEntries(value, byID); found {
		return projected
	}
	// Presenters without an identifiable task record still answer with the
	// real terminal lifecycle instead of an uncorrelated generic error.
	entries := make([]any, 0, len(tasks))
	for _, task := range tasks {
		entry, _ := mapleNativeTaskEntries(map[string]any{"task_id": task.TaskID}, byID)
		entries = append(entries, entry)
	}
	if len(entries) == 1 {
		return entries[0]
	}
	return entries
}

func mapleNativeTaskEntries(value any, tasks map[string]*model.Task) (any, bool) {
	switch object := value.(type) {
	case []any:
		entries := make([]any, 0, len(object))
		for _, member := range object {
			if projected, found := mapleNativeTaskEntries(member, tasks); found {
				entries = append(entries, projected)
			}
		}
		return entries, len(entries) > 0
	case map[string]any:
		for _, idKey := range []string{"task_id", "taskId", "id", "job_id", "request_id"} {
			id, _ := object[idKey].(string)
			if task := tasks[id]; task != nil {
				if task.Status != model.TaskStatusFailure {
					return value, true
				}
				pub := MapleFuseReplacement(http.StatusBadGateway)
				entry := map[string]any{idKey: task.TaskID, "error": map[string]any{"code": pub.Code, "message": pub.Message}}
				stateFound := false
				for _, key := range []string{"status", "task_status", "state"} {
					if state, exists := object[key]; exists {
						text, _ := state.(string)
						switch strings.ToLower(text) {
						case "failed", "failure", "fail", "error", "cancelled", "canceled":
							entry[key] = text
						default:
							entry[key] = string(task.Status)
						}
						stateFound = true
					}
				}
				if !stateFound {
					entry["status"] = string(task.Status)
				}
				for _, key := range []string{"fail_reason", "message", "reason"} {
					if _, exists := object[key]; exists {
						entry[key] = pub.Message
					}
				}
				return entry, true
			}
		}
		projected := make(map[string]any)
		for _, key := range []string{"data", "tasks", "results", "items", "result", "output", "response"} {
			if member, found := mapleNativeTaskEntries(object[key], tasks); found {
				projected[key] = member
			}
		}
		if len(projected) == 0 {
			return nil, false
		}
		if code, _ := object["code"].(string); code == "success" {
			projected["code"] = "success"
		}
		if _, exists := object["message"]; exists {
			projected["message"] = ""
		}
		return projected, true
	}
	return nil, false
}

// replacePrivateTaskID rewrites exact private IDs only in known task-ID fields.
// Map keys and opaque strings, including URLs containing the ID, are preserved.
func replacePrivateTaskID(value any, privateTaskID, publicTaskID string) any {
	if privateTaskID == "" || privateTaskID == publicTaskID {
		return value
	}
	switch typed := value.(type) {
	case []any:
		replaced := make([]any, len(typed))
		for index, item := range typed {
			replaced[index] = replacePrivateTaskID(item, privateTaskID, publicTaskID)
		}
		return replaced
	case map[string]any:
		replaced := make(map[string]any, len(typed))
		for key, item := range typed {
			if (key == "id" || key == "task_id" || key == "taskId") && item == privateTaskID {
				replaced[key] = publicTaskID
				continue
			}
			replaced[key] = replacePrivateTaskID(item, privateTaskID, publicTaskID)
		}
		return replaced
	default:
		return value
	}
}
