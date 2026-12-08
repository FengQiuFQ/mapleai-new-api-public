package model

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const RegistrationEmailBlacklistOption = "RegistrationEmailBlacklist"
const MaxRegistrationEmailBlacklistSize = 20000

var ErrEmailBlacklistInput = common.NewMessage("Enter at most 20000 valid full email addresses.")
var ErrBatchDisableUserIDs = common.NewMessage("Select between 1 and 20000 valid user IDs.")
var ErrEmailBlacklistPolicy = common.NewMessage("The email blacklist configuration is invalid. Contact the administrator.")

var registrationEmailBlacklistCache struct {
	sync.Mutex
	raw        string
	loaded     bool
	identities map[string]struct{}
	err        error
}

// NormalizeRegistrationEmailBlacklistEntry preserves dots and plus suffixes in
// the saved address. Alias equivalence is applied only when matching Gmail.
func NormalizeRegistrationEmailBlacklistEntry(raw string) (string, bool) {
	email := NormalizeEmail(raw)
	local, domain, ok := strings.Cut(email, "@")
	domain = strings.TrimSuffix(domain, ".")
	email = local + "@" + domain
	if !ok || len(local) == 0 || len(local) > 64 || len(email) > 254 || strings.ContainsFunc(email, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) || common.Validate.Var(email, "required,email") != nil {
		return "", false
	}
	return email, true
}

func NormalizeRegistrationEmailBlacklist(raw []string) ([]string, error) {
	if len(raw) > MaxRegistrationEmailBlacklistSize {
		return nil, ErrEmailBlacklistInput
	}
	emails := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		if strings.TrimSpace(item) == "" {
			continue
		}
		email, ok := NormalizeRegistrationEmailBlacklistEntry(item)
		if !ok {
			return nil, ErrEmailBlacklistInput
		}
		if _, exists := seen[email]; exists {
			continue
		}
		seen[email] = struct{}{}
		emails = append(emails, email)
	}
	return emails, nil
}

func RegistrationEmailIdentity(raw string) string {
	email, ok := NormalizeRegistrationEmailBlacklistEntry(raw)
	if !ok {
		return ""
	}
	local, domain, _ := strings.Cut(email, "@")
	if domain == "gmail.com" || domain == "googlemail.com" {
		local, _, _ = strings.Cut(local, "+")
		local = strings.ReplaceAll(local, ".", "")
		return local + "@gmail.com"
	}
	return email
}

func GetRegistrationEmailBlacklist() ([]string, error) {
	common.OptionMapRWMutex.RLock()
	raw := common.OptionMap[RegistrationEmailBlacklistOption]
	common.OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return []string{}, nil
	}
	var emails []string
	if common.UnmarshalJsonStr(raw, &emails) != nil || emails == nil {
		return nil, ErrEmailBlacklistPolicy
	}
	normalized, err := NormalizeRegistrationEmailBlacklist(emails)
	if err != nil {
		return nil, ErrEmailBlacklistPolicy
	}
	return normalized, nil
}

func SetRegistrationEmailBlacklist(emails []string) (saved, added []string, err error) {
	saved, err = NormalizeRegistrationEmailBlacklist(emails)
	if err != nil {
		return nil, nil, err
	}
	previous, err := GetRegistrationEmailBlacklist()
	if err != nil && !errors.Is(err, ErrEmailBlacklistPolicy) {
		return nil, nil, err
	}
	previousSet := make(map[string]struct{}, len(previous))
	for _, email := range previous {
		previousSet[email] = struct{}{}
	}
	added = []string{}
	for _, email := range saved {
		if _, existed := previousSet[email]; !existed {
			added = append(added, email)
		}
	}
	raw, err := common.Marshal(saved)
	if err != nil {
		return nil, nil, err
	}
	if err := UpdateOptionsBulk(map[string]string{RegistrationEmailBlacklistOption: string(raw)}); err != nil {
		return nil, nil, err
	}
	return saved, added, nil
}

// IsRegistrationEmailBlacklisted uses the existing option-sync mechanism; the
// index is rebuilt only when the option changes, rather than for every signup.
func IsRegistrationEmailBlacklisted(email string) (bool, error) {
	common.OptionMapRWMutex.RLock()
	raw := common.OptionMap[RegistrationEmailBlacklistOption]
	common.OptionMapRWMutex.RUnlock()
	registrationEmailBlacklistCache.Lock()
	defer registrationEmailBlacklistCache.Unlock()
	cache := &registrationEmailBlacklistCache
	if !cache.loaded || cache.raw != raw {
		cache.raw, cache.loaded = raw, true
		cache.identities, cache.err = map[string]struct{}{}, nil
		var items []string
		if strings.TrimSpace(raw) != "" {
			if common.UnmarshalJsonStr(raw, &items) != nil || items == nil {
				cache.err = ErrEmailBlacklistPolicy
			}
		}
		if cache.err == nil {
			normalized, err := NormalizeRegistrationEmailBlacklist(items)
			if err != nil {
				cache.err = ErrEmailBlacklistPolicy
			} else {
				for _, item := range normalized {
					cache.identities[RegistrationEmailIdentity(item)] = struct{}{}
				}
			}
		}
	}
	_, blocked := cache.identities[RegistrationEmailIdentity(email)]
	return blocked, cache.err
}

type BlacklistedEmailUser struct {
	ID        int    `json:"id"`
	Email     string `json:"email"`
	Username  string `json:"username"`
	SubsiteID int    `json:"subsite_id"`
}

