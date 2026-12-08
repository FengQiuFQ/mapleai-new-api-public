package model

// Shared-address behavior derives from sub2api at 77003c18. The host adapter
// keeps integer amounts, portable row locks and wallet effects in one transaction.
// Source attribution and LGPL terms are retained in pkg/cryptopay/SOURCE.json.
import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/cryptopay"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type CryptoSharedOrder struct {
	ID                    int     `json:"id"`
	OrderNo               string  `json:"order_no" gorm:"type:varchar(40);uniqueIndex"`
	UserID                int     `json:"user_id" gorm:"index"`
	Chain                 string  `json:"chain" gorm:"type:varchar(24);index"`
	TokenSymbol           string  `json:"token_symbol" gorm:"type:varchar(20)"`
	TokenContract         string  `json:"token_contract" gorm:"type:varchar(64)"`
	ReceiveAddress        string  `json:"receive_address" gorm:"type:varchar(64)"`
	BaseAmount            string  `json:"base_amount" gorm:"type:varchar(80)"`
	PayableAmount         string  `json:"payable_amount" gorm:"type:varchar(80)"`
	Raw                   string  `json:"payable_raw_units" gorm:"type:varchar(80)"`
	Decimals              int     `json:"token_decimals"`
	CreditRate            string  `json:"credit_rate" gorm:"type:varchar(80)"`
	CreditBaseRate        string  `json:"credit_base_rate" gorm:"type:varchar(80)"`
	CreditBonusPercent    string  `json:"credit_bonus_percent" gorm:"type:varchar(32)"`
	CreditRateSource      string  `json:"credit_rate_source" gorm:"type:varchar(40)"`
	CreditRateAt          int64   `json:"credit_rate_at"`
	ExpectedCredit        string  `json:"expected_credit" gorm:"type:varchar(80)"`
	ExpectedQuota         int     `json:"-" gorm:"type:bigint"`
	Status                string  `json:"status" gorm:"type:varchar(24);index"`
	TxHash                string  `json:"tx_hash" gorm:"type:varchar(80);index"`
	LogIndex              int     `json:"log_index"`
	FromAddress           string  `json:"from_address" gorm:"type:varchar(64)"`
	BlockNumber           uint64  `json:"block_number" gorm:"type:bigint"`
	BlockHash             string  `json:"-" gorm:"type:varchar(80)"`
	BlockTimestamp        int64   `json:"block_timestamp"`
	Confirmations         uint64  `json:"confirmations" gorm:"type:bigint"`
	RequiredConfirmations uint64  `json:"required_confirmations" gorm:"type:bigint"`
	ReorgWindow           uint64  `json:"-" gorm:"type:bigint"`
	ManualConfirmNote     string  `json:"manual_confirm_note" gorm:"type:text"`
	ReceiptIdentity       *string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	SlotKey               *string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	CooldownUntil         int64   `json:"-"`
	ExpiresAt             int64   `json:"expires_at" gorm:"index"`
	PaidAt                int64   `json:"paid_at"`
	CancelledAt           int64   `json:"cancelled_at"`
	CreatedAt             int64   `json:"created_at"`
	UpdatedAt             int64   `json:"updated_at"`
	Version               int64   `json:"version"`
}

type CryptoSharedReceipt struct {
	ID             int
	Identity       string `gorm:"type:varchar(64);uniqueIndex"`
	Chain          string `gorm:"type:varchar(24);index"`
	TxHash         string `gorm:"type:varchar(80)"`
	LogIndex       int
	FromAddress    string `gorm:"type:varchar(64)"`
	ReceiveAddress string `gorm:"type:varchar(64)"`
	TokenContract  string `gorm:"type:varchar(64)"`
	Raw            string `gorm:"type:varchar(80)"`
	Decimals       int
	BlockNumber    uint64 `gorm:"type:bigint"`
	BlockHash      string `gorm:"type:varchar(80)"`
	BlockTimestamp int64
	OrderID        int    `gorm:"index"`
	State          string `gorm:"type:varchar(24);index"`
	Reason         string `gorm:"type:varchar(128)"`
	Superseded     bool
	CreatedAt      int64
	UpdatedAt      int64
}

