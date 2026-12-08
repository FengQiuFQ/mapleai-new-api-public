package model

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

func GetSubsiteSecurity(ctx context.Context, siteID int) (*SubsiteSecurityConfig, error) {
	var row SubsiteSecurityConfig
	err := DB.WithContext(ctx).First(&row, "subsite_id = ?", siteID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &SubsiteSecurityConfig{SubsiteID: siteID}, nil
	}
	return &row, err
}

func SaveSubsiteSecurity(ctx context.Context, siteID, actorID int, revision int64, publicJSON, secretBox string, platform bool, reason string) (*SubsiteSecurityConfig, error) {
	var saved SubsiteSecurityConfig
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, platform, true); err != nil {
			return err
		}
		var current SubsiteSecurityConfig
		err := lockForUpdate(tx).First(&current, "subsite_id = ?", siteID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if revision != 0 {
				return ErrSubsiteConflict
			}
			saved = SubsiteSecurityConfig{SubsiteID: siteID, Revision: 1, PublicJSON: publicJSON, SecretBox: secretBox}
			if err := tx.Create(&saved).Error; err != nil {
				return err
			}
		} else {
			if err != nil {
				return err
			}
			if current.Revision != revision {
				return ErrSubsiteConflict
			}
			result := tx.Model(&SubsiteSecurityConfig{}).Where("subsite_id = ? AND revision = ?", siteID, revision).
				Updates(map[string]any{"public_json": publicJSON, "secret_box": secretBox, "revision": revision + 1, "updated_at": time.Now()})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrSubsiteConflict
			}
			saved = SubsiteSecurityConfig{SubsiteID: siteID, Revision: revision + 1, PublicJSON: publicJSON, SecretBox: secretBox}
		}
		action := "subsite.security_update"
		if platform {
			action = "subsite.security_admin"
		}
		return recordSubsiteAudit(tx, siteID, actorID, action, "security", "", reason)
	})
	return &saved, err
}
