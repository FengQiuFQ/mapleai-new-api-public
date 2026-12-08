package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/backup/urlvalidator"
	"github.com/QuantumNous/new-api/pkg/chanshui"
)

// The client validates DNS again at dial time and never forwards the audit
// submission body across a redirect. Tests supply a local RoundTripper.
func newChannelQualityClient() *http.Client {
	client := urlvalidator.NewSafeHTTPClient(urlvalidator.OutboundPolicy{}, urlvalidator.HTTPClientOptions{Timeout: 30 * time.Second, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 20 * time.Second})
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

type channelQualityHandler struct{}

func (channelQualityHandler) Type() string            { return "channel_quality_audit" }
func (channelQualityHandler) Enabled() bool           { return true }
func (channelQualityHandler) Interval() time.Duration { return 30 * time.Second }
func (channelQualityHandler) NewPayload() any         { return nil }
func (channelQualityHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return
	}
	defer release()
	client := newChannelQualityClient()
	defer client.CloseIdleConnections()
	processed := 0
	for processed < 16 && ctx.Err() == nil {
		plan, err := model.ClaimDueChannelQualityPlan(ctx, common.GetTimestamp())
		if err != nil {
			failSystemTask(task, runnerID, err)
			return
		}
		if plan == nil {
			break
		}
		if err := runChannelQualityPlan(ctx, client, plan); err != nil {
			failSystemTask(task, runnerID, err)
			return
		}
		processed++
	}
	if ctx.Err() != nil {
		failSystemTask(task, runnerID, ctx.Err())
		return
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, map[string]int{"processed": processed}, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}

func init() { RegisterSystemTaskHandler(channelQualityHandler{}) }

func channelQualityUpstream(ctx context.Context, channel *model.Channel, cfg chanshui.Config) (string, string, error) {
	if !model.SupportsChannelQualityAudit(channel) {
		return "", "", errors.New("quality plans require a single directly configured API key")
	}
	base := strings.TrimSpace(channel.GetBaseURL())
	if base == "" && channel.Type >= 0 && channel.Type < len(constant.ChannelBaseURLs) {
		base = constant.ChannelBaseURLs[channel.Type]
	}
	u, err := url.Parse(base)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", "", errors.New("the audit target needs a public HTTPS upstream address")
	}
	normalized, err := urlvalidator.ValidateOutboundURL(ctx, base, urlvalidator.OutboundPolicy{})
	if err != nil {
		return "", "", errors.New("the audit target needs a public HTTPS upstream address")
	}
	protocol := cfg.Protocol
	if protocol == "auto" && channel.Type == constant.ChannelTypeAnthropic {
		protocol = "anthropic"
	}
	return normalized, protocol, nil
}

