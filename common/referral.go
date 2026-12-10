package common

import (
	"sync/atomic"

	"github.com/shopspring/decimal"
)

var referralRebateBasisPoints atomic.Int64

// ReferralRebateRate validates the administrator's percentage without floating
// point rounding. One basis point is 0.01 percent.
func ReferralRebateRate(value string) (int64, error) {
	if len(value) == 0 || len(value) > 16 {
		return 0, NewMessage("Use a percentage from 0 to 100 with up to two decimal places.")
	}
	rate, err := decimal.NewFromString(value)
	if err != nil || rate.Exponent() < -2 || rate.Exponent() > 2 || rate.IsNegative() || rate.GreaterThan(decimal.NewFromInt(100)) {
		return 0, NewMessage("Use a percentage from 0 to 100 with up to two decimal places.")
	}
	return rate.Mul(decimal.NewFromInt(100)).IntPart(), nil
}

func SetReferralRebateRate(value string) error {
	rate, err := ReferralRebateRate(value)
	if err != nil {
		return err
	}
	referralRebateBasisPoints.Store(rate)
	return nil
}

func ReferralRebateBasisPoints() int64 {
	return referralRebateBasisPoints.Load()
}

func ReferralRebateRatePercent() float64 {
	return float64(ReferralRebateBasisPoints()) / 100
}
