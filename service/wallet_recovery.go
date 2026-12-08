package service

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/model"
)

// RecoverWalletRequests only applies durable finalization intents. A reserved
// request without a known outcome retains its hold; time alone is not proof that
// an upstream operation failed. Persisted terminal tasks use their own facts.
func RecoverWalletRequests(ctx context.Context, limit int) (int, error) {
	rows, err := model.ListPendingWalletRequests(ctx, limit)
	if err != nil {
		return 0, err
	}
	var failures []error
	applied := 0
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return applied, errors.Join(append(failures, err)...)
		}
		_, replay, err := model.ApplyWalletRequestFinalization(ctx, row.RequestID)
		if err != nil {
			failures = append(failures, err)
		} else if !replay {
			applied++
		}
	}
	return applied, errors.Join(failures...)
}
