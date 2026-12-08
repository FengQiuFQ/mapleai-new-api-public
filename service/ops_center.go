package service

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const OpsCenterRetentionOption = "OpsCenterRetentionDays"

func OpsCenterRetentionDays() (int, error) {
	common.OptionMapRWMutex.RLock()
	value, exists := common.OptionMap[OpsCenterRetentionOption]
	common.OptionMapRWMutex.RUnlock()
	if !exists {
		return 7, nil
	}
	days, err := strconv.Atoi(value)
	if err != nil || days < 0 || days > 365 {
		return 0, errors.New("invalid operations retention setting")
	}
	return days, nil
}

type OpsTrafficSummary struct {
	Requests       int64 `json:"requests"`
	Success        int64 `json:"success"`
	TotalLatencyMS int64 `json:"total_latency_ms" gorm:"column:total_latency_ms"`
	TTFTSumMS      int64 `json:"ttft_sum_ms" gorm:"column:ttft_sum_ms"`
	TTFTCount      int64 `json:"ttft_count" gorm:"column:ttft_count"`
}

type OpsCenterSnapshot struct {
	Errors       model.OpsIncidentSummary `json:"errors"`
	Traffic      OpsTrafficSummary        `json:"traffic"`
	StartTime    int64                    `json:"start_time"`
	EndTime      int64                    `json:"end_time"`
	TrafficScope string                   `json:"traffic_scope"`
}

func GetOpsCenterSnapshot(ctx context.Context, filter model.OpsIncidentFilter) (*OpsCenterSnapshot, error) {
	errorsSummary, err := model.GetOpsIncidentSummary(ctx, filter)
	if err != nil {
		return nil, err
	}
	var traffic OpsTrafficSummary
	query := model.DB.WithContext(ctx).Model(&model.PerfMetric{}).
		Select("COALESCE(SUM(request_count), 0) AS requests, COALESCE(SUM(success_count), 0) AS success, COALESCE(SUM(total_latency_ms), 0) AS total_latency_ms, COALESCE(SUM(ttft_sum_ms), 0) AS ttft_sum_ms, COALESCE(SUM(ttft_count), 0) AS ttft_count").
		Where("bucket_ts >= ? AND bucket_ts <= ?", filter.StartTime, filter.EndTime)
	if filter.ModelName != "" {
		query = query.Where("model_name = ?", filter.ModelName)
	}
	if err := query.Scan(&traffic).Error; err != nil {
		return nil, err
	}
	return &OpsCenterSnapshot{Errors: errorsSummary, Traffic: traffic, StartTime: filter.StartTime, EndTime: filter.EndTime, TrafficScope: "persisted"}, nil
}

type OpsIncidentDetail struct {
	Incident *model.OpsIncident        `json:"incident"`
	Actions  []model.OpsIncidentAction `json:"actions"`
}

func GetOpsIncidentDetail(ctx context.Context, id int64) (*OpsIncidentDetail, error) {
	incident, actions, err := model.GetOpsIncident(ctx, id)
	if err != nil {
		return nil, err
	}
	return &OpsIncidentDetail{Incident: incident, Actions: actions}, nil
}

type opsIncidentCleanupHandler struct{}

func (opsIncidentCleanupHandler) Type() string { return "ops_incident_cleanup" }
func (opsIncidentCleanupHandler) Enabled() bool {
	days, err := OpsCenterRetentionDays()
	return err == nil && days > 0
}
func (opsIncidentCleanupHandler) Interval() time.Duration { return 24 * time.Hour }
func (opsIncidentCleanupHandler) NewPayload() any         { return nil }
func (opsIncidentCleanupHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return
	}
	defer release()
	days, err := OpsCenterRetentionDays()
	if err != nil {
		failSystemTask(task, runnerID, err)
		return
	}
	var deleted int64
	if days > 0 {
		cutoff := common.GetTimestamp() - int64(days)*86400
		for {
			count, err := model.DeleteOldOpsIncidentBatch(ctx, cutoff, 100)
			if err != nil {
				failSystemTask(task, runnerID, err)
				return
			}
			deleted += count
			if count == 0 {
				break
			}
			if err := model.UpdateSystemTaskState(task.TaskID, runnerID, map[string]any{"processed": deleted}); err != nil {
				logSystemTaskLockError(ctx, task, err)
				return
			}
		}
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, map[string]any{"deleted_count": deleted}, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}

func init() {
	RegisterSystemTaskHandler(opsIncidentCleanupHandler{})
}
