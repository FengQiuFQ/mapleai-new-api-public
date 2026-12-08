package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Capture tables contain metadata only. Body parts stay in the instance-owned
// private directory and never enter the application's databases or log store.
type RequestCaptureTask struct {
	ID         string    `gorm:"primaryKey;type:varchar(36)"`
	InstanceID string    `gorm:"type:varchar(36);index:idx_capture_task_instance_time,priority:1"`
	CreatedAt  time.Time `gorm:"index:idx_capture_task_instance_time,priority:2"`
	Data       string    `gorm:"type:text"`
}

type RequestCaptureRecord struct {
	ID              string `gorm:"primaryKey;type:varchar(36)"`
	TaskID          string `gorm:"type:varchar(36);index:idx_capture_record_task_time,priority:1"`
	RequestID       string `gorm:"type:varchar(128);index"`
	ClientRequestID string `gorm:"type:varchar(128)"`
	SessionID       string `gorm:"type:varchar(256)"`
	ThreadID        string `gorm:"type:varchar(256)"`
	IsError         bool
	Finished        bool
	CreatedAt       time.Time `gorm:"index:idx_capture_record_task_time,priority:2"`
	Data            string    `gorm:"type:text"`
}

// A normalized lookup avoids database-specific JSON expansion. In particular,
// nil, null or malformed legacy attempt lists never break request-ID searches.
type RequestCaptureLookup struct {
	RecordID string `gorm:"primaryKey;type:varchar(36)"`
	Value    string `gorm:"primaryKey;type:varchar(256);index"`
}

type RequestCaptureSetting struct {
	ID       int `gorm:"primaryKey"`
	Revision int64
	Payload  string `gorm:"type:text"`
}

func RequestCaptureMigrationModels() []any {
	return []any{&RequestCaptureTask{}, &RequestCaptureRecord{}, &RequestCaptureLookup{}, &RequestCaptureSetting{}}
}

type RequestCaptureStore struct{ DB *gorm.DB }

var _ requestcapture.Store = (*RequestCaptureStore)(nil)

func capturePage(limit, offset int) (int, int) {
	return min(max(limit, 1), 100), max(offset, 0)
}

func captureNotFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return sql.ErrNoRows
	}
	return err
}

func (s *RequestCaptureStore) SaveTask(ctx context.Context, task *requestcapture.Task) error {
	raw, err := common.Marshal(task)
	if err != nil {
		return err
	}
	row := RequestCaptureTask{ID: task.ID, InstanceID: task.InstanceID, CreatedAt: task.CreatedAt, Data: string(raw)}
	return s.DB.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"data"})}).Create(&row).Error
}

func (s *RequestCaptureStore) Task(ctx context.Context, instance, id string) (*requestcapture.Task, error) {
	var row RequestCaptureTask
	if err := s.DB.WithContext(ctx).Where("instance_id = ? AND id = ?", instance, id).First(&row).Error; err != nil {
		return nil, captureNotFound(err)
	}
	var out requestcapture.Task
	if err := common.Unmarshal([]byte(row.Data), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *RequestCaptureStore) Tasks(ctx context.Context, instance string, limit, offset int) ([]requestcapture.Task, error) {
	limit, offset = capturePage(limit, offset)
	var rows []RequestCaptureTask
	if err := s.DB.WithContext(ctx).Where("instance_id = ?", instance).Order("created_at DESC, id DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]requestcapture.Task, 0, len(rows))
	for _, row := range rows {
		var task requestcapture.Task
		if err := common.Unmarshal([]byte(row.Data), &task); err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	return out, nil
}

func (s *RequestCaptureStore) SaveRecord(ctx context.Context, r *requestcapture.Record) error {
	raw, err := common.Marshal(r)
	if err != nil {
		return err
	}
	row := RequestCaptureRecord{ID: r.ID, TaskID: r.TaskID, RequestID: r.RequestID, ClientRequestID: r.ClientRequestID, SessionID: r.SessionID, ThreadID: r.ThreadID, IsError: r.IsError, Finished: r.FinishedAt != nil, CreatedAt: r.CreatedAt, Data: string(raw)}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"request_id", "client_request_id", "session_id", "thread_id", "is_error", "finished", "data"})}).Create(&row).Error; err != nil {
			return err
		}
		if err := tx.Where("record_id = ?", r.ID).Delete(&RequestCaptureLookup{}).Error; err != nil {
			return err
		}
		seen := map[string]bool{}
		lookups := make([]RequestCaptureLookup, 0, len(r.Attempts))
		for _, attempt := range r.Attempts {
			id := attempt.UpstreamRequestID
			if id != "" && len(id) <= 256 && !seen[id] {
				lookups = append(lookups, RequestCaptureLookup{RecordID: r.ID, Value: id})
				seen[id] = true
			}
		}
		if len(lookups) > 0 {
			return tx.CreateInBatches(lookups, 100).Error
		}
		return nil
	})
}

