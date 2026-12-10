package model

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"

	"gorm.io/gorm"
)

const SubsiteManagedDomainSuffix = "mapleai.dev"

// One row is reserved with the site, before any external side effect. The
// lease fences stale workers; SMTP's uncertain crash window needs manual retry.
type SubsiteFulfillment struct {
	SubsiteID         int        `json:"-" gorm:"primaryKey;autoIncrement:false"`
	DomainID          int        `json:"-"`
	Domain            string     `json:"domain" gorm:"type:varchar(253)"`
	Managed           bool       `json:"-"`
	Status            string     `json:"status" gorm:"type:varchar(20);index"`
	GroupsInitialized bool       `json:"groups_initialized"`
	GroupCount        int        `json:"group_count"`
	EmailStatus       string     `json:"email_status" gorm:"type:varchar(20)"`
	EmailAttempts     int        `json:"-"`
	EmailSentAt       *time.Time `json:"email_sent_at,omitempty"`
	ReadyAt           *time.Time `json:"ready_at,omitempty"`
	Attempts          int        `json:"attempts"`
	NextAttemptAt     *time.Time `json:"next_attempt_at,omitempty"`
	LastError         string     `json:"last_error" gorm:"type:varchar(160)"`
	LeaseID           string     `json:"-" gorm:"type:varchar(64)"`
	LeaseUntil        *time.Time `json:"-"`
	CreatedAt         time.Time  `json:"-"`
	UpdatedAt         time.Time  `json:"updated_at"`
	PublicURL         string     `json:"public_url" gorm:"-"`
	DomainStatus      string     `json:"domain_status" gorm:"-"`
}

func ManagedSubsiteDomain(siteID int) string {
	return "s" + strconv.FormatInt(int64(siteID), 36) + "." + SubsiteManagedDomainSuffix
}

func prepareSubsiteFulfillmentTx(tx *gorm.DB, site *Subsite, policy SubsiteApplicationPolicy) error {
	job := SubsiteFulfillment{SubsiteID: site.ID, Status: "queued", EmailStatus: "pending", Managed: policy.AutoProvisionEnabled}
	if !policy.OpeningEmailEnabled {
		job.EmailStatus = "disabled"
	}
	if policy.AutoProvisionEnabled {
		rule, err := NormalizeSubsiteAutoSyncRule(policy.DefaultGroupAutoSyncRule)
		if err != nil {
			return err
		}
		site.GroupAutoSync, site.GroupAutoSyncRule = rule.Enabled, rule
		if err := tx.Model(site).Select("GroupAutoSync", "GroupAutoSyncRule").Updates(site).Error; err != nil {
			return err
		}
		var distributions []SubsiteDistribution
		if err := tx.Where("enabled = ?", true).Order("route").Find(&distributions).Error; err != nil {
			return err
		}
		for _, distribution := range distributions {
			if _, err := insertSubsiteSyncedGroup(tx, *site, distribution); err != nil {
				return err
			}
		}
		job.GroupsInitialized, job.GroupCount = true, len(distributions)
		token := make([]byte, 32)
		if _, err := rand.Read(token); err != nil {
			return err
		}
		domain := SubsiteDomain{SubsiteID: site.ID, Domain: ManagedSubsiteDomain(site.ID), VerifyToken: hex.EncodeToString(token), Status: SubsitePending, CertStatus: "pending", IsPrimary: true, Managed: true}
		if err := tx.Create(&domain).Error; err != nil {
			return err
		}
		job.DomainID, job.Domain = domain.ID, domain.Domain
	}
	return tx.Create(&job).Error
}

func subsiteDomainReady(domain SubsiteDomain) bool {
	return domain.Status == SubsiteActive && domain.DNSVerifiedAt != nil && domain.CNAMEVerifiedAt != nil && domain.CertStatus == "valid"
}

func GetSubsiteFulfillment(ctx context.Context, siteID int) (*SubsiteFulfillment, error) {
	var job SubsiteFulfillment
	err := DB.WithContext(ctx).First(&job, siteID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var site Subsite
	if err := DB.WithContext(ctx).Select("id", "status").First(&site, siteID).Error; err != nil {
		return nil, err
	}
	var domain SubsiteDomain
	query := DB.WithContext(ctx).Where("subsite_id = ?", siteID)
	if job.DomainID > 0 {
		query = query.Where("id = ?", job.DomainID)
	}
	err = query.Order("is_primary desc, id").First(&domain).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	job.DomainStatus = domain.Status
	if domain.ID != 0 {
		job.Domain = domain.Domain
	}
	var groups []SubsiteGroupConfig
	if err := DB.WithContext(ctx).Select("route").Where("subsite_id = ? AND enabled = ?", siteID, true).Find(&groups).Error; err != nil {
		return nil, err
	}
	job.GroupCount = 0
	for _, group := range groups {
		if _, err := SubsiteRouteMinimum(DB.WithContext(ctx), siteID, group.Route, true); err == nil {
			job.GroupCount++
		} else if !errors.Is(err, ErrSubsiteForbidden) {
			return nil, err
		}
	}
	if site.Status != SubsiteActive {
		job.Status = "paused"
	} else if job.Status == "ready" && subsiteDomainReady(domain) {
		job.PublicURL = "https://" + domain.Domain
	} else if job.Status == "ready" {
		job.Status, job.LastError = "provisioning", "Subsite domain is not ready"
	}
	return &job, nil
}

func AttachSubsiteApplicationFulfillment(ctx context.Context, app *SubsiteApplication) error {
	var site Subsite
	err := DB.WithContext(ctx).Select("id").Where("owner_user_id = ?", app.UserID).First(&site).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	app.SubsiteID = site.ID
	app.Fulfillment, err = GetSubsiteFulfillment(ctx, site.ID)
	return err
}

func ClaimSubsiteFulfillment(ctx context.Context, siteID int, lease string, now time.Time) (*SubsiteFulfillment, error) {
	var job SubsiteFulfillment
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var site Subsite
		if err := lockForUpdate(tx).Where("id = ? AND status = ?", siteID, SubsiteActive).First(&site).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).First(&job, siteID).Error; err != nil {
			return err
		}
		if job.LeaseUntil != nil && job.LeaseUntil.After(now) || job.NextAttemptAt != nil && job.NextAttemptAt.After(now) {
			return ErrSubsiteConflict
		}
		if job.EmailStatus == "sending" {
			job.EmailStatus, job.LastError = "uncertain", "Subsite email delivery needs review"
		}
		job.LeaseID, job.Attempts = lease, job.Attempts+1
		until := now.Add(2 * time.Minute)
		job.LeaseUntil = &until
		if job.Status != "ready" {
			job.Status = "provisioning"
		}
		return tx.Save(&job).Error
	})
	return &job, err
}

