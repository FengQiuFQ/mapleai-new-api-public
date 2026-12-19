package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/cryptopay"
	"github.com/QuantumNous/new-api/pkg/cryptopay/wallet"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Chain tables deliberately do not share merchant receipts or callback IDs.
// Amounts are integer strings, preserving uint256 across all three databases.
type CryptoChainConfig struct {
	ID       int `gorm:"primaryKey"`
	Revision int64
	Payload  string `gorm:"type:text"`
}
type CryptoChainVault struct {
	ID          int    `gorm:"primaryKey"`
	Revision    int64  `json:"revision"`
	Ciphertext  string `json:"-" gorm:"type:text"`
	ServerShare string `json:"-" gorm:"type:text"`
	Commitment  string `json:"-" gorm:"type:varchar(64)"`
	HotAddress  string `json:"-" gorm:"type:varchar(64)"`
}

func (v CryptoChainVault) Sealed() wallet.SealedVault {
	return wallet.SealedVault{Ciphertext: v.Ciphertext, ServerShare: v.ServerShare, Commitment: v.Commitment, HotAddress: v.HotAddress}
}

type CryptoChainAddress struct {
	ID              int    `json:"id"`
	UserID          int    `json:"user_id" gorm:"index"`
	Address         string `json:"address" gorm:"type:varchar(64);uniqueIndex"`
	DerivationIndex uint32 `json:"-" gorm:"uniqueIndex"`
	Active          bool   `json:"active"`
	CreatedAt       int64  `json:"created_at"`
}
type CryptoChainDeposit struct {
	ID          int    `json:"id"`
	Identity    string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	Chain       string `json:"chain" gorm:"type:varchar(24);index:idx_crypto_chain_state,priority:1"`
	TxHash      string `json:"tx_hash" gorm:"type:varchar(80)"`
	LogIndex    int    `json:"log_index"`
	From        string `json:"from" gorm:"column:from_address;type:varchar(64)"`
	To          string `json:"to" gorm:"column:to_address;type:varchar(64);index"`
	Token       string `json:"token" gorm:"type:varchar(64)"`
	Raw         string `json:"raw" gorm:"type:varchar(80)"`
	Decimals    int    `json:"decimals"`
	BlockNumber uint64 `json:"block_number" gorm:"type:bigint;index"`
	BlockHash   string `json:"block_hash" gorm:"type:varchar(80)"`
	UserID      int    `json:"user_id" gorm:"index"`
	State       string `json:"state" gorm:"type:varchar(24);index:idx_crypto_chain_state,priority:2"`
	CreditUSD   string `json:"credit_usd" gorm:"type:varchar(80)"`
	CreditQuota int    `json:"credit_quota" gorm:"type:bigint"`
	DebtQuota   int    `json:"debt_quota" gorm:"type:bigint"`
	Provisional bool   `json:"provisional"`
	Reason      string `json:"reason" gorm:"type:varchar(128)"`
	Version     int64  `json:"version"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}
type CryptoChainEffect struct {
	ID        int
	DepositID int    `gorm:"uniqueIndex:idx_crypto_effect,priority:1"`
	Operation string `gorm:"type:varchar(16);uniqueIndex:idx_crypto_effect,priority:2"`
	UserID    int
	Quota     int `gorm:"type:bigint"`
	Before    int `gorm:"type:bigint"`
	After     int `gorm:"type:bigint"`
	CreatedAt int64
}
type CryptoChainCursor struct {
	Chain       string `gorm:"primaryKey;type:varchar(24)"`
	BlockNumber uint64 `gorm:"type:bigint"`
	BlockHash   string `gorm:"type:varchar(80)"`
	Version     int64
	ReplayBlock uint64 `gorm:"type:bigint"`
	ReplayTurn  bool
}
type CryptoChainLease struct {
	Name           string `gorm:"primaryKey;type:varchar(64)"`
	Owner          string `gorm:"type:varchar(64)"`
	Fence          int64
	ExpiresAt      int64
	ConfigRevision int64 `gorm:"-"`
	VaultRevision  int64 `gorm:"-"`
}
type CryptoChainSweep struct {
	ID              int     `json:"id"`
	Chain           string  `json:"chain" gorm:"type:varchar(24);index"`
	Source          string  `json:"source" gorm:"type:varchar(64)"`
	Destination     string  `json:"destination" gorm:"type:varchar(64)"`
	Token           string  `json:"token" gorm:"type:varchar(64)"`
	Kind            string  `json:"kind" gorm:"type:varchar(16)"`
	ParentID        int     `json:"parent_id" gorm:"index"`
	ParentKey       *string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	ChainID         uint64  `json:"chain_id" gorm:"type:bigint"`
	Raw             string  `json:"raw" gorm:"type:varchar(80)"`
	DerivationIndex uint32  `json:"-"`
	Nonce           uint64  `json:"nonce" gorm:"type:bigint"`
	GasPrice        string  `json:"gas_price" gorm:"type:varchar(80)"`
	GasLimit        uint64  `json:"gas_limit" gorm:"type:bigint"`
	GasSpent        string  `json:"gas_spent" gorm:"type:varchar(80)"`
	SignedRaw       string  `json:"-" gorm:"type:text"`
	TxHash          string  `json:"tx_hash" gorm:"type:varchar(80)"`
	State           string  `json:"state" gorm:"type:varchar(24);index"`
	Reservation     *string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	Version         int64   `json:"version"`
	ConfigRevision  int64   `json:"config_revision"`
	VaultRevision   int64   `json:"vault_revision"`
	Reason          string  `json:"reason" gorm:"type:varchar(128)"`
	CreatedAt       int64   `json:"created_at"`
	UpdatedAt       int64   `json:"updated_at"`
	CanRevoke       bool    `json:"can_revoke" gorm:"-"`
}
type CryptoChainAudit struct {
	ID        int
	ActorID   int
	Action    string `gorm:"type:varchar(32)"`
	Resource  string `gorm:"type:varchar(96)"`
	Result    string `gorm:"type:varchar(24)"`
	CreatedAt int64
}

func recordCryptoChainAudit(tx *gorm.DB, entry CryptoChainAudit) error {
	if !common.AdminActivityLoggingEnabled {
		return nil
	}
	return tx.Create(&entry).Error
}

func MigrateCryptoChain(db *gorm.DB) error {
	if err := db.AutoMigrate(&CryptoChainConfig{}, &CryptoChainVault{}, &CryptoChainAddress{}, &CryptoChainDeposit{}, &CryptoChainEffect{}, &CryptoChainCursor{}, &CryptoChainLease{}, &CryptoChainSweep{}, &CryptoChainAudit{}); err != nil {
		return err
	}
	return MigrateCryptoSharedOrders(db)
}
func CryptoChainIdentity(chain, hash string, index int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d", chain, strings.ToLower(hash), index)))
	return hex.EncodeToString(sum[:])
}
func ReadCryptoChainConfig() (CryptoChainConfig, error) {
	var row CryptoChainConfig
	err := DB.First(&row, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return row, nil
	}
	return row, err
}
func ReadCryptoChainVault() (CryptoChainVault, error) {
	var row CryptoChainVault
	err := DB.First(&row, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return row, nil
	}
	return row, err
}

func SaveCryptoChainConfig(expected int64, payload string, actor int, rpcOnly ...bool) error {
	return saveCryptoChainConfig(expected, payload, actor, len(rpcOnly) > 0 && rpcOnly[0], nil)
}

func SaveCryptoChainConfigWithShared(expected int64, payload string, actor int, rpcOnly bool, next cryptopay.Config) error {
	return saveCryptoChainConfig(expected, payload, actor, rpcOnly, &next)
}

func saveCryptoChainConfig(expected int64, payload string, actor int, rpcOnly bool, next *cryptopay.Config) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		row, err := lockCryptoSharedAdmission(tx)
		if err != nil {
			return err
		}
		if row.Revision != expected {
			return cryptopay.ErrConflict
		}
		if next != nil {
			if err := CheckCryptoSharedConfig(tx, *next); err != nil {
				return err
			}
		}
		var pending int64
		if err := tx.Model(&CryptoChainSweep{}).Where("reservation IS NOT NULL").Count(&pending).Error; err != nil {
			return err
		}
		if pending > 0 && !rpcOnly {
			return errors.New("reconcile outstanding sweeps before changing chain configuration")
		}
		res := tx.Model(&CryptoChainConfig{}).Where("id = ? AND revision = ?", 1, expected).Updates(map[string]any{"payload": payload, "revision": expected + 1})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return cryptopay.ErrConflict
		}
		if pending > 0 {
			res := tx.Model(&CryptoChainSweep{}).Where("reservation IS NOT NULL AND config_revision = ?", expected).Updates(map[string]any{"config_revision": expected + 1, "version": gorm.Expr("version + 1"), "updated_at": time.Now().Unix()})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != pending {
				return cryptopay.ErrConflict
			}
		}
		return recordCryptoChainAudit(tx, CryptoChainAudit{ActorID: actor, Action: "configure", Resource: "global", Result: "success", CreatedAt: time.Now().Unix()})
	})
}

// Installing a different seed while any addresses or jobs exist is rejected;
// rotation of the encryption shares retains the same derived address identity.
func SaveCryptoChainVault(expected int64, sealed wallet.SealedVault, actor int, rotation bool, validate func([]CryptoChainAddress) error, expectedConfig ...int64) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		config, err := lockCryptoSharedAdmission(tx)
		if err != nil {
			return err
		}
		if len(expectedConfig) > 0 && config.Revision != expectedConfig[0] {
			return cryptopay.ErrConflict
		}
		row := CryptoChainVault{ID: 1}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).First(&row, 1).Error; err != nil {
			return err
		}
		var addresses []CryptoChainAddress
		if row.Ciphertext != "" && !rotation || row.Ciphertext == "" && rotation {
			return errors.New("wallet initialization and rotation are distinct operations")
		}
		if rotation && row.HotAddress != sealed.HotAddress {
			return errors.New("hot wallet identity must be preserved when rotating shares")
		}
		if err := tx.Find(&addresses).Error; err != nil {
			return err
		}
		if len(addresses) > 0 {
			if !rotation || validate == nil {
				return errors.New("existing deposit identities must be preserved")
			}
			if err := validate(addresses); err != nil {
				return err
			}
		}
		var pending int64
		if err := tx.Model(&CryptoChainSweep{}).Where("reservation IS NOT NULL").Count(&pending).Error; err != nil {
			return err
		}
		if pending > 0 {
			return errors.New("unfinished sweeps reserve this wallet")
		}
		res := tx.Model(&CryptoChainVault{}).Where("id = ? AND revision = ?", 1, expected).Updates(map[string]any{"revision": expected + 1, "ciphertext": sealed.Ciphertext, "server_share": sealed.ServerShare, "commitment": sealed.Commitment, "hot_address": sealed.HotAddress})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return cryptopay.ErrConflict
		}
		return recordCryptoChainAudit(tx, CryptoChainAudit{ActorID: actor, Action: "wallet_import", Resource: "global", Result: "success", CreatedAt: time.Now().Unix()})
	})
}

func AllocateCryptoChainAddress(userID int, derive func(uint32) (string, error), expected ...int64) (CryptoChainAddress, error) {
	var row CryptoChainAddress
	err := DB.Transaction(func(tx *gorm.DB) error {
		config, vault, err := lockCryptoChainRevisions(tx)
		if err != nil {
			return err
		}
		if len(expected) > 0 && expected[0] != config || len(expected) > 1 && expected[1] != vault {
			return cryptopay.ErrConflict
		}
		var user User
		if err := lockForUpdate(tx).Select("id", "status").First(&user, userID).Error; err != nil {
			return err
		}
		if user.Status != common.UserStatusEnabled {
			return errors.New("user is disabled")
		}
		err = tx.Where("user_id = ? AND active = ?", userID, true).First(&row).Error
		if err == nil {
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var last CryptoChainAddress
		err = tx.Order("derivation_index DESC").First(&last).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		index := last.DerivationIndex + 1
		if index >= 1<<31 {
			return errors.New("deposit address derivation exhausted")
		}
		address, err := derive(index)
		if err != nil {
			return err
		}
		row = CryptoChainAddress{UserID: userID, Address: strings.ToLower(address), DerivationIndex: index, Active: true, CreatedAt: time.Now().Unix()}
		return tx.Create(&row).Error
	})
	return row, err
}
func ListCryptoChainAddresses() ([]CryptoChainAddress, error) {
	var rows []CryptoChainAddress
	err := DB.Find(&rows).Error
	return rows, err
}
func FindCryptoChainAddress(userID int) (*CryptoChainAddress, error) {
	var row CryptoChainAddress
	err := DB.Where("user_id = ? AND active = ?", userID, true).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &row, err
}
func ListCryptoChainDeposits(userID int, limit int) ([]CryptoChainDeposit, error) {
	var rows []CryptoChainDeposit
	q := DB.Order("id DESC").Limit(min(max(limit, 1), 100))
	if userID > 0 {
		q = q.Where("user_id = ?", userID)
	}
	err := q.Find(&rows).Error
	return rows, err
}
func ListCryptoChainRecheck(chain string, minimum uint64, after int) ([]CryptoChainDeposit, error) {
	var rows []CryptoChainDeposit
	err := DB.Where("chain = ? AND id > ? AND (block_number >= ? OR state IN ? OR provisional = ?) AND state IN ?", chain, after, minimum, []string{"pending", "held"}, true, []string{"pending", "held", "credited"}).Order("id").Limit(500).Find(&rows).Error
	return rows, err
}

// CAS fencing is portable: row locks cover server DBs, conditional updates
// cover SQLite and stale owners. Every scan's durable commit checks its fence.
func AcquireCryptoChainLease(name, owner string, ttl time.Duration, expected ...int64) (CryptoChainLease, error) {
	var result CryptoChainLease
	now := time.Now().UnixMilli()
	err := DB.Transaction(func(tx *gorm.DB) error {
		if owner == "" || ttl <= 0 || ttl > 5*time.Minute {
			return errors.New("invalid crypto operation lease")
		}
		config, vault, err := lockCryptoChainRevisions(tx)
		if err != nil {
			return err
		}
		if len(expected) > 0 && expected[0] != config {
			return cryptopay.ErrConflict
		}
		if len(expected) > 1 && expected[1] != vault {
			return cryptopay.ErrConflict
		}
		seed := CryptoChainLease{Name: name}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&seed).Error; err != nil {
			return err
		}
		var current CryptoChainLease
		if err := lockForUpdate(tx).Where("name = ?", name).First(&current).Error; err != nil {
			return err
		}
		if current.ExpiresAt > now {
			return errors.New("crypto operation is already running")
		}
		result = CryptoChainLease{Name: name, Owner: owner, Fence: current.Fence + 1, ExpiresAt: now + ttl.Milliseconds(), ConfigRevision: config, VaultRevision: vault}
		res := tx.Model(&CryptoChainLease{}).Where("name = ? AND fence = ? AND expires_at <= ?", name, current.Fence, now).Updates(result)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return cryptopay.ErrConflict
		}
		return nil
	})
	return result, err
}
func lockCryptoChainRevisions(tx *gorm.DB) (int64, int64, error) {
	var config CryptoChainConfig
	err := lockForUpdate(tx).First(&config, 1).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, 0, err
	}
	var vault CryptoChainVault
	err = lockForUpdate(tx).First(&vault, 1).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, 0, err
	}
	return config.Revision, vault.Revision, nil
}
func checkCryptoChainLease(tx *gorm.DB, lease CryptoChainLease) error {
	config, vault, err := lockCryptoChainRevisions(tx)
	if err != nil {
		return err
	}
	if config != lease.ConfigRevision || vault != lease.VaultRevision {
		return cryptopay.ErrConflict
	}
	var current CryptoChainLease
	err = lockForUpdate(tx).Where("name = ?", lease.Name).First(&current).Error
	if err != nil {
		return err
	}
	if current.Owner != lease.Owner || current.Fence != lease.Fence || current.ExpiresAt <= time.Now().UnixMilli() {
		return cryptopay.ErrConflict
	}
	return nil
}
func CheckCryptoChainLease(lease CryptoChainLease) error {
	return DB.Transaction(func(tx *gorm.DB) error { return checkCryptoChainLease(tx, lease) })
}
func ReadCryptoChainDeposit(id int) (CryptoChainDeposit, error) {
	var row CryptoChainDeposit
	err := DB.First(&row, id).Error
	return row, err
}
func ReleaseCryptoChainLease(lease CryptoChainLease) error {
	return DB.Model(&CryptoChainLease{}).Where("name = ? AND owner = ? AND fence = ?", lease.Name, lease.Owner, lease.Fence).Update("expires_at", 0).Error
}

func RecordCryptoChainDeposit(lease CryptoChainLease, deposit CryptoChainDeposit) (CryptoChainDeposit, error) {
	deposit.Identity = CryptoChainIdentity(deposit.Chain, deposit.TxHash, deposit.LogIndex)
	deposit.CreatedAt = time.Now().Unix()
	deposit.UpdatedAt = deposit.CreatedAt
	deposit.State = "pending"
	deposit.Version = 1
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := checkCryptoChainLease(tx, lease); err != nil {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&deposit).Error; err != nil {
			return err
		}
		var existing CryptoChainDeposit
		if err := tx.Where("identity = ?", deposit.Identity).First(&existing).Error; err != nil {
			return err
		}
		if existing.Raw != deposit.Raw || existing.To != deposit.To || existing.From != deposit.From || existing.Token != deposit.Token {
			return cryptopay.ErrConflict
		}
		if existing.BlockHash != deposit.BlockHash || existing.BlockNumber != deposit.BlockNumber {
			if existing.State != "reverted" {
				return cryptopay.ErrConflict
			}
			res := tx.Model(&existing).Where("version = ? AND state = ?", existing.Version, "reverted").Updates(map[string]any{"state": "pending", "block_hash": deposit.BlockHash, "block_number": deposit.BlockNumber, "version": existing.Version + 1, "reason": "", "updated_at": deposit.UpdatedAt})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return cryptopay.ErrConflict
			}
			existing.State = "pending"
			existing.BlockHash = deposit.BlockHash
			existing.BlockNumber = deposit.BlockNumber
			existing.Version++
		}
		deposit = existing
		return nil
	})
	return deposit, err
}

func CreditCryptoChainDeposit(lease CryptoChainLease, id int, quota int, usd string, provisional bool) (bool, error) {
	var effect *CryptoChainEffect
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := checkCryptoChainLease(tx, lease); err != nil {
			return err
		}
		var row CryptoChainDeposit
		if err := lockForUpdate(tx).First(&row, id).Error; err != nil {
			return err
		}
		if row.State == "credited" {
			return nil
		}
		if (row.State != "pending" && row.State != "held") || row.UserID <= 0 || quota <= 0 {
			return cryptopay.ErrConflict
		}
		var user User
		if err := lockForUpdate(tx).Select("id", "status").First(&user, row.UserID).Error; err != nil {
			return err
		}
		if user.Status != common.UserStatusEnabled {
			if row.State == "held" {
				return nil
			}
			return tx.Model(&row).Where("version = ?", row.Version).Updates(map[string]any{"state": "held", "reason": "deposit account is disabled", "version": row.Version + 1, "updated_at": time.Now().Unix()}).Error
		}
		before, after, err := ApplyUserWalletDeltaTx(tx, row.UserID, quota)
		if err != nil {
			return err
		}
		res := tx.Model(&row).Where("version = ? AND state IN ?", row.Version, []string{"pending", "held"}).Updates(map[string]any{"state": "credited", "credit_quota": quota, "credit_usd": usd, "provisional": provisional, "version": row.Version + 1, "updated_at": time.Now().Unix(), "reason": ""})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return cryptopay.ErrConflict
		}
		effect = &CryptoChainEffect{DepositID: id, Operation: "credit", UserID: row.UserID, Quota: quota, Before: before, After: after, CreatedAt: time.Now().Unix()}
		return tx.Create(effect).Error
	})
	if err == nil && effect != nil {
		SyncCommittedUserWalletDelta(effect.UserID, effect.Quota, "crypto_chain_credit")
	}
	return effect != nil && err == nil, err
}

func FinalizeCryptoChainDeposit(lease CryptoChainLease, id int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := checkCryptoChainLease(tx, lease); err != nil {
			return err
		}
		return tx.Model(&CryptoChainDeposit{}).Where("id = ? AND state = ? AND provisional = ?", id, "credited", true).Updates(map[string]any{"provisional": false, "version": gorm.Expr("version + 1"), "updated_at": time.Now().Unix()}).Error
	})
}
func CancelPreparedCryptoChainSweep(lease CryptoChainLease, id int, version int64) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := checkCryptoChainLease(tx, lease); err != nil {
			return err
		}
		var row CryptoChainSweep
		if err := lockForUpdate(tx).First(&row, id).Error; err != nil {
			return err
		}
		if row.Version != version || row.SignedRaw != "" || row.TxHash != "" || row.Kind != "deposit" || (row.State != "prepared" && row.State != "funding" && row.State != "manual_review") {
			return cryptopay.ErrConflict
		}
		var pending int64
		if err := tx.Model(&CryptoChainSweep{}).Where("parent_id = ? AND state NOT IN ?", id, []string{"swept", "cancelled", "failed"}).Count(&pending).Error; err != nil {
			return err
		}
		if pending > 0 {
			return errors.New("reconcile gas funding before cancelling its parent")
		}
		res := tx.Model(&row).Where("version = ?", version).Updates(map[string]any{"state": "cancelled", "reservation": nil, "version": version + 1, "updated_at": time.Now().Unix()})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return cryptopay.ErrConflict
		}
		return nil
	})
}

// Revocation has a durable unique effect. Already-spent provisional credit
// becomes an explicit debt with a disabled account, never a negative wallet.
func RevokeCryptoChainDeposit(lease CryptoChainLease, id int, reason string) (bool, error) {
	var effect *CryptoChainEffect
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := checkCryptoChainLease(tx, lease); err != nil {
			return err
		}
		var row CryptoChainDeposit
		if err := lockForUpdate(tx).First(&row, id).Error; err != nil {
			return err
		}
		if row.State == "revoked" || row.State == "manual_review" {
			return nil
		}
		if row.State == "pending" || row.State == "held" {
			return tx.Model(&row).Updates(map[string]any{"state": "reverted", "reason": reason, "version": row.Version + 1}).Error
		}
		if row.State != "credited" {
			return cryptopay.ErrConflict
		}
		if !row.Provisional {
			return tx.Model(&row).Updates(map[string]any{"state": "manual_review", "reason": "finalized deposit reorganization", "version": row.Version + 1}).Error
		}
		var user User
		if err := lockForUpdate(tx).Select("id", "quota").First(&user, row.UserID).Error; err != nil {
			return err
		}
		debit := min(user.Quota, row.CreditQuota)
		before, after, err := ApplyUserWalletDeltaTx(tx, row.UserID, -debit)
		if err != nil {
			return err
		}
		debt := row.CreditQuota - debit
		state := "revoked"
		if debt > 0 {
			state = "manual_review"
			if _, err := IncrementUserAuthVersionWithTx(tx, row.UserID); err != nil {
				return err
			}
			if err := tx.Model(&User{}).Where("id = ?", row.UserID).Update("status", common.UserStatusDisabled).Error; err != nil {
				return err
			}
		}
		res := tx.Model(&row).Where("version = ?", row.Version).Updates(map[string]any{"state": state, "debt_quota": debt, "reason": reason, "version": row.Version + 1, "updated_at": time.Now().Unix()})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return cryptopay.ErrConflict
		}
		effect = &CryptoChainEffect{DepositID: id, Operation: "revoke", UserID: row.UserID, Quota: -debit, Before: before, After: after, CreatedAt: time.Now().Unix()}
		return tx.Create(effect).Error
	})
	if err == nil && effect != nil {
		SyncCommittedUserWalletDelta(effect.UserID, effect.Quota, "crypto_chain_revoke")
		_ = PublishUserAuthCache(effect.UserID)
	}
	return err == nil && effect != nil, err
}
func ReadCryptoChainCursor(chain string) (CryptoChainCursor, error) {
	var row CryptoChainCursor
	err := DB.Where("chain = ?", chain).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return CryptoChainCursor{Chain: chain}, nil
	}
	return row, err
}
func SaveCryptoChainCursor(lease CryptoChainLease, cursor CryptoChainCursor, block uint64, hash string) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := checkCryptoChainLease(tx, lease); err != nil {
			return err
		}
		seed := CryptoChainCursor{Chain: cursor.Chain}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&seed).Error; err != nil {
			return err
		}
		res := tx.Model(&CryptoChainCursor{}).Where("chain = ? AND version = ?", cursor.Chain, cursor.Version).Updates(map[string]any{"block_number": block, "block_hash": hash, "version": cursor.Version + 1, "replay_turn": cursor.ReplayTurn, "replay_block": cursor.ReplayBlock})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return cryptopay.ErrConflict
		}
		return nil
	})
}
func SaveCryptoChainReplay(lease CryptoChainLease, cursor CryptoChainCursor, next uint64) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := checkCryptoChainLease(tx, lease); err != nil {
			return err
		}
		res := tx.Model(&CryptoChainCursor{}).Where("chain = ? AND version = ?", cursor.Chain, cursor.Version).Updates(map[string]any{"replay_block": next, "replay_turn": false, "version": cursor.Version + 1})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return cryptopay.ErrConflict
		}
		return nil
	})
}

func CreateCryptoChainSweep(lease CryptoChainLease, row *CryptoChainSweep) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := checkCryptoChainLease(tx, lease); err != nil {
			return err
		}
		if row.Kind == "gas" {
			key := fmt.Sprint(row.ParentID)
			row.ParentKey = &key
			var parent CryptoChainSweep
			if err := lockForUpdate(tx).First(&parent, row.ParentID).Error; err != nil {
				return err
			}
			if parent.Kind != "deposit" || parent.State != "funding" || parent.Chain != row.Chain || parent.Source != row.Destination {
				return cryptopay.ErrConflict
			}
		}
		row.State = "prepared"
		row.Version = 1
		row.CreatedAt = time.Now().Unix()
		row.UpdatedAt = row.CreatedAt
		// A source has only one outstanding nonce reservation across all assets.
		key := CryptoChainIdentity(row.Chain, row.Source, 0)
		row.Reservation = &key
		return tx.Create(row).Error
	})
}
func SaveCryptoChainSweep(lease CryptoChainLease, row *CryptoChainSweep, expected string, next string, raw, hash, reason string) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := checkCryptoChainLease(tx, lease); err != nil {
			return err
		}
		updates := map[string]any{"state": next, "version": row.Version + 1, "updated_at": time.Now().Unix(), "reason": reason}
		if row.GasSpent != "" {
			updates["gas_spent"] = row.GasSpent
		}
		if raw != "" {
			updates["signed_raw"] = raw
			updates["tx_hash"] = hash
		}
		if next == "swept" || next == "cancelled" || next == "failed" {
			updates["reservation"] = nil
		}
		res := tx.Model(&CryptoChainSweep{}).Where("id = ? AND version = ? AND state = ?", row.ID, row.Version, expected).Updates(updates)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return cryptopay.ErrConflict
		}
		row.State = next
		row.Version++
		row.Reason = reason
		if raw != "" {
			row.SignedRaw = raw
			row.TxHash = hash
		}
		return nil
	})
}
func ListCryptoChainSweeps(limit int) ([]CryptoChainSweep, error) {
	var rows []CryptoChainSweep
	err := DB.Order("id DESC").Limit(min(max(limit, 1), 100)).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	var parents []int
	for _, row := range rows {
		if row.Kind == "deposit" && row.SignedRaw == "" && row.TxHash == "" && (row.State == "prepared" || row.State == "funding" || row.State == "manual_review") {
			parents = append(parents, row.ID)
		}
	}
	if len(parents) == 0 {
		return rows, nil
	}
	var blocked []int
	if err := DB.Model(&CryptoChainSweep{}).Where("parent_id IN ? AND state NOT IN ?", parents, []string{"swept", "cancelled", "failed"}).Distinct().Pluck("parent_id", &blocked).Error; err != nil {
		return nil, err
	}
	blockedSet := make(map[int]bool, len(blocked))
	for _, id := range blocked {
		blockedSet[id] = true
	}
	for i := range rows {
		row := &rows[i]
		row.CanRevoke = row.Kind == "deposit" && row.SignedRaw == "" && row.TxHash == "" && !blockedSet[row.ID] && (row.State == "prepared" || row.State == "funding" || row.State == "manual_review")
	}
	return rows, nil
}
func ReadCryptoChainSweep(id int) (CryptoChainSweep, error) {
	var row CryptoChainSweep
	err := DB.First(&row, id).Error
	return row, err
}
func CryptoChainSweptRaw(chain, address, token string) ([]string, error) {
	var amounts []string
	err := DB.Model(&CryptoChainSweep{}).Where("chain = ? AND source = ? AND token = ? AND state = ? AND kind = ?", chain, address, token, "swept", "deposit").Pluck("raw", &amounts).Error
	return amounts, err
}

func ListUnfinishedCryptoChainSweeps(after int) ([]CryptoChainSweep, error) {
	var rows []CryptoChainSweep
	err := DB.Where("id > ? AND state IN ?", after, []string{"prepared", "funding", "signed", "broadcast"}).Order("id").Limit(100).Find(&rows).Error
	return rows, err
}
func FindCryptoChainFunding(parentID int) (*CryptoChainSweep, error) {
	var row CryptoChainSweep
	err := DB.Where("parent_id = ? AND kind = ?", parentID, "gas").First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &row, err
}
func CryptoChainFundsUnderReview(chain, address string) (bool, error) {
	var n int64
	err := DB.Model(&CryptoChainDeposit{}).Where("chain = ? AND to_address = ? AND state IN ?", chain, address, []string{"manual_review", "revoked"}).Count(&n).Error
	return n > 0, err
}

func CryptoChainCreditedRaw(chain, address, token string) ([]string, error) {
	var amounts []string
	err := DB.Model(&CryptoChainDeposit{}).Where("chain = ? AND to_address = ? AND token = ? AND state = ? AND provisional = ?", chain, address, token, "credited", false).Pluck("raw", &amounts).Error
	return amounts, err
}
func CryptoChainGasSpent(chain, address string) ([]string, error) {
	var amounts []string
	err := DB.Model(&CryptoChainSweep{}).Where("chain = ? AND source = ? AND state IN ? AND gas_spent <> ?", chain, address, []string{"swept", "failed"}, "").Pluck("gas_spent", &amounts).Error
	return amounts, err
}
func CryptoChainDailyGasReserved(chain string, since int64) ([]CryptoChainSweep, error) {
	var rows []CryptoChainSweep
	err := DB.Where("chain = ? AND kind = ? AND created_at >= ? AND state <> ?", chain, "gas", since, "cancelled").Find(&rows).Error
	return rows, err
}