func decodeCaptureRecord(raw string) (*requestcapture.Record, error) {
	var fields map[string]json.RawMessage
	if err := common.Unmarshal([]byte(raw), &fields); err != nil {
		return nil, err
	}
	attempts := fields["attempts"]
	delete(fields, "attempts")
	base, err := common.Marshal(fields)
	if err != nil {
		return nil, err
	}
	var out requestcapture.Record
	if err = common.Unmarshal(base, &out); err != nil {
		return nil, err
	}
	var entries []json.RawMessage
	if common.Unmarshal(attempts, &entries) == nil {
		for _, entry := range entries {
			var attempt requestcapture.Attempt
			if len(entry) > 0 && entry[0] == '{' && common.Unmarshal(entry, &attempt) == nil {
				out.Attempts = append(out.Attempts, attempt)
			}
		}
	}
	return &out, nil
}

func (s *RequestCaptureStore) Record(ctx context.Context, task, id string) (*requestcapture.Record, error) {
	var row RequestCaptureRecord
	if err := s.DB.WithContext(ctx).Where("task_id = ? AND id = ?", task, id).First(&row).Error; err != nil {
		return nil, captureNotFound(err)
	}
	return decodeCaptureRecord(row.Data)
}

func (s *RequestCaptureStore) Records(ctx context.Context, task, rid string, onlyErrors bool, limit, offset int) ([]requestcapture.Record, error) {
	limit, offset = capturePage(limit, offset)
	query := s.DB.WithContext(ctx).Model(&RequestCaptureRecord{}).Where("task_id = ?", task)
	if rid != "" {
		sub := s.DB.Model(&RequestCaptureLookup{}).Select("record_id").Where("value = ?", rid)
		query = query.Where("(request_id = ? OR client_request_id = ? OR session_id = ? OR thread_id = ? OR id IN (?))", rid, rid, rid, rid, sub)
	}
	if onlyErrors {
		query = query.Where("is_error = ? AND finished = ?", true, true)
	}
	var rows []RequestCaptureRecord
	if err := query.Order("created_at DESC, id DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]requestcapture.Record, 0, len(rows))
	for _, row := range rows {
		r, err := decodeCaptureRecord(row.Data)
		if err != nil {
			return nil, err
		}
		r.Parts = nil
		r.Attempts = nil
		r.Usage = nil
		out = append(out, *r)
	}
	return out, nil
}

func (s *RequestCaptureStore) DeleteRecord(ctx context.Context, task, id string) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row RequestCaptureRecord
		if err := tx.Where("task_id = ? AND id = ?", task, id).First(&row).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		if err := tx.Where("record_id = ?", id).Delete(&RequestCaptureLookup{}).Error; err != nil {
			return err
		}
		return tx.Where("task_id = ? AND id = ?", task, id).Delete(&RequestCaptureRecord{}).Error
	})
}

func (s *RequestCaptureStore) DeleteTask(ctx context.Context, instance, id string) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row RequestCaptureTask
		if err := tx.Where("instance_id = ? AND id = ?", instance, id).First(&row).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		sub := tx.Model(&RequestCaptureRecord{}).Select("id").Where("task_id = ?", id)
		if err := tx.Where("record_id IN (?)", sub).Delete(&RequestCaptureLookup{}).Error; err != nil {
			return err
		}
		if err := tx.Where("task_id = ?", id).Delete(&RequestCaptureRecord{}).Error; err != nil {
			return err
		}
		return tx.Where("instance_id = ? AND id = ?", instance, id).Delete(&RequestCaptureTask{}).Error
	})
}
