package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

const subsiteFulfillmentTaskType = "subsite_fulfillment"

var (
	errSubsiteManagedDNSConflict = errors.New("Subsite managed DNS configuration conflicts")
	errSubsiteProvisionConfig    = errors.New("Subsite provisioning is not configured")
)

type subsiteCloudflareDNS struct {
	zoneID  string
	token   string
	baseURL string
	client  *http.Client
}

type subsiteCloudflareRecord struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	Proxied bool   `json:"proxied"`
}

func managedSubsiteDNS() (*subsiteCloudflareDNS, error) {
	zoneID := strings.TrimSpace(os.Getenv("SUBSITE_CLOUDFLARE_ZONE_ID"))
	token := strings.TrimSpace(os.Getenv("SUBSITE_CLOUDFLARE_API_TOKEN"))
	file := strings.TrimSpace(os.Getenv("SUBSITE_CLOUDFLARE_API_TOKEN_FILE"))
	if file != "" {
		if token != "" {
			return nil, errSubsiteProvisionConfig
		}
		reader, err := os.Open(file)
		if err != nil {
			return nil, errSubsiteProvisionConfig
		}
		defer reader.Close()
		raw, err := io.ReadAll(io.LimitReader(reader, 8193))
		if err != nil || len(raw) > 8192 {
			return nil, errSubsiteProvisionConfig
		}
		token = strings.TrimSpace(string(raw))
	}
	if len(zoneID) != 32 || token == "" || len(token) > 8192 || strings.ContainsAny(token, "\r\n\x00") {
		return nil, errSubsiteProvisionConfig
	}
	if _, err := hex.DecodeString(zoneID); err != nil {
		return nil, errSubsiteProvisionConfig
	}
	return &subsiteCloudflareDNS{zoneID: zoneID, token: token, baseURL: "https://api.cloudflare.com/client/v4", client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (provider *subsiteCloudflareDNS) records(ctx context.Context, method, path string, body any) ([]subsiteCloudflareRecord, error) {
	var reader io.Reader
	if body != nil {
		raw, err := common.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, provider.baseURL+"/zones/"+provider.zoneID+"/dns_records"+path, reader)
	if err != nil {
		return nil, errSubsiteProvisionConfig
	}
	req.Header.Set("Authorization", "Bearer "+provider.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := provider.client.Do(req)
	if err != nil {
		return nil, errors.New("Subsite DNS service is unavailable")
	}
	defer resp.Body.Close()
	var result struct {
		Success bool                      `json:"success"`
		Result  []subsiteCloudflareRecord `json:"result"`
	}
	// Creation returns one object rather than an array. Its status is enough:
	// the caller always reads the record back before accepting its proof.
	if method != http.MethodGet {
		var created struct {
			Success bool `json:"success"`
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 || common.DecodeJson(io.LimitReader(resp.Body, 1<<20), &created) != nil || !created.Success {
			return nil, errors.New("Subsite DNS service is unavailable")
		}
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK || common.DecodeJson(io.LimitReader(resp.Body, 1<<20), &result) != nil || !result.Success {
		return nil, errors.New("Subsite DNS service is unavailable")
	}
	return result.Result, nil
}

func (provider *subsiteCloudflareDNS) verify(ctx context.Context, domain model.SubsiteDomain, target string, create bool) error {
	if !domain.Managed || domain.SubsiteID <= 0 || domain.Domain != model.ManagedSubsiteDomain(domain.SubsiteID) || len(domain.VerifyToken) != 64 {
		return model.ErrSubsiteInvalid
	}
	if _, err := hex.DecodeString(domain.VerifyToken); err != nil {
		return model.ErrSubsiteInvalid
	}
	target, err := NormalizeSubsiteDomain(target)
	if err != nil || target == domain.Domain {
		return errSubsiteProvisionConfig
	}
	wanted := []subsiteCloudflareRecord{
		{Type: "CNAME", Name: domain.Domain, Content: target, TTL: 1, Proxied: true},
		{Type: "TXT", Name: SubsiteDNSVerifyTXTPrefix + domain.Domain, Content: domain.VerifyToken, TTL: 60},
	}
	for _, record := range wanted {
		path := "?" + url.Values{"type": {record.Type}, "name": {record.Name}, "per_page": {"100"}}.Encode()
		rows, err := provider.records(ctx, http.MethodGet, path, nil)
		if err != nil {
			return err
		}
		if len(rows) == 0 && create {
			if _, err := provider.records(ctx, http.MethodPost, "", record); err != nil {
				return err
			}
			rows, err = provider.records(ctx, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
		}
		if len(rows) != 1 || rows[0].Type != record.Type || !strings.EqualFold(strings.TrimSuffix(rows[0].Name, "."), record.Name) || strings.Trim(rows[0].Content, "\"") != record.Content || rows[0].Proxied != record.Proxied {
			return errSubsiteManagedDNSConflict
		}
	}
	return nil
}

func verifyManagedSubsiteDNS(ctx context.Context, domain model.SubsiteDomain, target string) error {
	provider, err := managedSubsiteDNS()
	if err != nil {
		return err
	}
	return provider.verify(ctx, domain, target, false)
}

type subsiteFulfillmentRunner struct {
	ensureDNS func(context.Context, model.SubsiteDomain, string) error
	https     func(context.Context, SubsiteDNSResolver, string) error
	readyHTTP func(context.Context, SubsiteDNSResolver, string, int) error
	sendEmail func(context.Context, model.Subsite, model.User, string) error
	resolver  SubsiteDNSResolver
	target    string
}

func (runner subsiteFulfillmentRunner) run(ctx context.Context, siteID int) error {
	view, err := model.GetSubsiteFulfillment(ctx, siteID)
	if err != nil || view == nil || view.Status == "paused" {
		return err
	}
	if view.Status == "ready" && view.EmailStatus != "pending" && view.EmailStatus != "failed" && view.EmailStatus != "sending" {
		return nil
	}
	lease := make([]byte, 32)
	if _, err := rand.Read(lease); err != nil {
		return err
	}
	job, err := model.ClaimSubsiteFulfillment(ctx, siteID, hex.EncodeToString(lease), time.Now().UTC())
	if errors.Is(err, model.ErrSubsiteConflict) || errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	updates := map[string]any{"lease_id": "", "lease_until": nil, "last_error": "", "next_attempt_at": nil}
	if job.EmailStatus == "uncertain" {
		updates["last_error"] = "Subsite email delivery needs review"
	}
	// Failed external work retries independently. No path below changes wallet
	// balances, application approval, credentials or an existing group price.
	next := time.Now().UTC().Add(time.Duration(min(job.Attempts, 30)) * 30 * time.Second)
	var site model.Subsite
	if err := model.DB.WithContext(ctx).First(&site, siteID).Error; err != nil {
		return err
	}
	if view.GroupCount == 0 {
		updates["status"], updates["last_error"], updates["next_attempt_at"] = "failed", "Subsite distribution groups are not configured", next
		return model.UpdateSubsiteFulfillment(ctx, *job, updates)
	}
	var domain model.SubsiteDomain
	query := model.DB.WithContext(ctx).Where("subsite_id = ?", siteID)
	if job.DomainID > 0 {
		query = query.Where("id = ?", job.DomainID)
	}
	if err := query.Order("is_primary desc, id").First(&domain).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		updates["status"], updates["last_error"], updates["next_attempt_at"] = "failed", "Subsite domain is not ready", next
		return model.UpdateSubsiteFulfillment(ctx, *job, updates)
	}
	if domain.Status == "disabled" {
		updates["status"], updates["last_error"], updates["next_attempt_at"] = "failed", "Subsite domain was disabled", next
		return model.UpdateSubsiteFulfillment(ctx, *job, updates)
	}
	if view.Status != "ready" || job.EmailStatus == "pending" || job.EmailStatus == "failed" {
		if job.Managed {
			if runner.ensureDNS == nil {
				err = errSubsiteProvisionConfig
			} else {
				err = runner.ensureDNS(ctx, domain, runner.target)
			}
			if err != nil {
				message := "Subsite DNS service is unavailable"
				if errors.Is(err, errSubsiteManagedDNSConflict) || errors.Is(err, errSubsiteProvisionConfig) {
					message = err.Error()
				}
				updates["status"], updates["last_error"], updates["next_attempt_at"] = "failed", message, next
				return model.UpdateSubsiteFulfillment(ctx, *job, updates)
			}
			if err := runner.https(ctx, runner.resolver, domain.Domain); err != nil {
				updates["status"], updates["last_error"], updates["next_attempt_at"] = "provisioning", "Subsite HTTPS verification is pending", next
				return model.UpdateSubsiteFulfillment(ctx, *job, updates)
			}
			if err := model.SaveManagedSubsiteDomainReady(ctx, *job, domain); err != nil {
				return err
			}
		} else if domain.Status != model.SubsiteActive || domain.DNSVerifiedAt == nil || domain.CNAMEVerifiedAt == nil || domain.CertStatus != "valid" {
			updates["status"], updates["last_error"], updates["next_attempt_at"] = "provisioning", "Subsite domain is not ready", next
			return model.UpdateSubsiteFulfillment(ctx, *job, updates)
		}
		if err := runner.readyHTTP(ctx, runner.resolver, domain.Domain, siteID); err != nil {
			if job.Managed {
				if err := model.InvalidateSubsiteDomainProof(ctx, siteID, domain.ID, domain.VerifyToken, "https"); err != nil {
					return err
				}
			}
			updates["status"], updates["last_error"], updates["next_attempt_at"] = "provisioning", "Subsite HTTPS verification is pending", next
			return model.UpdateSubsiteFulfillment(ctx, *job, updates)
		}
		now := time.Now().UTC()
		if job.ReadyAt != nil {
			now = *job.ReadyAt
		}
		updates["status"], updates["ready_at"], updates["groups_initialized"] = "ready", now, true
		if err := model.UpdateSubsiteFulfillment(ctx, *job, map[string]any{"status": "ready", "ready_at": now, "last_error": ""}); err != nil {
			return err
		}
	}
	if job.EmailStatus == "pending" || job.EmailStatus == "failed" {
		var owner model.User
		if err := model.DB.WithContext(ctx).Where("id = ? AND subsite_id = 0 AND status = ?", site.OwnerUserID, common.UserStatusEnabled).First(&owner).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			updates["email_status"], updates["last_error"] = "no_recipient", "Subsite email address is missing"
		} else if strings.TrimSpace(owner.Email) == "" {
			updates["email_status"], updates["last_error"] = "no_recipient", "Subsite email address is missing"
		} else {
			if err := model.UpdateSubsiteFulfillment(ctx, *job, map[string]any{"email_status": "sending", "email_attempts": job.EmailAttempts + 1}); err != nil {
				return err
			}
			if err := runner.sendEmail(ctx, site, owner, "https://"+domain.Domain); err != nil {
				if errors.Is(err, common.ErrEmailNotStarted) {
					updates["email_status"], updates["last_error"], updates["next_attempt_at"] = "failed", "Subsite email delivery failed", next
				} else {
					updates["email_status"], updates["last_error"] = "uncertain", "Subsite email delivery needs review"
				}
			} else {
				updates["email_status"], updates["email_sent_at"] = "sent", time.Now().UTC()
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return model.UpdateSubsiteFulfillment(ctx, *job, updates)
}

// The scheduler also recovers a committed approval if its HTTP response or
// immediate wake-up was lost. Its existing per-type lock serializes all nodes.
type subsiteFulfillmentHandler struct{}

func (subsiteFulfillmentHandler) Type() string            { return subsiteFulfillmentTaskType }
func (subsiteFulfillmentHandler) Enabled() bool           { return subsiteFulfillmentConfigured() }
func (subsiteFulfillmentHandler) Interval() time.Duration { return 30 * time.Second }
func (subsiteFulfillmentHandler) NewPayload() any         { return nil }
func (subsiteFulfillmentHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	// Release shadows deliberately have an isolated /data without the token
	// file. Guard the whole handler, including already-ready cloned mail jobs.
	if !subsiteFulfillmentConfigured() {
		if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, map[string]any{"checked": 0, "skipped": "provisioning_not_configured"}, ""); err != nil {
			logSystemTaskLockError(ctx, task, err)
		}
		return
	}
	runner := subsiteFulfillmentRunner{target: strings.TrimSpace(os.Getenv("SUBSITE_CNAME_TARGET")), https: CheckSubsiteDomainHTTPS, readyHTTP: CheckManagedSubsiteDomainHTTPS, sendEmail: sendSubsiteOpeningEmail,
		ensureDNS: func(ctx context.Context, domain model.SubsiteDomain, target string) error {
			provider, err := managedSubsiteDNS()
			if err != nil {
				return err
			}
			return provider.verify(ctx, domain, target, true)
		}}
	lastID, processed := 0, 0
	for {
		var jobs []model.SubsiteFulfillment
		if err := model.DB.WithContext(ctx).Where("subsite_id > ?", lastID).Order("subsite_id").Limit(100).Find(&jobs).Error; err != nil {
			failSystemTask(task, runnerID, err)
			return
		}
		if len(jobs) == 0 {
			break
		}
		for _, job := range jobs {
			if ctx.Err() != nil {
				failSystemTask(task, runnerID, ctx.Err())
				return
			}
			if err := runner.run(ctx, job.SubsiteID); err != nil {
				failSystemTask(task, runnerID, err)
				return
			}
			processed++
		}
		lastID = jobs[len(jobs)-1].SubsiteID
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, map[string]any{"checked": processed}, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}

func WakeSubsiteFulfillment() {
	if !subsiteFulfillmentConfigured() {
		return
	}
	_, _, _ = EnqueueSystemTask(subsiteFulfillmentTaskType, nil)
}

func subsiteFulfillmentConfigured() bool {
	enabled, _ := strconv.ParseBool(os.Getenv("SUBSITE_ENABLED"))
	if !enabled || strings.TrimSpace(os.Getenv("SUBSITE_EDGE_SECRET")) == "" {
		return false
	}
	if _, err := NormalizeSubsiteDomain(strings.TrimSpace(os.Getenv("SUBSITE_CNAME_TARGET"))); err != nil {
		return false
	}
	_, err := managedSubsiteDNS()
	return err == nil
}

func init() { RegisterSystemTaskHandler(subsiteFulfillmentHandler{}) }
