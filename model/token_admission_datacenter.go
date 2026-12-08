package model

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/netip"
	"sort"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type TokenAdmissionClientIP struct {
	TokenID    int    `gorm:"primaryKey;autoIncrement:false"`
	IP         string `gorm:"type:varchar(64);primaryKey"`
	LastSeenAt int64  `gorm:"not null;index"`
	CheckedAt  int64  `gorm:"not null;default:0"`
}

type TokenAdmissionWorkerLease struct {
	ID            string `gorm:"type:varchar(64);primaryKey"`
	Owner         string `gorm:"type:varchar(64);not null"`
	ExpiresAt     int64  `gorm:"not null"`
	CursorTokenID int    `gorm:"not null;default:0"`
}

type TokenDatacenterClassifier func(context.Context, []string) map[string]bool

func RecordTokenAdmissionIP(ctx context.Context, tokenID int, value string) error {
	addr, err := netip.ParseAddr(value)
	if tokenID <= 0 || err != nil || addr.Zone() != "" {
		return ErrTokenAdmissionIP
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return nil
	}
	now, err := tokenAdmissionNowTx(tokenAdmissionDB(ctx))
	if err != nil {
		return err
	}
	return tokenAdmissionDB(ctx).Transaction(func(tx *gorm.DB) error {
		var token Token
		if err := lockForUpdate(tx).First(&token, tokenID).Error; err != nil {
			return err
		}
		if !token.Admission.AutoBlockDatacenterIPs {
			return nil
		}
		sample := TokenAdmissionClientIP{TokenID: tokenID, IP: addr.String(), LastSeenAt: now}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "token_id"}, {Name: "ip"}}, DoUpdates: clause.Assignments(map[string]any{"last_seen_at": now})}).Create(&sample).Error; err != nil {
			return err
		}
		var stale []TokenAdmissionClientIP
		if err := tx.Where("token_id = ?", tokenID).Order("last_seen_at DESC, ip").Offset(200).Limit(200).Find(&stale).Error; err != nil {
			return err
		}
		for _, row := range stale {
			if err := tx.Where("token_id = ? AND ip = ?", row.TokenID, row.IP).Delete(&TokenAdmissionClientIP{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// AppendTokenDatacenterIPs preserves concurrent manual policy edits. Only IPs
// from this key's samples can be appended; provider-injected addresses are ignored.
// A failed or unknown classification adds nothing and never blocks requests.
func AppendTokenDatacenterIPs(ctx context.Context, tokenID int, classifier TokenDatacenterClassifier) ([]string, int, error) {
	if classifier == nil {
		return nil, 0, nil
	}
	var token Token
	if err := tokenAdmissionDB(ctx).First(&token, tokenID).Error; err != nil {
		return nil, 0, err
	}
	if !token.Admission.AutoBlockDatacenterIPs {
		return nil, 0, nil
	}
	var samples []TokenAdmissionClientIP
	now, err := tokenAdmissionNowTx(tokenAdmissionDB(ctx))
	if err != nil {
		return nil, 0, err
	}
	if err := tokenAdmissionDB(ctx).Where("token_id = ? AND checked_at < ?", tokenID, now-(24*time.Hour).Milliseconds()).Order("last_seen_at DESC").Limit(200).Find(&samples).Error; err != nil {
		return nil, 0, err
	}
	ips := make([]string, 0, len(samples))
	for _, sample := range samples {
		ips = append(ips, sample.IP)
	}
	if len(ips) == 0 {
		return nil, 0, nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	classified := classifier(lookupCtx, ips)
	cancel()
	added := []string{}
	err = tokenAdmissionDB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&token, tokenID).Error; err != nil {
			return err
		}
		if !token.Admission.AutoBlockDatacenterIPs {
			return nil
		}
		for _, ip := range ips {
			if classified[ip] && token.Admission.CheckClientIP(ip) == nil {
				if token.Admission.IPBlacklist != "" {
					token.Admission.IPBlacklist += "\n"
				}
				token.Admission.IPBlacklist += ip
				added = append(added, ip)
			}
		}
		if err := NormalizeTokenAdmissionPolicy(&token.Admission); err != nil {
			return err
		}
		if len(added) > 0 {
			if err := tx.Model(&token).Update("admission_ip_blacklist", token.Admission.IPBlacklist).Error; err != nil {
				return err
			}
		}
		// Unresolved classifications retry after five minutes instead of labeling
		// an unknown IP as residential for a whole day.
		for _, ip := range ips {
			checkedAt := now
			if _, ok := classified[ip]; !ok {
				checkedAt = now - (24*time.Hour - 5*time.Minute).Milliseconds()
			}
			if err := tx.Model(&TokenAdmissionClientIP{}).Where("token_id = ? AND ip = ?", tokenID, ip).Update("checked_at", checkedAt).Error; err != nil {
				return err
			}
		}
		return nil
	})
	sort.Strings(added)
	return added, len(ips), err
}

// StartTokenAdmissionMaintenance has explicit process ownership. It performs no
// third-party lookup without a classifier and stops on the supplied context.
func StartTokenAdmissionMaintenance(ctx context.Context, classifier TokenDatacenterClassifier) {
	go func() {
		runTokenAdmissionMaintenance(ctx, classifier)
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runTokenAdmissionMaintenance(ctx, classifier)
			}
		}
	}()
}

func runTokenAdmissionMaintenance(parent context.Context, classifier TokenDatacenterClassifier) {
	ctx, cancel := context.WithTimeout(parent, 4*time.Minute)
	defer cancel()
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return
	}
	owner := hex.EncodeToString(raw)
	row := TokenAdmissionWorkerLease{ID: "maintenance", Owner: owner, ExpiresAt: 0}
	if err := tokenAdmissionDB(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return
	}
	now, err := tokenAdmissionNowTx(tokenAdmissionDB(ctx))
	if err != nil {
		return
	}
	result := tokenAdmissionDB(ctx).Model(&TokenAdmissionWorkerLease{}).Where("id = ? AND expires_at < ?", "maintenance", now).Updates(map[string]any{"owner": owner, "expires_at": now + (5 * time.Minute).Milliseconds()})
	if result.Error != nil || result.RowsAffected != 1 {
		return
	}
	defer func() {
		release, stop := context.WithTimeout(context.Background(), tokenAdmissionOperationTimeout)
		defer stop()
		_ = tokenAdmissionDB(release).Model(&TokenAdmissionWorkerLease{}).Where("id = ? AND owner = ?", "maintenance", owner).Update("expires_at", 0).Error
	}()
	_ = PruneTokenAdmissionState(ctx)
	if classifier == nil {
		return
	}
	if tokenAdmissionDB(ctx).First(&row, "id = ?", "maintenance").Error != nil {
		return
	}
	var tokens []Token
	if tokenAdmissionDB(ctx).Where("admission_auto_block_datacenter_ips = ? AND id > ?", true, row.CursorTokenID).Order("id").Limit(200).Find(&tokens).Error != nil {
		return
	}
	if len(tokens) == 0 {
		_ = tokenAdmissionDB(ctx).Model(&TokenAdmissionWorkerLease{}).Where("id = ? AND owner = ?", "maintenance", owner).Update("cursor_token_id", 0).Error
		return
	}
	for _, token := range tokens {
		if ctx.Err() != nil {
			return
		}
		_, _, _ = AppendTokenDatacenterIPs(ctx, token.Id, classifier)
		_ = tokenAdmissionDB(ctx).Model(&TokenAdmissionWorkerLease{}).Where("id = ? AND owner = ?", "maintenance", owner).Update("cursor_token_id", token.Id).Error
	}
}
