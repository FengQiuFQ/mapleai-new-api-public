package controller

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

//go:embed app_share.html
var appSharePageSource string

var appSharePage = template.Must(template.New("share").Parse(appSharePageSource))

func appContentDecode(c *gin.Context, target any, limit int64) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	body, err := io.ReadAll(c.Request.Body)
	if trimmed := bytes.TrimSpace(body); err == nil && (len(trimmed) == 0 || trimmed[0] != '{') {
		err = model.ErrAppShareInput
	}
	if err == nil {
		var fields map[string]common.RawMessage
		err = common.Unmarshal(body, &fields)
		if err == nil {
			allowed := make(map[string]bool)
			shape := reflect.TypeOf(target).Elem()
			for i := range shape.NumField() {
				name, _, _ := strings.Cut(shape.Field(i).Tag.Get("json"), ",")
				allowed[name] = true
			}
			for name := range fields {
				if !allowed[name] {
					err = model.ErrAppShareInput
					break
				}
			}
		}
		if err == nil {
			err = common.Unmarshal(body, target)
		}
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		status, code := http.StatusBadRequest, "invalid_request"
		if errors.As(err, &tooLarge) {
			status, code = http.StatusRequestEntityTooLarge, "request_too_large"
		}
		common.ApiErrorStatus(c, status, common.NewMessage("Invalid request body"), gin.H{"code": code})
		return false
	}
	return true
}

func appShareActor(c *gin.Context) (int, int, bool) {
	c.Header("Cache-Control", "no-store")
	identity, ok := middleware.GetSessionAuthIdentity(c)
	_, machine := model.ParseAccessTokenSessionID(identity.SessionID)
	tenantID := service.SubsiteTenantID(c.Request.Context())
	if !ok || machine || c.GetBool("use_access_token") || identity.UserID != c.GetInt("id") || identity.SubsiteID != tenantID {
		common.ApiErrorStatus(c, http.StatusUnauthorized, common.NewMessage("Please sign in again"), gin.H{"code": "session_expired"})
		return 0, 0, false
	}
	return tenantID, identity.UserID, true
}

func appContentError(c *gin.Context, err error) {
	status, code := http.StatusInternalServerError, "app_content_failed"
	message := common.NewMessage("Please try again later.")
	switch {
	case errors.Is(err, model.ErrAppShareInput), errors.Is(err, model.ErrAppReleaseInput):
		status, code, message = http.StatusBadRequest, "invalid_request", common.NewMessage(err.Error())
	case errors.Is(err, model.ErrAppShareLimit):
		status, code, message = http.StatusTooManyRequests, "share_limit_reached", common.NewMessage(err.Error())
		c.Header("Retry-After", "60")
	case errors.Is(err, model.ErrAppShareCountLimit):
		status, code, message = http.StatusConflict, "share_count_limit", common.NewMessage(err.Error())
	case errors.Is(err, model.ErrAppReleaseConflict):
		status, code, message = http.StatusConflict, "revision_conflict", common.NewMessage(err.Error())
	case errors.Is(err, model.ErrAppReleaseUnconfigured):
		status, code, message = http.StatusServiceUnavailable, "release_not_configured", common.NewMessage(err.Error())
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, code, message = http.StatusNotFound, "share_unavailable", common.NewMessage("Share is no longer available")
	}
	common.ApiErrorStatus(c, status, message, gin.H{"code": code})
}

func appShareURL(c *gin.Context, id string) string {
	origin := strings.TrimSuffix(system_setting.ServerAddress, "/")
	if tenant, ok := service.SubsiteTenantFromContext(c.Request.Context()); ok {
		origin = "https://" + tenant.Domain
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		// A relative link remains usable without reflecting an untrusted Host.
		return "/s/" + id
	}
	return parsed.Scheme + "://" + parsed.Host + "/s/" + id
}

func CreateAppShare(c *gin.Context) {
	tenantID, userID, ok := appShareActor(c)
	if !ok {
		return
	}
	var input model.AppShareInput
	if !appContentDecode(c, &input, model.AppShareMaxBodyBytes) {
		return
	}
	row, err := model.CreateAppShare(c.Request.Context(), tenantID, userID, input)
	if err != nil {
		appContentError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"id": row.ID, "url": appShareURL(c, row.ID), "expires_at": row.ExpiresAt})
}

func ListAppShares(c *gin.Context) {
	tenantID, userID, ok := appShareActor(c)
	if !ok {
		return
	}
	rows, err := model.ListAppShares(c.Request.Context(), tenantID, userID)
	if err != nil {
		appContentError(c, err)
		return
	}
	data := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		data = append(data, gin.H{"id": row.ID, "title": row.Title, "url": appShareURL(c, row.ID), "created_at": row.CreatedAt, "expires_at": row.ExpiresAt, "views": row.Views})
	}
	common.ApiSuccess(c, data)
}

func RevokeAppShare(c *gin.Context) {
	tenantID, userID, ok := appShareActor(c)
	if !ok {
		return
	}
	if err := model.RevokeAppShare(c.Request.Context(), tenantID, userID, c.Param("id")); err != nil {
		appContentError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func PublicAppShare(c *gin.Context) {
	c.Header("Cache-Control", "no-store, max-age=0")
	c.Header("Pragma", "no-cache")
	c.Header("X-Robots-Tag", "noindex, nofollow, noarchive")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Cross-Origin-Opener-Policy", "same-origin")
	nonceBytes := make([]byte, 24)
	if _, err := rand.Read(nonceBytes); err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	nonce := base64.RawStdEncoding.EncodeToString(nonceBytes)
	c.Header("Content-Security-Policy", "default-src 'none'; object-src 'none'; style-src 'nonce-"+nonce+"'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
	data := struct {
		Nonce, Title, SiteName, Lang, Subtitle, UserLabel, AssistantLabel, Unavailable string
		Messages                                                                       []model.AppShareMessage
	}{Nonce: nonce, SiteName: "MapleAI", Lang: "zh-CN", Subtitle: "只读会话分享", UserLabel: "用户", AssistantLabel: "助手", Unavailable: "分享已失效"}
	if strings.HasPrefix(strings.ToLower(c.GetHeader("Accept-Language")), "en") {
		data.Lang, data.Subtitle, data.UserLabel, data.AssistantLabel, data.Unavailable = "en", "Shared conversation · Read only", "User", "Assistant", "Share is no longer available"
	}
	if tenant, ok := service.SubsiteTenantFromContext(c.Request.Context()); ok && tenant.SiteName != "" {
		data.SiteName = tenant.SiteName
	}
	row, messages, err := model.ReadPublicAppShare(c.Request.Context(), service.SubsiteTenantID(c.Request.Context()), c.Param("id"))
	status := http.StatusOK
	if err != nil {
		status = http.StatusNotFound
		data.Title = data.Unavailable
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			status = http.StatusServiceUnavailable
			data.Title = "请稍后重试"
			if data.Lang == "en" {
				data.Title = "Please try again later"
			}
		}
	} else {
		data.Title, data.Messages = row.Title, messages
	}
	var output bytes.Buffer
	if err := appSharePage.Execute(&output, data); err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Data(status, "text/html; charset=utf-8", output.Bytes())
}
