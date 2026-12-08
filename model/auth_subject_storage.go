package model

import (
	"errors"
	"reflect"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// User/provider hashes are nullable for absent identities. A provider-issued
// subject is always plaintext in memory; only the serializer writes ciphertext.
var userSubjectFields = []struct{ field, column, provider string }{
	{"GitHubId", "github_id", "github"}, {"DiscordId", "discord_id", "discord"},
	{"OidcId", "oidc_id", "oidc"}, {"WeChatId", "wechat_id", "wechat"},
	{"TelegramId", "telegram_id", "telegram"}, {"LinuxDOId", "linux_do_id", "linuxdo"},
}

func subjectHash(domain, provider string, tenant int, subject string) (*string, error) {
	if subject == "" {
		return nil, nil
	}
	value, err := common.AuthSubjectHash(domain, provider, tenant, subject)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

func userSubjectQuery(tx *gorm.DB, column, subject string, tenant int) *gorm.DB {
	tx = tx.Session(&gorm.Session{})
	for _, field := range userSubjectFields {
		if field.column == column {
			hash, err := subjectHash("users", field.provider, tenant, subject)
			if err != nil {
				tx.AddError(err)
				return tx
			}
			if hash == nil {
				tx.AddError(ErrAccountBindingChanged)
				return tx
			}
			return tx.Where("subsite_id = ? AND "+column+"_hash = ?", tenant, *hash)
		}
	}
	tx.AddError(ErrAccountBindingChanged)
	return tx
}

// QueryUserByProviderSubject exposes only the fixed column whitelist used by
// provider implementations; arbitrary identifiers never enter the SQL.
func QueryUserByProviderSubject(tx *gorm.DB, column, subject string, tenant int) *gorm.DB {
	return userSubjectQuery(tx, column, subject, tenant)
}

func oauthBindingSubjectHash(providerID, tenant int, subject string) (*string, error) {
	return subjectHash("user_oauth_bindings", strconv.Itoa(providerID), tenant, subject)
}
func oauthBindingSubjectQuery(tx *gorm.DB, providerID, tenant int, subject string) *gorm.DB {
	tx = tx.Session(&gorm.Session{})
	hash, err := oauthBindingSubjectHash(providerID, tenant, subject)
	if err != nil {
		tx.AddError(err)
		return tx
	}
	if hash == nil {
		tx.AddError(ErrAccountBindingChanged)
		return tx
	}
	return tx.Where("subsite_id = ? AND provider_id = ? AND subject_hash = ?", tenant, providerID, *hash)
}

func (user *User) BeforeSave(tx *gorm.DB) error {
	if changes, ok := tx.Statement.Dest.(map[string]any); ok {
		tenantLoaded := false
		tenant := 0
		for _, field := range userSubjectFields {
			raw, present := changes[field.column]
			if !present {
				continue
			}
			value, isString := raw.(string)
			if !isString && raw != nil {
				return ErrAccountBindingChanged
			}
			if value != "" && !tenantLoaded {
				var owners []struct{ SubsiteID int }
				query := tx.Session(&gorm.Session{NewDB: true}).Unscoped().Model(&User{}).Select("subsite_id")
				if user.Id > 0 {
					query = query.Where("id = ?", user.Id)
				} else if where, ok := tx.Statement.Clauses["WHERE"]; ok {
					query = query.Where(where.Expression)
				} else {
					return ErrAccountBindingChanged
				}
				if err := query.Limit(2).Find(&owners).Error; err != nil {
					return err
				}
				if len(owners) != 1 {
					return ErrAccountBindingChanged
				}
				tenant, tenantLoaded = owners[0].SubsiteID, true
			}
			hash, err := subjectHash("users", field.provider, tenant, value)
			if err != nil {
				return err
			}
			sealed, err := common.SealAuthData("users."+field.column, value)
			if err != nil {
				return err
			}
			changes[field.column] = gorm.Expr("?", sealed)
			changes[field.column+"_hash"] = hash
		}
		return nil
	}
	value := tx.Statement.ReflectValue
	if destination, ok := tx.Statement.Dest.(*User); ok {
		value = reflect.ValueOf(destination).Elem()
	}
	if destination, ok := tx.Statement.Dest.(User); ok {
		value = reflect.ValueOf(&destination).Elem()
	}
	if value.Kind() == reflect.Ptr {
		value = value.Elem()
	}
	if value.Kind() == reflect.Slice || value.Kind() == reflect.Array {
		value = reflect.ValueOf(user).Elem()
	}
	if value.Kind() != reflect.Struct {
		return nil
	}
	tenant := int(value.FieldByName("SubsiteID").Int())
	for _, field := range userSubjectFields {
		hash, err := subjectHash("users", field.provider, tenant, value.FieldByName(field.field).String())
		if err != nil {
			return err
		}
		tx.Statement.SetColumn(field.field+"Hash", hash)
	}
	return nil
}

func sealAuthMapUpdate(tx *gorm.DB, domain, column string) error {
	changes, ok := tx.Statement.Dest.(map[string]any)
	if !ok {
		return nil
	}
	raw, present := changes[column]
	if !present {
		return nil
	}
	if _, expression := raw.(clause.Expr); expression {
		return nil
	}
	value, ok := raw.(string)
	if !ok && raw != nil {
		return errors.New("invalid authentication payload update")
	}
	sealed, err := common.SealAuthData(domain, value)
	if err != nil {
		return err
	}
	changes[column] = gorm.Expr("?", sealed)
	return nil
}
func (*AuthFlow) BeforeSave(tx *gorm.DB) error {
	return sealAuthMapUpdate(tx, "auth_flows.payload", "payload")
}
func (*TwoFA) BeforeSave(tx *gorm.DB) error { return sealAuthMapUpdate(tx, "two_fas.secret", "secret") }

func (claim *ExternalIdentityClaim) BeforeSave(tx *gorm.DB) error {
	if changes, ok := tx.Statement.Dest.(map[string]any); ok {
		if _, present := changes["subject"]; present {
			return errors.New("external identity subjects are immutable")
		}
		return nil
	}
	hash, err := subjectHash("external_identity_claims", claim.Provider, claim.SubsiteID, claim.Subject)
	if err != nil {
		return err
	}
	claim.SubjectHash = hash
	return nil
}
func (binding *UserOAuthBinding) BeforeSave(tx *gorm.DB) error {
	if changes, ok := tx.Statement.Dest.(map[string]any); ok {
		raw, present := changes["provider_user_id"]
		if !present {
			return nil
		}
		subject, ok := raw.(string)
		if !ok || subject == "" || binding.Id <= 0 {
			return ErrAccountBindingChanged
		}
		hash, err := oauthBindingSubjectHash(binding.ProviderId, binding.SubsiteID, subject)
		if err != nil {
			return err
		}
		sealed, err := common.SealAuthData("user_oauth_bindings.provider_user_id", subject)
		if err != nil {
			return err
		}
		changes["provider_user_id"] = gorm.Expr("?", sealed)
		changes["subject_hash"] = hash
		return nil
	}
	hash, err := oauthBindingSubjectHash(binding.ProviderId, binding.SubsiteID, binding.ProviderUserId)
	if err != nil {
		return err
	}
	binding.SubjectHash = hash
	return nil
}