type CryptoSharedEffect struct {
	ID        int
	OrderID   int `gorm:"uniqueIndex"`
	UserID    int
	Quota     int `gorm:"type:bigint"`
	Before    int `gorm:"type:bigint"`
	After     int `gorm:"type:bigint"`
	CreatedAt int64
}

func MigrateCryptoSharedOrders(db *gorm.DB) error {
	return db.AutoMigrate(&CryptoSharedOrder{}, &CryptoSharedReceipt{}, &CryptoSharedEffect{})
}

func sharedRule(code, message string) error { return cryptopay.Rule(code, message) }

// Config lock ordering is config -> user -> order/receipt. A no-op update also
// obtains SQLite's writer lock before any admission read, matching server DBs.
func lockCryptoSharedAdmission(tx *gorm.DB) (CryptoChainConfig, error) {
	row := CryptoChainConfig{ID: 1}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return row, err
	}
	if err := tx.Model(&CryptoChainConfig{}).Where("id = ?", 1).UpdateColumn("revision", gorm.Expr("revision")).Error; err != nil {
		return row, err
	}
	err := lockForUpdate(tx).First(&row, 1).Error
	return row, err
}

func expireCryptoSharedOrders(tx *gorm.DB, now int64) error {
	if err := tx.Model(&CryptoSharedOrder{}).Where("status = ? AND tx_hash = ? AND expires_at <= ?", "pending", "", now).Updates(map[string]any{"status": "expired", "updated_at": now, "version": gorm.Expr("version + 1")}).Error; err != nil {
		return err
	}
	return tx.Model(&CryptoSharedOrder{}).Where("slot_key IS NOT NULL AND cooldown_until <= ? AND status NOT IN ? AND (tx_hash = ? OR status = ?)", now, []string{"pending", "confirming"}, "", "paid").Update("slot_key", nil).Error
}

func cryptoSharedSlot(chain, address, token, raw string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{chain, strings.ToLower(address), strings.ToLower(token), raw}, "|")))
	return hex.EncodeToString(sum[:])
}

