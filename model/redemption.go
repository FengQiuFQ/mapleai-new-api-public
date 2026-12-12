package model

import (
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/shopspring/decimal"

	"gorm.io/gorm"
)

type Redemption struct {
	Id                int            `json:"id"`
	UserId            int            `json:"user_id"`
	Key               string         `json:"key" gorm:"type:char(32);uniqueIndex"`
	KeyHash           *string        `json:"-" gorm:"type:char(64);uniqueIndex"`
	KeyPrefix         string         `json:"key_prefix" gorm:"type:varchar(4);default:''"`
	Status            int            `json:"status" gorm:"default:1"`
	Name              string         `json:"name" gorm:"index"`
	Quota             int            `json:"quota" gorm:"default:100"`
	CreatedTime       int64          `json:"created_time" gorm:"bigint"`
	RedeemedTime      int64          `json:"redeemed_time" gorm:"bigint"`
	Count             int            `json:"count" gorm:"-:all"` // only for api request
	UsedUserId        int            `json:"used_user_id"`
	DeletedAt         gorm.DeletedAt `gorm:"index"`
	ExpiredTime       int64          `json:"expired_time" gorm:"bigint"` // 过期时间，0 表示不过期
	InvoiceSourceType string         `json:"invoice_source_type" gorm:"type:varchar(24);default:'balance'"`
	InvoiceSourceRef  string         `json:"invoice_source_ref" gorm:"type:varchar(255)"`
	InvoiceAmountCNY  string         `json:"invoice_amount_cny" gorm:"type:varchar(80)"`
}

var ErrRedemptionAlreadyUsed = common.NewMessage("Redemption code already used")

func redemptionKeyHash(key string) string {
	return hex.EncodeToString(common.Sha256Raw([]byte(key)))
}

func redemptionKeyPrefix(key string) string {
	if len(key) > 4 {
		return key[:4]
	}
	return key
}

// Administrative responses never expose a redeemable code. Creation returns
// the original keys separately, once, before they leave the caller's memory.
func (redemption Redemption) MarshalJSON() ([]byte, error) {
	type alias Redemption
	visible := alias(redemption)
	prefix := redemption.KeyPrefix
	if prefix == "" && redemption.KeyHash == nil {
		prefix = redemptionKeyPrefix(redemption.Key)
	}
	visible.Key = prefix + "••••••••"
	return common.Marshal(struct {
		alias
		KeyAvailable bool `json:"key_available"`
	}{alias: visible, KeyAvailable: false})
}

func GetAllRedemptions(startIdx int, num int) (redemptions []*Redemption, total int64, err error) {
	// 开始事务
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// 获取总数
	err = tx.Model(&Redemption{}).Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// 获取分页数据
	err = tx.Order("id desc").Limit(num).Offset(startIdx).Find(&redemptions).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// 提交事务
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return redemptions, total, nil
}

func SearchRedemptions(keyword string, status string, startIdx int, num int) (redemptions []*Redemption, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&Redemption{})

	if keyword != "" {
		if id, err := strconv.Atoi(keyword); err == nil {
			query = query.Where("id = ? OR name LIKE ?", id, keyword+"%")
		} else {
			query = query.Where("name LIKE ?", keyword+"%")
		}
	}

	if status != "" {
		now := common.GetTimestamp()
		switch status {
		case "expired":
			query = query.Where(
				"status = ? AND expired_time != 0 AND expired_time < ?",
				common.RedemptionCodeStatusEnabled,
				now,
			)
		case strconv.Itoa(common.RedemptionCodeStatusEnabled):
			query = query.Where(
				"status = ? AND (expired_time = 0 OR expired_time >= ?)",
				common.RedemptionCodeStatusEnabled,
				now,
			)
		case strconv.Itoa(common.RedemptionCodeStatusDisabled):
			query = query.Where("status = ?", common.RedemptionCodeStatusDisabled)
		case strconv.Itoa(common.RedemptionCodeStatusUsed):
			query = query.Where("status = ?", common.RedemptionCodeStatusUsed)
		}
	}

	// Get total count
	err = query.Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated data
	err = query.Order("id desc").Limit(num).Offset(startIdx).Find(&redemptions).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return redemptions, total, nil
}