// runChannelQualityPlan ports the reference create→poll→decide flow. The
// non-idempotent POST is preceded by durable intent; unknown submissions are
// retired as unknown rather than resubmitted on restart.
func runChannelQualityPlan(ctx context.Context, client *http.Client, plan *model.ChannelQualityPlan) error {
	state, err := plan.AuditState()
	if err != nil {
		return err
	}
	now := time.Now()
	finish := func(status, message string, data map[string]any, secret string) error {
		started := now
		report := map[string]any{"provider": chanshui.ProviderChanshui}
		fingerprint, channelIdentity := "", ""
		if state != nil {
			started = state.StartedAt
			fingerprint, channelIdentity = state.KeyFingerprint, state.ChannelIdentity
			report["audit_id"], report["expires_at"], report["skipped"] = state.ID, state.ExpiresAt, state.Skipped
		}
		if data != nil {
			report["model"], report["verdict"], report["probes"], report["audit_status"] = data["model"], data["verdict"], data["probes"], data["status"]
			if remoteStatus, _ := data["status"].(string); remoteStatus == "done" || remoteStatus == "partial" {
				decision := chanshui.Decision{Status: "unknown", Reason: "The audit policy changed while the audit was running"}
				if cfg, e := plan.Config(); e == nil && state != nil && state.DecisionConfigHash == chanshui.DecisionConfigHash(plan.Model, cfg) {
					decision = chanshui.EvaluateStopCondition(plan.Model, cfg, data)
				}
				report["decision"] = decision
				status, message = decision.Status, decision.Reason
			}
		}
		raw, err := common.Marshal(chanshui.Redact(report, secret, fingerprint))
		if err != nil {
			return err
		}
		message = string([]rune(message)[:min(len([]rune(message)), 512)])
		result := &model.ChannelQualityResult{Status: status, Message: message, Report: model.ChannelQualityJSON(raw), StartedAt: started.Unix(), FinishedAt: common.GetTimestamp()}
		if err := model.FinishChannelQualityPlan(ctx, plan, channelIdentity, result); err != nil {
			return err
		}
		if result.Status == "audit_fail" {
			CloseActiveWebSocketsForChannel(plan.ChannelID, ChannelDisabledCloseReason)
		}
		return nil
	}
	if state != nil {
		if state.ID == "" || now.Unix() >= state.ExpiresAt {
			return finish("unknown", "The previous audit submission is uncertain or expired; it was not resubmitted", nil, "")
		}
		poll, err := chanshui.PollURL(state.ServiceURL, state.PollURL, state.ID)
		if err != nil {
			return finish("unknown", "The audit poll address changed origin", nil, "")
		}
		code, headers, data, requestErr := chanshui.Exchange(ctx, client, http.MethodGet, poll, nil)
		if code == http.StatusTooManyRequests || code == http.StatusServiceUnavailable {
			return model.DeferChannelQualityPlan(ctx, plan, chanshui.RetryAfter(headers.Get("Retry-After")))
		}
		if requestErr != nil || code >= 500 {
			return model.DeferChannelQualityPlan(ctx, plan, time.Minute)
		}
		if code != http.StatusOK {
			return finish("unknown", fmt.Sprintf("Audit polling returned HTTP %d", code), nil, "")
		}
		id, _ := data["id"].(string)
		status, _ := data["status"].(string)
		if id != state.ID || !channelQualityStatusKnown(status) {
			return finish("unknown", "The audit response has an unknown task or status", nil, "")
		}
		if status == "queued" || status == "running" {
			state.Status = status
			if err := model.StoreChannelQualityState(ctx, plan, state); err != nil {
				return err
			}
			return model.DeferChannelQualityPlan(ctx, plan, time.Minute)
		}
		secret := ""
		if channel, e := model.GetMainChannelByID(plan.ChannelID, true); e == nil {
			secret = channel.Key
		}
		return finish("unknown", "The audit has ended", data, secret)
	}
	cfg, err := plan.Config()
	if err != nil {
		return finish("unknown", "The quality plan configuration is invalid", nil, "")
	}
	channel, err := model.GetMainChannelByID(plan.ChannelID, true)
	if err != nil {
		return finish("unknown", "The configured channel is unavailable", nil, "")
	}
	upstream, protocol, err := channelQualityUpstream(ctx, channel, cfg)
	if err != nil {
		return finish("unknown", err.Error(), nil, "")
	}
	allowed, err := model.ReserveChannelQualityCreate(ctx, time.Minute)
	if err != nil {
		return err
	}
	if !allowed {
		return model.DeferChannelQualityPlan(ctx, plan, time.Minute)
	}
	sections := any("all")
	if len(cfg.Sections) > 0 {
		sections = cfg.Sections
	}
	body, err := common.Marshal(map[string]any{"base_url": upstream, "api_key": channel.Key, "model": plan.Model, "protocol": protocol, "timeout": cfg.Timeout, "sections": sections})
	if err != nil {
		return err
	}
	state = &chanshui.State{Status: "submitting", ServiceURL: cfg.BaseURL, StartedAt: now, ExpiresAt: now.Add(24 * time.Hour).Unix(), KeyFingerprint: chanshui.Fingerprint(channel.Key), ChannelIdentity: model.ChannelQualityIdentity(channel), DecisionConfigHash: chanshui.DecisionConfigHash(plan.Model, cfg)}
	if err := model.StoreChannelQualityState(ctx, plan, state); err != nil {
		return err
	}
	code, headers, data, requestErr := chanshui.Exchange(ctx, client, http.MethodPost, strings.TrimRight(cfg.BaseURL, "/")+"/api/v1/audits", body)
	if code == http.StatusTooManyRequests || code == http.StatusServiceUnavailable {
		delay := chanshui.RetryAfter(headers.Get("Retry-After"))
		if err := model.DelayChannelQualityCreate(ctx, delay); err != nil {
			return err
		}
		if code == http.StatusServiceUnavailable {
			return finish("unknown", "The audit submission result is uncertain; this run was not resubmitted", nil, channel.Key)
		}
		if err := model.StoreChannelQualityState(ctx, plan, nil); err != nil {
			return err
		}
		return model.DeferChannelQualityPlan(ctx, plan, delay)
	}
	if requestErr != nil || code != http.StatusAccepted {
		return finish("unknown", "The audit submission result is uncertain; this run was not resubmitted", nil, channel.Key)
	}
	id, _ := data["id"].(string)
	poll, _ := data["poll_url"].(string)
	expires, _ := data["expires_at"].(float64)
	status, _ := data["status"].(string)
	pollURL, err := chanshui.PollURL(cfg.BaseURL, poll, id)
	if err != nil || expires <= float64(now.Unix()) || expires > float64(now.Add(25*time.Hour).Unix()) || !channelQualityStatusKnown(status) {
		return finish("unknown", "The audit submission did not return a valid task; this run was not resubmitted", nil, channel.Key)
	}
	state.ID, state.PollURL, state.ExpiresAt, state.Status = id, pollURL, int64(expires), status
	state.Skipped = chanshui.Redact(data["skipped"], channel.Key, "")
	if err := model.StoreChannelQualityState(ctx, plan, state); err != nil {
		return err
	}
	return model.DeferChannelQualityPlan(ctx, plan, time.Minute)
}

func channelQualityStatusKnown(status string) bool {
	switch status {
	case "queued", "running", "done", "partial", "error", "failed":
		return true
	default:
		return false
	}
}
