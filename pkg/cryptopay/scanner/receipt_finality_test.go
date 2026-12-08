package scanner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/pkg/cryptopay/rpc"
)

func finalityEndpointFixture(t *testing.T, height uint64, tags bool) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		var result any
		switch request.Method {
		case "eth_blockNumber":
			result = fmt.Sprintf("0x%x", height)
		case "eth_getBlockByNumber":
			if tags {
				result = map[string]any{"number": fmt.Sprintf("0x%x", height), "hash": fmt.Sprintf("0x%064x", height)}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
	}))
	t.Cleanup(server.Close)
	return server
}

func TestFinalityEntryUsesHighestConfiguredEndpoint(t *testing.T) {
	for _, chain := range []string{"ethereum", "bsc"} {
		t.Run(chain, func(t *testing.T) {
			lagging := finalityEndpointFixture(t, 16, true)
			current := finalityEndpointFixture(t, 105, true)
			pool := rpc.NewPoolWithHTTPClient(lagging.URL+","+current.URL, current.Client())
			final, err := TransactionIsFinalForChain(context.Background(), pool, chain, 100, 2)
			if err != nil || !final {
				t.Fatal("a lagging endpoint stalled confirmed finality at the real scanner entry", final, err)
			}
		})
	}
}

func TestFinalityUnavailableTagKeepsChainSpecificRules(t *testing.T) {
	for _, chain := range []string{"ethereum", "bsc"} {
		t.Run(chain, func(t *testing.T) {
			endpoint := finalityEndpointFixture(t, 105, false)
			pool := rpc.NewPoolWithHTTPClient(endpoint.URL, endpoint.Client())
			final, err := TransactionIsFinalForChain(context.Background(), pool, chain, 100, 2)
			if chain == "bsc" {
				if err == nil || final {
					t.Fatal("BSC approved depth without a finalized tag", final, err)
				}
			} else if err != nil || !final {
				t.Fatal("explicitly configured non-BSC endpoint lost its depth fallback", final, err)
			}
		})
	}
}