// The domain check runs outside the transaction. Publication requires the same
// managed reservation and live lease, with all three checks successful.
func SaveManagedSubsiteDomainReady(ctx context.Context, job SubsiteFulfillment, proof SubsiteDomain) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var site Subsite
		if err := lockForUpdate(tx).Where("id = ? AND status = ?", job.SubsiteID, SubsiteActive).First(&site).Error; err != nil {
			return err
		}
		var current SubsiteFulfillment
		if err := lockForUpdate(tx).Where("subsite_id = ? AND lease_id = ? AND lease_until > ?", job.SubsiteID, job.LeaseID, time.Now().UTC()).First(&current).Error; err != nil {
			return ErrSubsiteConflict
		}
		if !current.Managed || current.DomainID != proof.ID || proof.Domain != ManagedSubsiteDomain(job.SubsiteID) {
			return ErrSubsiteInvalid
		}
		var row SubsiteDomain
		if err := lockForUpdate(tx).Where("id = ? AND subsite_id = ? AND verify_token = ? AND managed = ?", proof.ID, job.SubsiteID, proof.VerifyToken, true).First(&row).Error; err != nil {
			return err
		}
		if row.Status == "disabled" {
			return ErrSubsiteInactive
		}
		now := time.Now().UTC()
		return tx.Model(&row).Updates(map[string]any{"dns_verified_at": now, "cname_verified_at": now, "cert_checked_at": now, "cert_status": "valid", "cert_last_error": "", "status": SubsiteActive}).Error
	})
}

func UpdateSubsiteFulfillment(ctx context.Context, job SubsiteFulfillment, updates map[string]any) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var site Subsite
		if err := lockForUpdate(tx).Where("id = ? AND status = ?", job.SubsiteID, SubsiteActive).First(&site).Error; err != nil {
			return ErrSubsiteInactive
		}
		if updates["status"] == "ready" || updates["email_status"] == "sending" {
			var domain SubsiteDomain
			query := tx.Where("subsite_id = ?", site.ID)
			if job.DomainID > 0 {
				query = query.Where("id = ?", job.DomainID)
			}
			if err := lockForUpdate(query).Order("is_primary desc, id").First(&domain).Error; err != nil || !subsiteDomainReady(domain) {
				return ErrSubsiteDomainUnverified
			}
		}
		result := tx.Model(&SubsiteFulfillment{}).Where("subsite_id = ? AND lease_id = ? AND lease_until > ?", job.SubsiteID, job.LeaseID, time.Now().UTC()).Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrSubsiteConflict
		}
		return nil
	})
}

func RetrySubsiteFulfillment(ctx context.Context, siteID, actorID int, revision int64, target string) error {
	if target != "domain" && target != "email" {
		return ErrSubsiteInvalid
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		site, err := requireSubsiteActor(tx, siteID, actorID, true, true)
		if err != nil {
			return err
		}
		if site.Status != SubsiteActive || site.Revision != revision {
			return ErrSubsiteConflict
		}
		var job SubsiteFulfillment
		if err := lockForUpdate(tx).First(&job, siteID).Error; err != nil {
			return err
		}
		if job.LeaseUntil != nil && job.LeaseUntil.After(time.Now()) {
			return ErrSubsiteConflict
		}
		updates := map[string]any{"next_attempt_at": nil, "last_error": "", "lease_id": "", "lease_until": nil}
		var domain SubsiteDomain
		query := tx.Where("subsite_id = ?", siteID)
		if job.DomainID > 0 {
			query = query.Where("id = ?", job.DomainID)
		}
		if err := query.Order("is_primary desc, id").First(&domain).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if target == "email" {
			if job.Status != "ready" || !subsiteDomainReady(domain) || job.EmailStatus == "sent" || job.EmailStatus == "disabled" {
				return ErrSubsiteConflict
			}
			updates["email_status"] = "pending"
		} else {
			if job.Status == "ready" && subsiteDomainReady(domain) {
				return ErrSubsiteConflict
			}
			updates["status"] = "queued"
		}
		if err := tx.Model(&job).Updates(updates).Error; err != nil {
			return err
		}
		if err := tx.Model(site).Update("revision", revision+1).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.fulfillment.retry", "subsite", fmt.Sprint(siteID), "Retry "+target)
	})
}
