package model

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

// UserOAuthBinding binds an external account inside its owner's tenant. User
// IDs remain global, so each user still has one binding per provider.
type UserOAuthBinding struct {
	Id             int       `json:"id" gorm:"primaryKey"`
	SubsiteID      int       `json:"subsite_id" gorm:"not null;default:0;uniqueIndex:ux_subsite_provider_userid,priority:1"`
	UserId         int       `json:"user_id" gorm:"not null;uniqueIndex:ux_user_provider"`
	ProviderId     int       `json:"provider_id" gorm:"not null;uniqueIndex:ux_user_provider;uniqueIndex:ux_subsite_provider_userid,priority:2"`
	ProviderUserId string    `json:"provider_user_id" gorm:"type:varchar(512);not null;serializer:authsealed;authdomain:user_oauth_bindings.provider_user_id;uniqueIndex:ux_subsite_provider_userid,priority:3"`
	SubjectHash    *string   `json:"-" gorm:"type:char(64);uniqueIndex:ux_oauth_binding_subject_hash"`
	CreatedAt      time.Time `json:"created_at"`
}

func (UserOAuthBinding) TableName() string {
	return "user_oauth_bindings"
}

func userSubsiteIDWithTx(tx *gorm.DB, userID int) (int, error) {
	var user User
	if err := lockForUpdate(tx.Unscoped().Select("id", "subsite_id")).First(&user, userID).Error; err != nil {
		return 0, err
	}
	return user.SubsiteID, nil
}

func GetUserOAuthBindingsByUserId(userId int) ([]*UserOAuthBinding, error) {
	var bindings []*UserOAuthBinding
	err := DB.Where("user_id = ?", userId).Find(&bindings).Error
	return bindings, err
}

func GetUserOAuthBinding(userId, providerId int) (*UserOAuthBinding, error) {
	var binding UserOAuthBinding
	if err := DB.Where("user_id = ? AND provider_id = ?", userId, providerId).First(&binding).Error; err != nil {
		return nil, err
	}
	return &binding, nil
}

func GetUserByOAuthBinding(providerId int, providerUserId string) (*User, error) {
	return GetUserByOAuthBindingInSubsite(providerId, providerUserId, 0)
}

func GetUserByOAuthBindingInSubsite(providerId int, providerUserId string, subsiteID int) (*User, error) {
	var binding UserOAuthBinding
	if err := oauthBindingSubjectQuery(DB, providerId, subsiteID, providerUserId).First(&binding).Error; err != nil {
		return nil, err
	}
	var user User
	if err := DB.Unscoped().Where("id = ? AND subsite_id = ?", binding.UserId, subsiteID).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

func IsProviderUserIdTaken(providerId int, providerUserId string) bool {
	return IsProviderUserIdTakenInSubsite(providerId, providerUserId, 0)
}

func IsProviderUserIdTakenInSubsite(providerId int, providerUserId string, subsiteID int) bool {
	var count int64
	oauthBindingSubjectQuery(DB.Model(&UserOAuthBinding{}), providerId, subsiteID, providerUserId).Count(&count)
	return count > 0
}

func CreateUserOAuthBinding(binding *UserOAuthBinding) error {
	return DB.Transaction(func(tx *gorm.DB) error { return CreateUserOAuthBindingWithTx(tx, binding) })
}

func CreateUserOAuthBindingWithTx(tx *gorm.DB, binding *UserOAuthBinding) error {
	if binding == nil || binding.UserId <= 0 || binding.ProviderId <= 0 || binding.ProviderUserId == "" {
		return errors.New("OAuth binding is invalid")
	}
	subsiteID, err := userSubsiteIDWithTx(tx, binding.UserId)
	if err != nil {
		return err
	}
	binding.SubsiteID = subsiteID
	var count int64
	if err := oauthBindingSubjectQuery(tx.Model(&UserOAuthBinding{}), binding.ProviderId, subsiteID, binding.ProviderUserId).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return errors.New("this OAuth account is already bound to another user")
	}
	binding.CreatedAt = time.Now()
	return tx.Create(binding).Error
}

func UpdateUserOAuthBinding(userId, providerId int, newProviderUserId string) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		subsiteID, err := userSubsiteIDWithTx(tx, userId)
		if err != nil {
			return err
		}
		var count int64
		if err := oauthBindingSubjectQuery(tx.Model(&UserOAuthBinding{}), providerId, subsiteID, newProviderUserId).Where("user_id <> ?", userId).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return errors.New("this OAuth account is already bound to another user")
		}
		var binding UserOAuthBinding
		err = tx.Where("user_id = ? AND provider_id = ? AND subsite_id = ?", userId, providerId, subsiteID).First(&binding).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return CreateUserOAuthBindingWithTx(tx, &UserOAuthBinding{UserId: userId, ProviderId: providerId, ProviderUserId: newProviderUserId})
		}
		if err != nil {
			return err
		}
		return tx.Model(&binding).Update("provider_user_id", newProviderUserId).Error
	})
}

func DeleteUserOAuthBinding(userId, providerId int) error {
	return DB.Where("user_id = ? AND provider_id = ?", userId, providerId).Delete(&UserOAuthBinding{}).Error
}

func deleteUserOAuthBindingsByUserId(tx *gorm.DB, userId int) error {
	return tx.Where("user_id = ?", userId).Delete(&UserOAuthBinding{}).Error
}

func GetBindingCountByProviderId(providerId int) (int64, error) {
	var count int64
	err := DB.Model(&UserOAuthBinding{}).Where("provider_id = ?", providerId).Count(&count).Error
	return count, err
}
