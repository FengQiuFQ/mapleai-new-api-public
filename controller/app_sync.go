package controller

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func appSyncResult(c *gin.Context, result any, err error) {
	if err == nil {
		common.ApiSuccess(c, result)
		return
	}
	status, code := http.StatusInternalServerError, "sync_unavailable"
	switch {
	case errors.Is(err, model.ErrAppSyncInvalid):
		status, code = http.StatusBadRequest, "sync_invalid_request"
	case errors.Is(err, model.ErrAppSyncForbidden):
		status, code = http.StatusForbidden, "sync_forbidden"
	case errors.Is(err, model.ErrAppSyncDisabled):
		status, code = http.StatusConflict, "sync_not_enabled"
	case errors.Is(err, model.ErrAppSyncTooLarge):
		status, code = http.StatusRequestEntityTooLarge, "sync_item_too_large"
	case errors.Is(err, model.ErrAppSyncQuota):
		status, code = http.StatusForbidden, "sync_quota_exceeded"
	case errors.Is(err, model.ErrAppSyncConflict):
		status, code = http.StatusConflict, "sync_conflict"
	case errors.Is(err, model.ErrAppSyncCursor):
		status, code = http.StatusConflict, "sync_cursor_expired"
		result = gin.H{"reset_required": true}
	default:
		err = errors.New("Cloud sync operation failed")
	}
	common.ApiErrorStatus(c, status, err, gin.H{"code": code, "data": result})
}

func GetAppSyncState(c *gin.Context) {
	result, err := model.GetAppSyncState(c.Request.Context(), c.GetInt("id"), service.SubsiteTenantID(c.Request.Context()))
	appSyncResult(c, result, err)
}

func ListAppSyncItems(c *gin.Context) {
	limit := model.AppSyncMaxItems
	if raw, exists := c.GetQuery("limit"); exists {
		var err error
		limit, err = strconv.Atoi(raw)
		if err != nil {
			appSyncResult(c, nil, model.ErrAppSyncInvalid)
			return
		}
	}
	result, err := model.ListAppSyncItems(c.Request.Context(), c.GetInt("id"), service.SubsiteTenantID(c.Request.Context()), c.Query("kind"), c.Query("since"), limit)
	appSyncResult(c, result, err)
}

func PutAppSyncItem(c *gin.Context) {
	var input struct {
		BaseRev *int64 `json:"base_rev"`
		Blob    string `json:"blob"`
		Deleted bool   `json:"deleted"`
	}
	if !appSyncBind(c, &input) {
		return
	}
	if input.BaseRev == nil {
		appSyncResult(c, nil, model.ErrAppSyncInvalid)
		return
	}
	result, err := model.PutAppSyncItem(c.Request.Context(), c.GetInt("id"), service.SubsiteTenantID(c.Request.Context()), c.Param("kind"), c.Param("id"), *input.BaseRev, input.Blob, input.Deleted)
	appSyncResult(c, result, err)
}

func SetAppSyncKeyCheck(c *gin.Context) {
	var input struct {
		KeyCheck string `json:"key_check"`
	}
	if !appSyncBind(c, &input) {
		return
	}
	result, err := model.SetAppSyncKeyCheck(c.Request.Context(), c.GetInt("id"), service.SubsiteTenantID(c.Request.Context()), input.KeyCheck)
	appSyncResult(c, result, err)
}

func ClearAppSync(c *gin.Context) {
	result, err := model.ClearAppSync(c.Request.Context(), c.GetInt("id"), service.SubsiteTenantID(c.Request.Context()))
	appSyncResult(c, result, err)
}

func appSyncBind(c *gin.Context, input any) bool {
	err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, int64(base64.StdEncoding.EncodedLen(model.AppSyncMaxBlobBytes)+1024)), input)
	if err == nil {
		return true
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		appSyncResult(c, nil, model.ErrAppSyncTooLarge)
	} else {
		appSyncResult(c, nil, model.ErrAppSyncInvalid)
	}
	return false
}