func CreateCryptoSharedOrder(userID int, chainName, token, amount string, decode func(CryptoChainConfig) (cryptopay.Config, error)) (CryptoSharedOrder, error) {
	var result CryptoSharedOrder
	if userID <= 0 || decode == nil || len(amount) == 0 || len(amount) > 64 || strings.ContainsAny(amount, "+-eE ") {
		return result, sharedRule("INVALID_SHARED_ORDER", "Enter a positive amount with at most two decimal places")
	}
	base, err := decimal.NewFromString(amount)
	if err != nil || !base.IsPositive() || base.Exponent() < -2 {
		return result, sharedRule("INVALID_SHARED_ORDER", "Enter a positive amount with at most two decimal places")
	}
	random, err := rand.Int(rand.Reader, big.NewInt(100))
	if err != nil {
		return result, err
	}
	identity := make([]byte, 16)
	if _, err := rand.Read(identity); err != nil {
		return result, err
	}
	orderNo := "CS" + hex.EncodeToString(identity)
	err = DB.Transaction(func(tx *gorm.DB) error {
		row, err := lockCryptoSharedAdmission(tx)
		if err != nil {
			return err
		}
		cfg, err := decode(row)
		if err != nil {
			return err
		}
		entry, enabled := cfg.SharedChain(chainName)
		if !enabled {
			return sharedRule("CRYPTO_SHARED_DISABLED", "Shared-address deposits are disabled")
		}
		var chain cryptopay.Chain
		for _, candidate := range cfg.Chains {
			if candidate.Name == chainName {
				chain = candidate
				break
			}
		}
		asset, accepted := chain.Asset(token)
		acceptedToken := false
		for _, candidate := range entry.Tokens {
			acceptedToken = acceptedToken || strings.EqualFold(candidate, token)
		}
		if !accepted || !acceptedToken || asset.Token == "native" {
			return sharedRule("INVALID_SHARED_ORDER", "Choose a configured shared deposit asset")
		}
		shared := cfg.SharedAddress
		minimum, _ := decimal.NewFromString(shared.MinAmount)
		maximum, _ := decimal.NewFromString(shared.MaxAmount)
		if base.LessThan(minimum) || base.GreaterThan(maximum) {
			return sharedRule("INVALID_SHARED_ORDER", "Amount is outside the shared deposit limits")
		}
		var user User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			return err
		}
		if user.Status != common.UserStatusEnabled || user.SubsiteID != 0 {
			return sharedRule("CRYPTO_SHARED_USER_INACTIVE", "This account cannot create a shared deposit order")
		}
		now := time.Now().Unix()
		if err := expireCryptoSharedOrders(tx, now); err != nil {
			return err
		}
		var active int64
		if err := tx.Model(&CryptoSharedOrder{}).Where("user_id = ? AND status IN ?", userID, []string{"pending", "confirming"}).Count(&active).Error; err != nil {
			return err
		}
		if active >= int64(shared.MaxActiveOrdersPerUser) {
			return sharedRule("SHARED_ORDER_ACTIVE_LIMIT", "Finish or cancel the existing deposit order first")
		}
		var latest CryptoSharedOrder
		err = tx.Where("user_id = ? AND status IN ?", userID, []string{"paid", "cancelled", "expired"}).Order("updated_at DESC").First(&latest).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		closed := latest.ExpiresAt
		if latest.PaidAt > 0 {
			closed = latest.PaidAt
		}
		if latest.CancelledAt > 0 {
			closed = latest.CancelledAt
		}
		if latest.ID > 0 && closed+int64(shared.UserCooldownSeconds) > now {
			return sharedRule("SHARED_ORDER_COOLDOWN", "Wait before creating another deposit order")
		}
		step, _ := decimal.NewFromString(shared.AmountStep)
		var payable decimal.Decimal
		var raw, slot string
		found := false
		for attempt := range 100 {
			payable = base.Add(step.Mul(decimal.NewFromInt(int64((int(random.Int64())+attempt)%100 + 1))))
			units := payable.Shift(int32(asset.Decimals))
			if !units.Equal(units.Truncate(0)) || units.Coefficient().BitLen() > 256 {
				return sharedRule("INVALID_SHARED_ORDER", "Asset precision does not support the amount step")
			}
			raw = units.StringFixed(0)
			slot = cryptoSharedSlot(chainName, entry.ReceiveAddress, asset.Token, raw)
			var occupied int64
			if err := tx.Model(&CryptoSharedOrder{}).Where("slot_key = ?", slot).Count(&occupied).Error; err != nil {
				return err
			}
			if occupied == 0 {
				found = true
				break
			}
		}
		if !found {
			return sharedRule("SHARED_ORDER_SLOTS_EXHAUSTED", "All amount slots are occupied; choose a different base amount")
		}
		baseRate, err := decimal.NewFromString(asset.USDPerUnit)
		if err != nil || !baseRate.IsPositive() {
			return sharedRule("CRYPTO_RATE_UNAVAILABLE", "The configured credit rate is unavailable")
		}
		bonus, _ := decimal.NewFromString(shared.BonusPercent)
		rate := baseRate.Mul(decimal.NewFromInt(1).Add(bonus.Div(decimal.NewFromInt(100))))
		credit := payable.Mul(rate).Round(3)
		quota, err := common.WalletQuotaFromDecimalStrict(credit.Mul(decimal.NewFromInt(int64(common.QuotaPerUnit))))
		if err != nil || quota <= 0 {
			return sharedRule("INVALID_SHARED_ORDER", "The quoted wallet credit exceeds supported limits")
		}
		expires := now + int64(shared.OrderTTLMinutes)*60
		result = CryptoSharedOrder{OrderNo: orderNo, UserID: userID, Chain: chainName, TokenSymbol: asset.Symbol, TokenContract: strings.ToLower(asset.Token), ReceiveAddress: strings.ToLower(entry.ReceiveAddress), BaseAmount: base.String(), PayableAmount: payable.String(), Raw: raw, Decimals: asset.Decimals, CreditRate: rate.String(), CreditBaseRate: baseRate.String(), CreditBonusPercent: bonus.String(), CreditRateSource: "configured", CreditRateAt: now, ExpectedCredit: credit.String(), ExpectedQuota: quota, Status: "pending", LogIndex: -1, RequiredConfirmations: cryptopay.SharedConfirmationFloor(chainName, chain.Confirmations), SlotKey: &slot, ExpiresAt: expires, CooldownUntil: expires + int64(shared.SlotReuseCooldownMinutes)*60, CreatedAt: now, UpdatedAt: now, Version: 1}
		result.ReorgWindow = max(chain.ReorgWindow, result.RequiredConfirmations)
		return tx.Create(&result).Error
	})
	return result, err
}

