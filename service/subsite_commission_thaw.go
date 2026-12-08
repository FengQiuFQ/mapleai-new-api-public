package service

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const SubsiteCommissionThawTaskType = "subsite_commission_thaw"

type subsiteCommissionThawTask struct{}

func init()                                               { RegisterSystemTaskHandler(subsiteCommissionThawTask{}) }
func (subsiteCommissionThawTask) Type() string            { return SubsiteCommissionThawTaskType }
func (subsiteCommissionThawTask) Interval() time.Duration { return time.Minute }
func (subsiteCommissionThawTask) NewPayload() any         { return nil }
func (subsiteCommissionThawTask) Enabled() bool {
	if model.DB == nil {
		return false
	}
	rows, err := model.ListMatureSubsiteCommissionSites(context.Background(), 0, time.Now().UTC())
	return err != nil || len(rows) > 0
}

// Frozen ledger rows own retry after a failed or interrupted pass. A single
// site's error does not starve other tenants; each thaw remains an atomic CAS
// under its wallet/site locks, including concurrent transfer and refund work.
func RunSubsiteCommissionThawPass(ctx context.Context, now time.Time) error {
	var failures []error
	for after := 0; ; {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		sites, err := model.ListMatureSubsiteCommissionSites(ctx, after, now)
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		for _, siteID := range sites {
			if err := ctx.Err(); err != nil {
				return errors.Join(append(failures, err)...)
			}
			if err := model.ThawSubsiteCommission(ctx, siteID, now); err != nil {
				failures = append(failures, err)
			}
		}
		if len(sites) < 100 {
			return errors.Join(failures...)
		}
		after = sites[len(sites)-1]
	}
}

func (subsiteCommissionThawTask) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := RunSubsiteCommissionThawPass(ctx, time.Now().UTC()); err != nil {
		failSystemTask(task, runnerID, errors.New("Subsite commission thaw pass failed"))
		return
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, map[string]any{"progress": 100}, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}
