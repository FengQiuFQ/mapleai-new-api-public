package model

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

func AddSubsiteDomain(ctx context.Context, siteID, actorID int, domain, token string, primary bool) (*SubsiteDomain, error) {
	var row SubsiteDomain
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, true); err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&SubsiteDomain{}).Where("subsite_id = ?", siteID).Count(&count).Error; err != nil {
			return err
		}
		if count >= 10 {
			return ErrSubsiteInvalid
		}
		if primary {
			if err := tx.Model(&SubsiteDomain{}).Where("subsite_id = ?", siteID).Update("is_primary", false).Error; err != nil {
				return err
			}
		}
		row = SubsiteDomain{SubsiteID: siteID, Domain: domain, VerifyToken: token, Status: SubsitePending, CertStatus: "pending", IsPrimary: primary || count == 0}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.domain.add", "domain", fmt.Sprint(row.ID), domain)
	})
	return &row, err
}

func GetSubsiteDomain(ctx context.Context, siteID, domainID int) (*SubsiteDomain, error) {
	var row SubsiteDomain
	err := DB.WithContext(ctx).Where("id = ? AND subsite_id = ?", domainID, siteID).First(&row).Error
	return &row, err
}

func SaveSubsiteDomainProof(ctx context.Context, siteID, actorID int, proof SubsiteDomain, dns, cname, https bool) (*SubsiteDomain, error) {
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		site, err := requireSubsiteActor(tx, siteID, actorID, false, true)
		if err != nil {
			return err
		}
		var row SubsiteDomain
		if err := lockForUpdate(tx).Where("id = ? AND subsite_id = ? AND verify_token = ?", proof.ID, siteID, proof.VerifyToken).First(&row).Error; err != nil {
			return err
		}
		updates := map[string]any{}
		now := time.Now().UTC()
		if dns {
			updates["dns_verified_at"] = now
			row.DNSVerifiedAt = &now
		}
		if cname {
			updates["cname_verified_at"] = now
			row.CNAMEVerifiedAt = &now
		}
		if https {
			updates["cert_status"] = "valid"
			updates["cert_checked_at"] = now
			updates["cert_last_error"] = ""
			row.CertStatus = "valid"
		}
		if site.AutoApproveDomains && row.DNSVerifiedAt != nil && row.CNAMEVerifiedAt != nil && row.CertStatus == "valid" {
			updates["status"] = SubsiteActive
		}
		if len(updates) == 0 {
			return ErrSubsiteDomainUnverified
		}
		if err := tx.Model(&row).Updates(updates).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.domain.proof", "domain", fmt.Sprint(row.ID), "Domain verification completed")
	})
	if err != nil {
		return nil, err
	}
	return GetSubsiteDomain(ctx, siteID, proof.ID)
}

func InvalidateSubsiteDomainProof(ctx context.Context, siteID, domainID int, token, kind string) error {
	updates, err := subsiteDomainInvalidation(kind)
	if err != nil {
		return err
	}
	return DB.WithContext(ctx).Model(&SubsiteDomain{}).Where("id = ? AND subsite_id = ? AND verify_token = ?", domainID, siteID, token).Updates(updates).Error
}

// The periodic probe may finish after a manual verification or platform disable.
// Only the exact active proof read before that probe may be invalidated.
func InvalidateSubsiteDomainProofIfCurrent(ctx context.Context, proof SubsiteDomain, kind string) (bool, error) {
	if proof.Status != SubsiteActive {
		return false, nil
	}
	updates, err := subsiteDomainInvalidation(kind)
	if err != nil {
		return false, err
	}
	result := DB.WithContext(ctx).Model(&SubsiteDomain{}).
		Where("id = ? AND subsite_id = ? AND verify_token = ? AND status = ? AND updated_at = ?", proof.ID, proof.SubsiteID, proof.VerifyToken, SubsiteActive, proof.UpdatedAt).
		Where(map[string]any{"dns_verified_at": proof.DNSVerifiedAt, "cname_verified_at": proof.CNAMEVerifiedAt, "cert_checked_at": proof.CertCheckedAt, "cert_status": proof.CertStatus}).Updates(updates)
	return result.RowsAffected == 1, result.Error
}

func subsiteDomainInvalidation(kind string) (map[string]any, error) {
	updates := map[string]any{"status": SubsitePending}
	switch kind {
	case "dns":
		updates["dns_verified_at"] = nil
	case "cname":
		updates["cname_verified_at"] = nil
	case "https":
		updates["cert_status"] = "invalid"
		updates["cert_checked_at"] = time.Now().UTC()
		updates["cert_last_error"] = "HTTPS verification failed"
	default:
		return nil, ErrSubsiteInvalid
	}
	return updates, nil
}

func SetSubsiteDomainStatus(ctx context.Context, siteID, actorID, domainID int, active bool) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, true, true); err != nil {
			return err
		}
		var row SubsiteDomain
		if err := lockForUpdate(tx).Where("id = ? AND subsite_id = ?", domainID, siteID).First(&row).Error; err != nil {
			return err
		}
		status := "disabled"
		if active {
			if row.DNSVerifiedAt == nil || row.CNAMEVerifiedAt == nil || row.CertStatus != "valid" {
				return ErrSubsiteDomainUnverified
			}
			status = SubsiteActive
		}
		if err := tx.Model(&row).Update("status", status).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.domain."+status, "domain", fmt.Sprint(domainID), row.Domain)
	})
}

func DeleteSubsiteDomain(ctx context.Context, siteID, actorID, domainID int) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, true); err != nil {
			return err
		}
		var row SubsiteDomain
		if err := lockForUpdate(tx).Where("id = ? AND subsite_id = ?", domainID, siteID).First(&row).Error; err != nil {
			return err
		}
		if row.Managed {
			return ErrSubsiteConflict
		}
		if err := tx.Delete(&row).Error; err != nil {
			return err
		}
		if row.IsPrimary {
			var next SubsiteDomain
			if err := tx.Where("subsite_id = ?", siteID).Order("id").First(&next).Error; err == nil {
				if err := tx.Model(&next).Update("is_primary", true).Error; err != nil {
					return err
				}
			} else if err != gorm.ErrRecordNotFound {
				return err
			}
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.domain.delete", "domain", fmt.Sprint(domainID), row.Domain)
	})
}