type CryptoSharedObservation struct {
	Chain, TxHash, From, To, Token, Raw, BlockHash    string
	LogIndex, Decimals                                int
	BlockNumber, Confirmations, Required, ReorgWindow uint64
	BlockTimestamp                                    int64
	Final                                             bool
	ManualOrderID                                     int
	ExpectedVersion                                   int64
	Note                                              string
}

func sharedObservationMatches(order CryptoSharedOrder, observation CryptoSharedObservation) bool {
	return order.Chain == observation.Chain && strings.EqualFold(order.ReceiveAddress, observation.To) && strings.EqualFold(order.TokenContract, observation.Token) && order.Raw == observation.Raw && order.Decimals == observation.Decimals
}

// ObserveCryptoSharedTransfer is called only with receipt/canonical/time evidence.
// It binds before crediting and writes one wallet effect in the same transaction.
func ObserveCryptoSharedTransfer(lease CryptoChainLease, observation CryptoSharedObservation) (CryptoSharedOrder, bool, error) {
	var result CryptoSharedOrder
	var effect *CryptoSharedEffect
	if observation.BlockTimestamp <= 0 || observation.LogIndex < 0 || observation.Raw == "" || observation.Token == "native" || utf8.RuneCountInString(observation.Note) > 200 {
		return result, false, sharedRule("INVALID_SHARED_CONFIRM", "Invalid shared deposit evidence")
	}
	identity := CryptoChainIdentity(observation.Chain, observation.TxHash, observation.LogIndex)
	err := DB.Transaction(func(tx *gorm.DB) error {
		if _, err := lockCryptoSharedAdmission(tx); err != nil {
			return err
		}
		if err := checkCryptoChainLease(tx, lease); err != nil {
			return err
		}
		var receipt CryptoSharedReceipt
		err := lockForUpdate(tx).Where("identity = ?", identity).First(&receipt).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if receipt.ID > 0 && (receipt.Superseded || receipt.ReceiveAddress != strings.ToLower(observation.To) || receipt.TokenContract != strings.ToLower(observation.Token) || receipt.Raw != observation.Raw) {
			return sharedRule("SHARED_BOUND_TX_MISMATCH", "The transaction identity conflicts with a recorded shared deposit")
		}
		if receipt.State == "credited" {
			if observation.ManualOrderID > 0 && observation.ManualOrderID != receipt.OrderID {
				return sharedRule("TX_ALREADY_USED", "The transaction already settled another order")
			}
			if receipt.BlockNumber != observation.BlockNumber || !strings.EqualFold(receipt.BlockHash, observation.BlockHash) || receipt.FromAddress != strings.ToLower(observation.From) {
				if err := tx.Model(&CryptoSharedOrder{}).Where("id = ?", receipt.OrderID).Updates(map[string]any{"status": "manual_review", "updated_at": time.Now().Unix(), "version": gorm.Expr("version + 1")}).Error; err != nil {
					return err
				}
				if err := tx.Model(&receipt).Updates(map[string]any{"state": "manual_review", "reason": "finalized shared transfer changed"}).Error; err != nil {
					return err
				}
			}
			return tx.First(&result, receipt.OrderID).Error
		}
		if receipt.State == "manual_review" || receipt.State == "reverted" && receipt.Reason != "reorg_receipt_missing" && receipt.Reason != "reorg_noncanonical" {
			return sharedRule("TX_ALREADY_USED", "This recorded transfer requires manual review")
		}
		q := lockForUpdate(tx).Where("receipt_identity = ?", identity)
		err = q.First(&result).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if observation.ManualOrderID > 0 {
				err = lockForUpdate(tx).First(&result, observation.ManualOrderID).Error
				if err == nil && (result.Version != observation.ExpectedVersion || result.Status == "paid" || result.Status == "manual_review") {
					return cryptopay.ErrConflict
				}
			} else {
				// Same transaction may be reincluded at a different log index. Only
				// an unpaid binding can move, and its old receipt is superseded.
				err = lockForUpdate(tx).Where("chain = ? AND tx_hash = ? AND status = ? AND receive_address = ? AND token_contract = ? AND raw = ?", observation.Chain, strings.ToLower(observation.TxHash), "confirming", strings.ToLower(observation.To), strings.ToLower(observation.Token), observation.Raw).First(&result).Error
				if errors.Is(err, gorm.ErrRecordNotFound) {
					err = lockForUpdate(tx).Where("chain = ? AND receive_address = ? AND token_contract = ? AND raw = ? AND tx_hash = ? AND status IN ? AND created_at <= ? AND expires_at >= ?", observation.Chain, strings.ToLower(observation.To), strings.ToLower(observation.Token), observation.Raw, "", []string{"pending", "confirming", "expired"}, observation.BlockTimestamp, observation.BlockTimestamp).Order("id").First(&result).Error
				}
			}
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil && !sharedObservationMatches(result, observation) {
			return sharedRule("SHARED_BOUND_TX_MISMATCH", "The transaction differs from the bound shared order")
		}
		if err == nil && result.Status == "manual_review" {
			return sharedRule("TX_ALREADY_USED", "This order requires manual review")
		}
		if err == nil && (observation.BlockTimestamp < result.CreatedAt || observation.ManualOrderID == 0 && observation.BlockTimestamp > result.ExpiresAt) {
			return sharedRule("TX_BEFORE_ORDER_CREATED", "The transfer timestamp is outside the order payment window")
		}
		if err == nil && result.ReceiptIdentity != nil && *result.ReceiptIdentity != identity {
			if result.TxHash != strings.ToLower(observation.TxHash) || result.Status != "confirming" {
				return sharedRule("TX_ALREADY_USED", "The order is already bound to another transaction")
			}
			if err := tx.Model(&CryptoSharedReceipt{}).Where("identity = ? AND state <> ?", *result.ReceiptIdentity, "credited").Updates(map[string]any{"superseded": true, "state": "reverted", "reason": "superseded by canonical reinclusion"}).Error; err != nil {
				return err
			}
		}
		now := time.Now().Unix()
		if receipt.ID == 0 {
			receipt = CryptoSharedReceipt{Identity: identity, Chain: observation.Chain, TxHash: strings.ToLower(observation.TxHash), LogIndex: observation.LogIndex, FromAddress: strings.ToLower(observation.From), ReceiveAddress: strings.ToLower(observation.To), TokenContract: strings.ToLower(observation.Token), Raw: observation.Raw, Decimals: observation.Decimals, CreatedAt: now}
		}
		receipt.BlockNumber, receipt.BlockHash, receipt.BlockTimestamp, receipt.UpdatedAt = observation.BlockNumber, strings.ToLower(observation.BlockHash), observation.BlockTimestamp, now
		if errors.Is(err, gorm.ErrRecordNotFound) {
			receipt.State, receipt.Reason = "ignored", "shared_order_unmatched"
			var prior CryptoSharedOrder
			if tx.Where("chain = ? AND receive_address = ? AND token_contract = ? AND raw = ? AND created_at <= ? AND status IN ?", observation.Chain, strings.ToLower(observation.To), strings.ToLower(observation.Token), observation.Raw, observation.BlockTimestamp, []string{"cancelled", "expired"}).Order("id DESC").First(&prior).Error == nil {
				receipt.Reason = "shared_order_" + prior.Status
			}
			return tx.Save(&receipt).Error
		}
		if result.Status == "paid" {
			return nil
		}
		result.ReceiptIdentity = &identity
		result.TxHash, result.LogIndex, result.FromAddress = strings.ToLower(observation.TxHash), observation.LogIndex, strings.ToLower(observation.From)
		result.BlockNumber, result.BlockHash, result.BlockTimestamp = observation.BlockNumber, strings.ToLower(observation.BlockHash), observation.BlockTimestamp
		result.Confirmations = observation.Confirmations
		result.RequiredConfirmations = max(result.RequiredConfirmations, observation.Required)
		result.ReorgWindow = max(result.ReorgWindow, observation.ReorgWindow, result.RequiredConfirmations)
		result.Status, result.UpdatedAt = "confirming", now
		result.Version++
		if observation.ManualOrderID > 0 {
			result.ManualConfirmNote = strings.TrimSpace(observation.Note)
		}
		receipt.OrderID, receipt.State, receipt.Reason = result.ID, "pending", ""
		if observation.Final && observation.Confirmations >= result.RequiredConfirmations {
			var user User
			if err := lockForUpdate(tx).First(&user, result.UserID).Error; err != nil {
				return err
			}
			if user.Status == common.UserStatusEnabled && user.SubsiteID == 0 {
				before, after, err := ApplyUserWalletDeltaTx(tx, result.UserID, result.ExpectedQuota)
				if err != nil {
					return err
				}
				effect = &CryptoSharedEffect{OrderID: result.ID, UserID: result.UserID, Quota: result.ExpectedQuota, Before: before, After: after, CreatedAt: now}
				if err := tx.Create(effect).Error; err != nil {
					return err
				}
				result.Status, result.PaidAt, receipt.State = "paid", now, "credited"
			} else {
				receipt.Reason = "deposit account is disabled"
			}
		}
		if err := tx.Save(&receipt).Error; err != nil {
			return err
		}
		return tx.Save(&result).Error
	})
	if err == nil && effect != nil {
		SyncCommittedUserWalletDelta(effect.UserID, effect.Quota, "crypto_shared_credit")
	}
	return result, effect != nil && err == nil, err
}