func FindActiveUsersByBlacklistedEmails(ctx context.Context, emails []string) ([]BlacklistedEmailUser, error) {
	emails, err := NormalizeRegistrationEmailBlacklist(emails)
	if err != nil {
		return nil, err
	}
	identities := make(map[string]struct{}, len(emails))
	for _, email := range emails {
		identities[RegistrationEmailIdentity(email)] = struct{}{}
	}
	matched := []BlacklistedEmailUser{}
	if len(identities) == 0 {
		return matched, nil
	}
	// Compare in Go to avoid accent-insensitive database collations and keep the
	// same Gmail-only equivalence on SQLite, MySQL and PostgreSQL.
	lastID := 0
	for {
		var candidates []User
		if err := DB.WithContext(ctx).Select("id", "email", "username", "subsite_id").Where("id > ? AND status = ? AND role < ? AND email <> ?", lastID, common.UserStatusEnabled, common.RoleAdminUser, "").Order("id ASC").Limit(500).Find(&candidates).Error; err != nil {
			return nil, err
		}
		if len(candidates) == 0 {
			return matched, nil
		}
		for _, candidate := range candidates {
			if _, hit := identities[RegistrationEmailIdentity(candidate.Email)]; hit {
				matched = append(matched, BlacklistedEmailUser{ID: candidate.Id, Email: candidate.Email, Username: candidate.Username, SubsiteID: candidate.SubsiteID})
			}
		}
		lastID = candidates[len(candidates)-1].Id
	}
}

type BatchDisableUsersResult struct {
	UserIDs         []int `json:"user_ids"`
	Affected        int   `json:"affected"`
	RevokedSessions int64 `json:"revoked_sessions"`
	CacheWarning    bool  `json:"cache_warning"`
}

func NormalizeBatchDisableUserIDs(userIDs []int) ([]int, error) {
	if len(userIDs) == 0 || len(userIDs) > MaxRegistrationEmailBlacklistSize {
		return nil, ErrBatchDisableUserIDs
	}
	ids := slices.Clone(userIDs)
	for _, id := range ids {
		if id <= 0 {
			return nil, ErrBatchDisableUserIDs
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// BatchDisableOrdinaryUsers changes status, authentication version and session
// revocation in one transaction. Administrator/root accounts are always skipped.
func BatchDisableOrdinaryUsers(ctx context.Context, identity AuthSessionIdentity, userIDs []int) (*BatchDisableUsersResult, error) {
	ids, err := NormalizeBatchDisableUserIDs(userIDs)
	if err != nil {
		return nil, err
	}
	result := &BatchDisableUsersResult{UserIDs: []int{}}
	var sessions []UserSession
	now := time.Now().Unix()
	if err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := ValidateAuthSessionWithTx(tx, identity); err != nil {
			return err
		}
		var administrator User
		if err := tx.First(&administrator, identity.UserID).Error; err != nil {
			return err
		}
		if administrator.SubsiteID != 0 || administrator.Role < common.RoleAdminUser {
			return ErrUserSessionInactive
		}
		var users []User
		if err := lockForUpdate(tx).Where("id IN ? AND role < ? AND status = ?", ids, common.RoleAdminUser, common.UserStatusEnabled).Order("id ASC").Find(&users).Error; err != nil {
			return err
		}
		for _, user := range users {
			if _, err := IncrementUserAuthVersionWithTx(tx, user.Id); err != nil {
				return err
			}
			if err := tx.Model(&User{}).Where("id = ?", user.Id).Updates(map[string]any{"status": common.UserStatusDisabled, "access_token": nil}).Error; err != nil {
				return err
			}
			result.UserIDs = append(result.UserIDs, user.Id)
		}
		if len(result.UserIDs) == 0 {
			return nil
		}
		if err := tx.Where("user_id IN ? AND status = ?", result.UserIDs, UserSessionStatusActive).Find(&sessions).Error; err != nil {
			return err
		}
		update := tx.Model(&UserSession{}).Where("user_id IN ? AND status = ?", result.UserIDs, UserSessionStatusActive).Updates(map[string]any{"status": UserSessionStatusRevoked, "revoked_at": now, "revoked_reason": "admin_batch_disable"})
		if update.Error != nil {
			return update.Error
		}
		result.RevokedSessions = update.RowsAffected
		return tx.Where("user_id IN ?", result.UserIDs).Delete(&UserAccessToken{}).Error
	}); err != nil {
		return nil, err
	}
	result.Affected = len(result.UserIDs)
	for _, id := range result.UserIDs {
		if err := PublishUserAuthCache(id); err != nil {
			result.CacheWarning = true
			common.SysLog(common.LogText("failed to publish disabled user %d: %s", id, err.Error()))
		}
		if err := InvalidateUserTokensCache(id); err != nil {
			result.CacheWarning = true
			common.SysLog(common.LogText("failed to invalidate disabled user %d token cache: %s", id, err.Error()))
		}
	}
	for i := range sessions {
		sessions[i].Status, sessions[i].RevokedAt, sessions[i].RevokedReason = UserSessionStatusRevoked, now, "admin_batch_disable"
		if err := writeUserSessionCache(sessions[i].cacheEntry(), time.Time{}); err != nil {
			result.CacheWarning = true
			common.SysLog(common.LogText("failed to cache batch session revocation: %s", err.Error()))
		}
	}
	return result, nil
}
