package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type CaptureSettings struct {
	SmallRequestEnabled  bool    `json:"small_request_enabled"`
	Enabled              bool    `json:"enabled"`
	ID1DiagnosticEnabled bool    `json:"id1_diagnostic_enabled"`
	DiagnosticUserIDs    []int64 `json:"diagnostic_user_ids"`
	QuotaMiB             int64   `json:"quota_mib"`
	RetentionDays        int     `json:"retention_days"`
	Revision             int64   `json:"revision"`
}

func (c CaptureSettings) Config() requestcapture.Config {
	return requestcapture.Config{Enabled: c.Enabled, ID1DiagnosticEnabled: c.ID1DiagnosticEnabled, DiagnosticUserIDs: c.DiagnosticUserIDs, QuotaMiB: c.QuotaMiB, RetentionDays: c.RetentionDays}
}

var captureManager atomic.Pointer[requestcapture.Manager]
var captureRuntime struct {
	sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func GetRequestCaptureManager() *requestcapture.Manager { return captureManager.Load() }

func GetCaptureSettings(ctx context.Context) (CaptureSettings, error) {
	v := CaptureSettings{QuotaMiB: 1024, RetentionDays: 7, DiagnosticUserIDs: []int64{}}
	var row model.RequestCaptureSetting
	err := model.DB.WithContext(ctx).First(&row, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	if err = common.Unmarshal([]byte(row.Payload), &v); err != nil {
		return v, err
	}
	v.Revision = row.Revision
	return v, v.Config().Validate()
}

var ErrCaptureSettingChanged = errors.New("capture settings changed; refresh before saving")

func SaveCaptureSettings(ctx context.Context, v CaptureSettings) error {
	if err := v.Config().Validate(); err != nil {
		return err
	}
	if (v.Enabled || v.ID1DiagnosticEnabled) && GetRequestCaptureManager() == nil {
		return errors.New("capture storage requires a unique MAPLE_CAPTURE_INSTANCE")
	}
	if v.Revision < 0 {
		return ErrCaptureSettingChanged
	}
	expected := v.Revision
	v.Revision++
	raw, err := common.Marshal(v)
	if err != nil {
		return err
	}
	err = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if expected == 0 {
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.RequestCaptureSetting{ID: 1, Revision: 1, Payload: string(raw)})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrCaptureSettingChanged
			}
			return nil
		}
		result := tx.Model(&model.RequestCaptureSetting{}).Where("id = ? AND revision = ?", 1, expected).Updates(map[string]any{"revision": v.Revision, "payload": string(raw)})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrCaptureSettingChanged
		}
		return nil
	})
	if err == nil {
		if r := GetSmallRequestRecorder(); r != nil {
			r.ApplyEnabled(v.SmallRequestEnabled)
		}
		if m := GetRequestCaptureManager(); m != nil {
			m.ApplyConfig(v.Config())
		}
	}
	return err
}

// An explicit stable slot owns on-disk retention across process restarts. An
// unconfigured instance stays off and does not create a payload directory.
func StartRequestCapture(ctx context.Context) error {
	captureRuntime.Lock()
	defer captureRuntime.Unlock()
	slot := strings.TrimSpace(os.Getenv("MAPLE_CAPTURE_INSTANCE"))
	if slot == "" {
		return nil
	}
	if filepath.Base(slot) != slot || slot == "." || slot == ".." || len(slot) > 96 {
		return errors.New("invalid capture instance identifier")
	}
	if GetRequestCaptureManager() != nil {
		return errors.New("capture runtime is already started")
	}
	ctx, cancelRuntime := context.WithCancel(ctx)
	started := false
	defer func() {
		if !started {
			cancelRuntime()
		}
	}()
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	cfg, err := GetCaptureSettings(readCtx)
	cancel()
	if err != nil {
		return err
	}
	dir := strings.TrimSpace(os.Getenv("DATA_DIR"))
	if dir == "" {
		dir = "./data"
	}
	m, err := requestcapture.NewWithOperationLease(&model.RequestCaptureStore{DB: model.DB}, filepath.Join(dir, "request-captures", slot), cfg.Config(), common.EnterMaintenanceOperation)
	if err != nil {
		return err
	}
	if !captureManager.CompareAndSwap(nil, m) {
		m.Close()
		return errors.New("capture runtime is already started")
	}
	done := make(chan struct{})
	captureRuntime.cancel, captureRuntime.done = cancelRuntime, done
	go func() {
		defer func() {
			m.Close()
			captureManager.CompareAndSwap(m, nil)
			cancelRuntime()
			close(done)
		}()
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				func() {
					passCtx, release, e := common.EnterMaintenanceOperation(ctx)
					if e != nil {
						return
					}
					defer release()
					readCtx, stop := context.WithTimeout(passCtx, 2*time.Second)
					defer stop()
					next, e := GetCaptureSettings(readCtx)
					if e == nil {
						m.ApplyConfig(next.Config())
					}
				}()
			}
		}
	}()
	started = true
	return nil
}

// StopRequestCapture waits for queued payload and metadata writes to finish.
// Shutdown retains the database process lock when this wait times out.
func StopRequestCapture(ctx context.Context) error {
	captureRuntime.Lock()
	cancel, done := captureRuntime.cancel, captureRuntime.done
	captureRuntime.Unlock()
	if done == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