func RevertCryptoSharedReceipt(lease CryptoChainLease, identity, reason string) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if _, err := lockCryptoSharedAdmission(tx); err != nil {
			return err
		}
		if err := checkCryptoChainLease(tx, lease); err != nil {
			return err
		}
		var receipt CryptoSharedReceipt
		if err := lockForUpdate(tx).Where("identity = ?", identity).First(&receipt).Error; err != nil {
			return err
		}
		if receipt.Superseded {
			return nil
		}
		if receipt.State == "credited" {
			if err := tx.Model(&CryptoSharedOrder{}).Where("id = ?", receipt.OrderID).Updates(map[string]any{"status": "manual_review", "updated_at": time.Now().Unix(), "version": gorm.Expr("version + 1")}).Error; err != nil {
				return err
			}
			return tx.Model(&receipt).Updates(map[string]any{"state": "manual_review", "reason": "finalized shared transfer changed"}).Error
		}
		if receipt.OrderID > 0 {
			var order CryptoSharedOrder
			if err := lockForUpdate(tx).First(&order, receipt.OrderID).Error; err != nil {
				return err
			}
			if order.Status == "confirming" && order.ReceiptIdentity != nil && *order.ReceiptIdentity == identity {
				state := "pending"
				if order.ExpiresAt <= time.Now().Unix() {
					state = "expired"
				}
				if err := tx.Model(&order).Updates(map[string]any{"status": state, "receipt_identity": nil, "tx_hash": "", "log_index": -1, "from_address": "", "block_number": 0, "block_hash": "", "block_timestamp": 0, "confirmations": 0, "version": order.Version + 1}).Error; err != nil {
					return err
				}
			}
		}
		return tx.Model(&receipt).Updates(map[string]any{"state": "reverted", "reason": reason, "order_id": 0, "updated_at": time.Now().Unix()}).Error
	})
}