func GetRedemptionById(id int) (*Redemption, error) {
	if id == 0 {
		return nil, common.NewMessage("ID is empty")
	}
	redemption := Redemption{Id: id}
	var err error = nil
	err = DB.First(&redemption, "id = ?", id).Error
	return &redemption, err
}

func Redeem(key string, userId int) (quota int, err error) {
	if key == "" {
		return 0, errors.New("redemption code not provided")
	}
	if userId == 0 {
		return 0, errors.New("invalid user id")
	}
	redemption := &Redemption{}

	keyCol := "`key`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		keyCol = `"key"`
	}
	common.RandomSleep()
	err = DB.Transaction(func(tx *gorm.DB) error {
		hash := redemptionKeyHash(key)
		err := lockForUpdate(tx).Where("key_hash = ? OR ((key_hash IS NULL OR key_hash = '') AND "+keyCol+" = ?)", hash, key).First(redemption).Error
		if err != nil {
			return errors.New("invalid redemption code")
		}
		if redemption.Status != common.RedemptionCodeStatusEnabled || redemption.RedeemedTime != 0 || redemption.UsedUserId != 0 {
			return errors.New("redemption code already used")
		}
		if redemption.ExpiredTime != 0 && redemption.ExpiredTime < common.GetTimestamp() {
			return errors.New("redemption code expired")
		}
		// Compare-and-swap on status: only the transaction that flips
		// enabled -> used may credit quota, so a concurrent redeem of the
		// same code loses here even without a row lock (e.g. on SQLite).
		result := tx.Model(&Redemption{}).
			Where("id = ? AND status = ? AND redeemed_time = 0 AND used_user_id = 0", redemption.Id, common.RedemptionCodeStatusEnabled).
			Updates(map[string]any{
				"redeemed_time": common.GetTimestamp(),
				"status":        common.RedemptionCodeStatusUsed,
				"used_user_id":  userId,
				"key_hash":      hash,
				"key_prefix":    redemptionKeyPrefix(key),
				"key":           hash[:32],
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errors.New("redemption code already used")
		}
		return creditTopUpQuota(tx, userId, redemption.Quota, nil)
	})
	if err != nil {
		common.SysError(common.LogText("redemption failed: %s", err.Error()))
		return 0, ErrRedeemFailed
	}
	syncCreditUserQuotaCache(userId, redemption.Quota, common.LogText("redemption"))
	RecordLog(userId, LogTypeTopup, common.NewMessage("Topped up {{quota}} with a redemption code, code ID {{id}}", map[string]any{"quota": logger.FormatQuota(redemption.Quota), "id": redemption.Id}))
	return redemption.Quota, nil
}

func (redemption *Redemption) Insert() error {
	return redemption.InsertWithTx(DB)
}

