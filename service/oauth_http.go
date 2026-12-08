package service

import (
	"context"

	"github.com/QuantumNous/new-api/oauth"
)

func FetchOAuthDiscovery(ctx context.Context, endpoint string) (map[string]any, error) {
	return oauth.FetchDiscovery(ctx, endpoint)
}