func GetCryptoSharedOrder(id, userID int) (CryptoSharedOrder, error) {
	var row CryptoSharedOrder
	q := DB
	if userID > 0 {
		q = q.Where("user_id = ?", userID)
	}
	err := q.First(&row, id).Error
	return row, err
}

// A read here only raises the finality gate. The mutation rechecks the frozen
// floor and transaction identity under the admission lock before crediting.
func CryptoSharedRequiredConfirmations(observation CryptoSharedObservation) (uint64, error) {
	var rows []CryptoSharedOrder
	identity := CryptoChainIdentity(observation.Chain, observation.TxHash, observation.LogIndex)
	err := DB.Where("receipt_identity = ? OR (chain = ? AND receive_address = ? AND token_contract = ? AND raw = ? AND (tx_hash = ? OR (tx_hash = ? AND created_at <= ? AND expires_at >= ?)))", identity, observation.Chain, strings.ToLower(observation.To), strings.ToLower(observation.Token), observation.Raw, strings.ToLower(observation.TxHash), "", observation.BlockTimestamp, observation.BlockTimestamp).Find(&rows).Error
	var required uint64
	for _, row := range rows {
		required = max(required, row.RequiredConfirmations)
	}
	return required, err
}

type CryptoSharedOrderFilter struct {
	UserID                int
	Status, Chain, Search string
	Limit, Offset         int
	Active                bool
}
type CryptoSharedOrderList struct {
	Items      []CryptoSharedOrder `json:"items"`
	Total      int64               `json:"total"`
	ServerTime int64               `json:"server_time"`
	Summary    map[string]any      `json:"summary,omitempty"`
}