func (redemption *Redemption) InsertWithTx(tx *gorm.DB) error {
	if redemption.InvoiceSourceType == "" {
		redemption.InvoiceSourceType = "balance"
	}
	switch redemption.InvoiceSourceType {
	case "balance", "admin_balance", "payment_balance", "invoice_fee", "invoice_fee_refund":
	default:
		return errors.New("invalid redemption funding source")
	}
	if len(redemption.InvoiceSourceRef) > 255 || strings.ContainsAny(redemption.InvoiceSourceRef, "\r\n\x00") {
		return errors.New("invalid redemption funding reference")
	}
	if redemption.InvoiceAmountCNY != "" {
		value, err := decimal.NewFromString(redemption.InvoiceAmountCNY)
		if err != nil || len(redemption.InvoiceAmountCNY) > 80 || value.Exponent() < -8 || value.Exponent() > 12 || value.Coefficient().BitLen() > 128 || !value.IsPositive() || !value.Equal(value.Round(2)) || value.GreaterThan(decimal.NewFromInt(1000000000)) {
			return errors.New("invalid redemption invoice amount")
		}
		redemption.InvoiceAmountCNY = value.StringFixed(2)
	}
	if redemption.Quota <= 0 {
		return errors.New("redemption quota must be positive")
	}
	if err := common.ValidateWalletQuota(redemption.Quota); err != nil {
		return err
	}
	if redemption.Key == "" {
		return errors.New("redemption code not provided")
	}
	hash := redemptionKeyHash(redemption.Key)
	stored := *redemption
	stored.KeyHash = &hash
	stored.KeyPrefix = redemptionKeyPrefix(redemption.Key)
	// Keep the legacy unique key column populated without storing the secret.
	// Hash-aware lookups never accept this marker as a code.
	stored.Key = hash[:32]
	if err := tx.Create(&stored).Error; err != nil {
		return err
	}
	redemption.Id, redemption.KeyHash, redemption.KeyPrefix = stored.Id, stored.KeyHash, stored.KeyPrefix
	return nil
}

func (redemption *Redemption) SelectUpdate() error {
	// This can update zero values
	return DB.Model(redemption).Select("redeemed_time", "status").Updates(redemption).Error
}

// Update Make sure your token's fields is completed, because this will update non-zero values
func (redemption *Redemption) Update() error {
	if redemption.Quota <= 0 {
		return errors.New("redemption quota must be positive")
	}
	if err := common.ValidateWalletQuota(redemption.Quota); err != nil {
		return err
	}
	if redemption.Status != common.RedemptionCodeStatusEnabled && redemption.Status != common.RedemptionCodeStatusDisabled {
		return common.NewMessage("Invalid redemption code status")
	}
	// The predicate also protects against an administrator saving an older
	// snapshot after the code has been redeemed. Redemption history is immutable.
	result := DB.Model(redemption).
		Where("status IN ? AND redeemed_time = 0 AND used_user_id = 0", []int{common.RedemptionCodeStatusEnabled, common.RedemptionCodeStatusDisabled}).
		Select("name", "status", "quota", "expired_time").Updates(redemption)
	if result.Error != nil || result.RowsAffected > 0 {
		return result.Error
	}
	// MySQL can report zero affected rows for an unchanged update.
	current, err := GetRedemptionById(redemption.Id)
	if err != nil {
		return err
	}
	if current.Status == common.RedemptionCodeStatusUsed || current.RedeemedTime != 0 || current.UsedUserId != 0 {
		return ErrRedemptionAlreadyUsed
	}
	return nil
}

func (redemption *Redemption) Delete() error {
	var err error
	err = DB.Delete(redemption).Error
	return err
}

func DeleteRedemptionById(id int) (err error) {
	if id == 0 {
		return common.NewMessage("ID is empty")
	}
	redemption := Redemption{Id: id}
	err = DB.Where(redemption).First(&redemption).Error
	if err != nil {
		return err
	}
	return redemption.Delete()
}

func DeleteInvalidRedemptions() (int64, error) {
	now := common.GetTimestamp()
	result := DB.Where("status IN ? OR (status = ? AND expired_time != 0 AND expired_time < ?)", []int{common.RedemptionCodeStatusUsed, common.RedemptionCodeStatusDisabled}, common.RedemptionCodeStatusEnabled, now).Delete(&Redemption{})
	return result.RowsAffected, result.Error
}

// BatchDeleteRedemptions soft-deletes the selected codes in one statement.
func BatchDeleteRedemptions(ids []int) (int64, error) {
	if len(ids) == 0 || len(ids) > 1000 {
		return 0, errors.New("select between 1 and 1000 redemption codes")
	}
	for _, id := range ids {
		if id <= 0 {
			return 0, errors.New("redemption IDs must be positive")
		}
	}
	result := DB.Where("id IN ?", ids).Delete(&Redemption{})
	return result.RowsAffected, result.Error
}
