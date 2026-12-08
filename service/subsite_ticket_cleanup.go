package service

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

type subsiteTicketAttachmentCleanupHandler struct{}

func (subsiteTicketAttachmentCleanupHandler) Type() string {
	return "subsite_ticket_attachment_cleanup"
}
func (subsiteTicketAttachmentCleanupHandler) Enabled() bool           { return true }
func (subsiteTicketAttachmentCleanupHandler) Interval() time.Duration { return time.Hour }
func (subsiteTicketAttachmentCleanupHandler) NewPayload() any         { return nil }
func (subsiteTicketAttachmentCleanupHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return
	}
	defer release()
	if err := model.CleanupPendingSubsiteTicketAttachments(ctx, time.Now().UTC()); err != nil {
		failSystemTask(task, runnerID, err)
		return
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, nil, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}
func init() { RegisterSystemTaskHandler(subsiteTicketAttachmentCleanupHandler{}) }