func ListCryptoSharedOrders(filter CryptoSharedOrderFilter) (CryptoSharedOrderList, error) {
	result := CryptoSharedOrderList{Items: []CryptoSharedOrder{}, ServerTime: time.Now().Unix()}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if _, err := lockCryptoSharedAdmission(tx); err != nil {
			return err
		}
		return expireCryptoSharedOrders(tx, result.ServerTime)
	}); err != nil {
		return result, err
	}
	q := DB.Model(&CryptoSharedOrder{})
	if filter.UserID > 0 {
		q = q.Where("user_id = ?", filter.UserID)
	}
	if filter.Status != "" {
		q = q.Where("status = ?", filter.Status)
	}
	if filter.Chain != "" {
		q = q.Where("chain = ?", filter.Chain)
	}
	if filter.Active {
		q = q.Where("status IN ?", []string{"pending", "confirming"})
	}
	if filter.Search != "" {
		if len(filter.Search) > 128 {
			return result, sharedRule("INVALID_SHARED_ORDER", "Search is too long")
		}
		search := "%" + filter.Search + "%"
		q = q.Where("order_no LIKE ? OR tx_hash LIKE ? OR receive_address LIKE ?", search, search, search)
	}
	if err := q.Count(&result.Total).Error; err != nil {
		return result, err
	}
	if err := q.Order("id DESC").Limit(min(max(filter.Limit, 1), 100)).Offset(max(filter.Offset, 0)).Find(&result.Items).Error; err != nil {
		return result, err
	}
	if filter.UserID == 0 {
		type countRow struct {
			Status string
			Count  int64
		}
		var counts []countRow
		if err := DB.Model(&CryptoSharedOrder{}).Select("status, count(*) AS count").Group("status").Scan(&counts).Error; err != nil {
			return result, err
		}
		result.Summary = map[string]any{}
		for _, row := range counts {
			result.Summary[row.Status+"_count"] = row.Count
		}
		var quota int64
		if err := DB.Model(&CryptoSharedOrder{}).Where("status = ?", "paid").Select("COALESCE(SUM(expected_quota), 0)").Scan(&quota).Error; err != nil {
			return result, err
		}
		result.Summary["total_paid_usd"] = decimal.NewFromInt(quota).Div(decimal.NewFromInt(int64(common.QuotaPerUnit))).String()
	}
	return result, nil
}

func CancelCryptoSharedOrder(id, userID int, expected int64, note string) (CryptoSharedOrder, error) {
	var row CryptoSharedOrder
	if utf8.RuneCountInString(note) > 200 {
		return row, sharedRule("INVALID_SHARED_ORDER", "Notes are limited to 200 characters")
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		if _, err := lockCryptoSharedAdmission(tx); err != nil {
			return err
		}
		if err := expireCryptoSharedOrders(tx, time.Now().Unix()); err != nil {
			return err
		}
		q := lockForUpdate(tx)
		if userID > 0 {
			q = q.Where("user_id = ?", userID)
		}
		if err := q.First(&row, id).Error; err != nil {
			return err
		}
		if row.Status != "pending" || row.TxHash != "" || expected > 0 && row.Version != expected {
			return sharedRule("SHARED_ORDER_CANNOT_CANCEL", "Only an unbound pending order can be cancelled")
		}
		row.Status, row.CancelledAt, row.UpdatedAt, row.Version = "cancelled", time.Now().Unix(), time.Now().Unix(), row.Version+1
		row.ManualConfirmNote = strings.TrimSpace(note)
		return tx.Save(&row).Error
	})
	return row, err
}

