package controller

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	backupcore "github.com/QuantumNous/new-api/pkg/backup"
	"github.com/QuantumNous/new-api/pkg/backup/processlock"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func backupRoot(c *gin.Context) bool {
	c.Header("Cache-Control", "no-store")
	identity, ok := middleware.GetSessionAuthIdentity(c)
	_, machine := model.ParseAccessTokenSessionID(identity.SessionID)
	if !ok || machine || c.GetBool("use_access_token") || identity.SubsiteID != 0 || service.SubsiteTenantID(c.Request.Context()) != 0 || identity.UserID != c.GetInt("id") || c.GetInt("role") != common.RoleRootUser {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "Root administrator browser sign-in is required"})
		return false
	}
	return true
}
func backupError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	message := "Backup operation failed"
	var public *backupcore.Error
	if errors.As(err, &public) {
		status = public.Status
		message = public.Message
	}
	if errors.Is(err, model.ErrBackupLeaseBusy) || errors.Is(err, service.ErrBackupMaintenance) || errors.Is(err, processlock.ErrBusy) {
		status = http.StatusConflict
		message = "Another database operation is active"
	}
	if errors.Is(err, service.ErrBackupDisabled) {
		status = http.StatusServiceUnavailable
		message = "Backups are disabled in deployment settings"
	}
	if errors.Is(err, model.ErrBackupRevisionConflict) {
		status = http.StatusConflict
		message = "Backup settings changed; refresh before continuing"
	}
	c.AbortWithStatusJSON(status, gin.H{"success": false, "message": message})
}
func backupRaw(c *gin.Context) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	trimmed := bytes.TrimSpace(body)
	var fields map[string]json.RawMessage
	if err != nil || len(trimmed) == 0 || trimmed[0] != '{' || common.Unmarshal(body, &fields) != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid backup operation"))
		return nil, false
	}
	return body, true
}
func invalidBackupRequest() error {
	return &backupcore.Error{Code: "INVALID_BACKUP_REQUEST", Message: "Invalid backup operation parameters", Status: http.StatusBadRequest}
}
func backupDecode(body []byte, target any) error {
	var fields map[string]json.RawMessage
	if err := common.Unmarshal(body, &fields); err != nil {
		return err
	}
	typeOf := reflect.TypeOf(target).Elem()
	allowed := make(map[string]bool, typeOf.NumField())
	for i := range typeOf.NumField() {
		name, _, _ := strings.Cut(typeOf.Field(i).Tag.Get("json"), ",")
		allowed[name] = true
	}
	for name := range fields {
		if !allowed[name] {
			return invalidBackupRequest()
		}
	}
	return common.Unmarshal(body, target)
}
func PrepareBackupOperation(c *gin.Context) {
	if !backupRoot(c) {
		return
	}
	if _, err := service.GetBackupService(); err != nil {
		backupError(c, err)
		return
	}
	body, ok := backupRaw(c)
	if !ok {
		return
	}
	revision, err := service.BackupSettingsRevision(c.Request.Context(), c.Query("action"))
	if err != nil {
		backupError(c, err)
		return
	}
	operation, err := service.BackupManageOperation(c.Query("action"), c.Query("record_id"), revision, body)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid backup operation"))
		return
	}
	common.ApiSuccess(c, operation)
}
func GetBackupConfiguration(c *gin.Context) {
	if !backupRoot(c) {
		return
	}
	if !service.BackupEnabled() {
		common.ApiSuccess(c, gin.H{"enabled": false, "restore_allowed": false})
		return
	}
	instance, err := service.GetBackupService()
	if err != nil {
		backupError(c, err)
		return
	}
	ctx := c.Request.Context()
	s3, err := instance.GetS3Config(ctx)
	if err != nil {
		backupError(c, err)
		return
	}
	github, err := instance.GetGitHubConfig(ctx)
	if err != nil {
		backupError(c, err)
		return
	}
	schedule, err := instance.GetSchedule(ctx)
	if err != nil {
		backupError(c, err)
		return
	}
	restoreAllowed, restoreReason := service.BackupRestoreStatus()
	common.ApiSuccess(c, gin.H{"enabled": true, "restore_allowed": restoreAllowed, "restore_disabled_reason": restoreReason, "s3": s3, "s3_configured": instance.IsS3Configured(ctx), "github": github, "github_configured": instance.IsGitHubConfigured(ctx), "schedule": schedule, "encryption_key_configured": instance.EncryptionKeyConfigured(), "database_engine": model.DB.Dialector.Name()})
}
func ListBackups(c *gin.Context) {
	if !backupRoot(c) {
		return
	}
	instance, err := service.GetBackupService()
	if err != nil {
		backupError(c, err)
		return
	}
	records, err := instance.ListBackups(c.Request.Context())
	if err != nil {
		backupError(c, err)
		return
	}
	for i := range records {
		redactBackupRecord(&records[i])
	}
	common.ApiSuccess(c, records)
}
func redactBackupRecord(record *backupcore.BackupRecord) {
	if record.ErrorMsg != "" {
		record.ErrorMsg = "Backup operation failed"
	}
	if record.RestoreError != "" {
		record.RestoreError = "Restore requires operator reconciliation"
	}
}
func ExecuteBackupOperation(c *gin.Context) {
	if !backupRoot(c) {
		return
	}
	instance, err := service.GetBackupService()
	if err != nil {
		backupError(c, err)
		return
	}
	body, ok := backupRaw(c)
	if !ok {
		return
	}
	revision, err := strconv.ParseInt(c.Query("revision"), 10, 64)
	if err != nil || revision < 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid backup revision"))
		return
	}
	action, id := c.Param("action"), c.Query("record_id")
	operation, err := service.BackupManageOperation(action, id, revision, body)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid backup operation"))
		return
	}
	if middleware.RequireSecurityProof(c, operation) == nil {
		return
	}
	current, err := service.BackupSettingsRevision(c.Request.Context(), action)
	if err != nil {
		backupError(c, err)
		return
	}
	if current != revision {
		backupError(c, model.ErrBackupRevisionConflict)
		return
	}
	ctx := service.WithBackupExpectedRevision(c.Request.Context(), action, revision)
	var result any
	switch action {
	case "s3_config":
		var input backupcore.BackupS3Config
		if backupDecode(body, &input) != nil {
			err = invalidBackupRequest()
			break
		}
		result, err = instance.UpdateS3Config(ctx, input)
	case "github_config":
		var input backupcore.BackupGitHubConfig
		if backupDecode(body, &input) != nil {
			err = invalidBackupRequest()
			break
		}
		input.TokenConfigured = false
		result, err = instance.UpdateGitHubConfig(ctx, input)
	case "schedule":
		var input backupcore.BackupScheduleConfig
		if backupDecode(body, &input) != nil {
			err = invalidBackupRequest()
			break
		}
		result, err = instance.UpdateSchedule(ctx, input)
	case "test_s3":
		var input backupcore.BackupS3Config
		if backupDecode(body, &input) != nil {
			err = invalidBackupRequest()
			break
		}
		err = instance.TestS3Connection(ctx, input)
	case "test_github":
		var input backupcore.BackupGitHubConfig
		if backupDecode(body, &input) != nil {
			err = invalidBackupRequest()
			break
		}
		err = instance.TestGitHubConnection(ctx, input)
	case "create":
		var input struct {
			StorageProvider string `json:"storage_provider"`
			CriticalOnly    bool   `json:"critical_only"`
			PreserveRemote  bool   `json:"preserve_remote"`
			ExpireDays      int    `json:"expire_days"`
		}
		if backupDecode(body, &input) != nil || input.ExpireDays < 0 || input.ExpireDays > 3650 {
			err = invalidBackupRequest()
			break
		}
		result, err = instance.StartBackupWithOptions(ctx, "manual", input.ExpireDays, backupcore.BackupOptions{StorageProvider: input.StorageProvider, CriticalOnly: input.CriticalOnly, PreserveRemote: input.PreserveRemote})
	case "delete":
		if strings.TrimSpace(string(body)) != "{}" {
			err = invalidBackupRequest()
			break
		}
		err = instance.DeleteBackup(ctx, id)
	case "download":
		if strings.TrimSpace(string(body)) != "{}" {
			err = invalidBackupRequest()
			break
		}
		result, err = instance.GetBackupDownloadURL(ctx, id)
	case "restore":
		var input struct {
			ConfirmRecord string `json:"confirm_record"`
			ConfirmDigest string `json:"confirm_digest"`
			Acknowledged  bool   `json:"acknowledged"`
		}
		if !service.BackupRestoreAllowed() || backupDecode(body, &input) != nil || !input.Acknowledged || input.ConfirmRecord != id {
			err = invalidBackupRequest()
			break
		}
		record, e := instance.GetBackupRecord(ctx, id)
		if e != nil {
			err = e
			break
		}
		if input.ConfirmDigest == "" || input.ConfirmDigest != record.SHA256 {
			err = &backupcore.Error{Code: "BACKUP_ARCHIVE_CHANGED", Message: "Backup archive changed; refresh before continuing", Status: http.StatusConflict}
			break
		}
		result, err = instance.StartRestore(ctx, id)
	}
	if err != nil {
		backupError(c, err)
		return
	}
	if record, ok := result.(*backupcore.BackupRecord); ok {
		redactBackupRecord(record)
	}
	model.RecordAuditLog(c, model.AuditLog{UserId: c.GetInt("id"), ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation, Action: "backup." + action, Success: true, Content: "Backup operation accepted", Other: model.AuditOther{Op: &model.AuditOperation{Action: "backup." + action, Params: model.AuditFields{"record_id": id}}}})
	common.ApiSuccess(c, result)
}
func RegisterBackupRoutes(api *gin.RouterGroup) {
	group := api.Group("/admin/backups", middleware.RootAuth(), middleware.DisableCache())
	group.GET("/config", GetBackupConfiguration)
	group.GET("/records", ListBackups)
	group.POST("/prepare", middleware.CriticalRateLimit(), PrepareBackupOperation)
	group.POST("/execute/:action", middleware.CriticalRateLimit(), ExecuteBackupOperation)
}
