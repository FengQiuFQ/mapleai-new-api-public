package scanner

import (
	"context"
	"github.com/QuantumNous/new-api/pkg/cryptopay/rpc"
)

// ChainConfig contains only scan tuning. Durable coordination belongs to the
// host's transactional store, rather than PostgreSQL advisory locks.
type ChainConfig struct {
	ScanConcurrency  int
	AddressBatchSize int
}

// VerifiedPool verifies every configured endpoint's chain identity before use.
func VerifiedPool(ctx context.Context, pool *rpc.Pool, chain string) (*rpc.Pool, error) {
	return verifiedChainPool(ctx, pool, chain)
}