func ListCryptoSharedDrainOrders(chain string) ([]CryptoSharedOrder, error) {
	return listCryptoSharedDrainOrders(DB, chain)
}

func listCryptoSharedDrainOrders(db *gorm.DB, chain string) ([]CryptoSharedOrder, error) {
	var rows []CryptoSharedOrder
	q := db.Where("status IN ? OR (status = ? AND cooldown_until > ?) OR tx_hash <> ?", []string{"pending", "confirming"}, "expired", time.Now().Unix(), "")
	if chain != "" {
		q = q.Where("chain = ?", chain)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	cursors := map[string]CryptoChainCursor{}
	result := make([]CryptoSharedOrder, 0, len(rows))
	for _, row := range rows {
		if row.Status == "paid" {
			cursor, ok := cursors[row.Chain]
			if !ok {
				err := db.Where("chain = ?", row.Chain).First(&cursor).Error
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, err
				}
				cursors[row.Chain] = cursor
			}
			if cursor.BlockNumber > row.BlockNumber && cursor.BlockNumber-row.BlockNumber > row.ReorgWindow {
				continue
			}
		}
		result = append(result, row)
	}
	return result, nil
}

func ListCryptoSharedRechecks(chain string, minimum uint64, after int) ([]CryptoSharedReceipt, error) {
	var rows []CryptoSharedReceipt
	err := DB.Where("chain = ? AND id > ? AND (state = ? OR state = ? AND block_number >= ?) AND superseded = ?", chain, after, "pending", "credited", minimum, false).Order("id").Limit(500).Find(&rows).Error
	return rows, err
}

func CheckCryptoSharedConfig(tx *gorm.DB, next cryptopay.Config) error {
	orders, err := listCryptoSharedDrainOrders(tx, "")
	if err != nil {
		return err
	}
	chains := map[string]bool{}
	for _, chain := range next.Chains {
		chains[chain.Name] = len(chain.RPC) > 0
	}
	for _, order := range orders {
		if !chains[order.Chain] {
			return sharedRule("CRYPTO_SHARED_ACTIVE_RPC_REQUIRED", "Keep RPC endpoints until existing shared orders finish draining")
		}
		for _, chain := range next.Chains {
			if chain.Name == order.Chain {
				if asset, ok := chain.Asset(order.TokenContract); ok && asset.Decimals != order.Decimals {
					return sharedRule("CRYPTO_SHARED_ASSET_PRECISION", "Keep the frozen token precision until shared orders finish draining")
				}
			}
		}
	}
	if next.SharedAddress == nil {
		return nil
	}
	var vault CryptoChainVault
	err = tx.First(&vault, 1).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	for _, entry := range next.SharedAddress.Chains {
		if strings.EqualFold(entry.ReceiveAddress, vault.HotAddress) && vault.HotAddress != "" {
			return sharedRule("CRYPTO_SHARED_ADDRESS_COLLISION", "Shared receiving address overlaps a managed wallet")
		}
		var count int64
		if err := tx.Model(&CryptoChainAddress{}).Where("address = ?", strings.ToLower(entry.ReceiveAddress)).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return sharedRule("CRYPTO_SHARED_ADDRESS_COLLISION", "Shared receiving address overlaps a deposit wallet")
		}
	}
	return nil
}

func CryptoSharedOrderResource(id int) string { return fmt.Sprintf("shared_order:%d", id) }

func ListCryptoSharedReceivingAddresses() ([]string, error) {
	var addresses []string
	err := DB.Model(&CryptoSharedOrder{}).Distinct("receive_address").Pluck("receive_address", &addresses).Error
	return addresses, err
}
