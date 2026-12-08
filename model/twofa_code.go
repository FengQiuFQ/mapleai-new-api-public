package model

import (
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// TwoFACodeProof contains only server-verified credential state. Login commits
// it together with its session so a failed transaction leaves the code usable.
type TwoFACodeProof struct {
	factorID, userID int
	secret, code     string
	counter          int64
	backupID         int
	backupHash       string
}

// PrepareTwoFACode validates without consuming a successful code. Invalid
// attempts are recorded immediately, independently of the later login commit.
func PrepareTwoFACode(factor *TwoFA, code string) (*TwoFACodeProof, error) {
	if factor == nil || !factor.IsEnabled || factor.IsLocked() {
		return nil, ErrTwoFACodeInvalid
	}
	code = strings.TrimSpace(code)
	proof := &TwoFACodeProof{factorID: factor.Id, userID: factor.UserId, secret: factor.Secret, code: code}
	if numeric, err := common.ValidateNumericCode(code); err == nil {
		if counter, valid := common.MatchTOTPCounter(factor.Secret, numeric, time.Now()); valid && counter > factor.LastTOTPCounter {
			proof.counter, proof.code = counter, numeric
			return proof, nil
		}
	} else if common.ValidateBackupCode(code) {
		var codes []TwoFABackupCode
		if err := DB.Where("user_id = ? AND is_used = ?", factor.UserId, false).Find(&codes).Error; err != nil {
			return nil, err
		}
		for _, backup := range codes {
			if common.ValidatePasswordAndHash(common.NormalizeBackupCode(code), backup.CodeHash) {
				proof.backupID, proof.backupHash = backup.Id, backup.CodeHash
				return proof, nil
			}
		}
	}
	if err := factor.IncrementFailedAttempts(); err != nil {
		return nil, err
	}
	return nil, ErrTwoFACodeInvalid
}

// ConsumeTwoFACodeWithTx rechecks the credential and replay marker under the
// factor lock. The caller must roll back its transaction when this fails.
func ConsumeTwoFACodeWithTx(tx *gorm.DB, proof *TwoFACodeProof) error {
	if proof == nil {
		return ErrTwoFACodeInvalid
	}
	var factor TwoFA
	if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", proof.factorID, proof.userID).First(&factor).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrTwoFACodeInvalid
		}
		return err
	}
	if !factor.IsEnabled || factor.Secret != proof.secret || factor.IsLocked() {
		return ErrTwoFACodeInvalid
	}
	now := time.Now()
	updates := map[string]any{"failed_attempts": 0, "locked_until": nil, "last_used_at": now}
	// The locked factor above already rechecked the plaintext secret. Its stored
	// representation uses a random nonce and is never a plaintext SQL predicate.
	query := tx.Model(&TwoFA{}).Where("id = ? AND is_enabled = ? AND (locked_until IS NULL OR locked_until <= ?)", factor.Id, true, now)
	if proof.counter > 0 {
		counter, valid := common.MatchTOTPCounter(proof.secret, proof.code, now)
		if !valid || counter != proof.counter {
			return ErrTwoFACodeInvalid
		}
		query = query.Where("last_totp_counter < ?", proof.counter)
		updates["last_totp_counter"] = proof.counter
	} else {
		consumed := tx.Model(&TwoFABackupCode{}).Where("id = ? AND user_id = ? AND code_hash = ? AND is_used = ?", proof.backupID, proof.userID, proof.backupHash, false).
			Updates(map[string]any{"is_used": true, "used_at": now})
		if consumed.Error != nil {
			return consumed.Error
		}
		if consumed.RowsAffected != 1 {
			return ErrTwoFACodeInvalid
		}
	}
	result := query.Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrTwoFACodeInvalid
	}
	return nil
}

func (t *TwoFA) consumeCode(code string) (bool, error) {
	proof, err := PrepareTwoFACode(t, code)
	if err == nil {
		err = DB.Transaction(func(tx *gorm.DB) error { return ConsumeTwoFACodeWithTx(tx, proof) })
	}
	if errors.Is(err, ErrTwoFACodeInvalid) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := time.Now()
	t.FailedAttempts, t.LockedUntil, t.LastUsedAt = 0, nil, &now
	if proof.counter > 0 {
		t.LastTOTPCounter = proof.counter
	}
	return true, nil
}
