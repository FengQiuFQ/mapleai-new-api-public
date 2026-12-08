package controller

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func balanceProbeFixtureContext() context.Context {
	ctx := withBalanceProbeBatch(context.Background())
	ctx.Value(balanceProbeBatchKey{}).(*balanceProbeBatch).stagger = 0
	return ctx
}

func readBalanceProbe(ctx context.Context, channel *model.Channel, target string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+channel.Key)
	response, err := sendBalanceRequest(channel, request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, err = io.ReadAll(response.Body)
	return err
}

func TestBalanceProbeBatchSerializesHostAndCoalescesExactRequests(t *testing.T) {
	var active, peak, requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); current > old; old = peak.Load() {
			if peak.CompareAndSwap(old, current) {
				break
			}
		}
		requests.Add(1)
		time.Sleep(15 * time.Millisecond)
		_, _ = io.WriteString(w, `{"balance":12}`)
	}))
	defer server.Close()
	ctx := balanceProbeFixtureContext()
	for _, sameKey := range []bool{true, false} {
		var workers sync.WaitGroup
		errors := make(chan error, 8)
		for index := range 8 {
			workers.Add(1)
			go func(index int) {
				defer workers.Done()
				key := "shared-fixture"
				if !sameKey {
					key = fmt.Sprintf("separate-fixture-%d", index)
				}
				errors <- readBalanceProbe(ctx, &model.Channel{Type: constant.ChannelTypeSub2API, Key: key}, server.URL)
			}(index)
		}
		workers.Wait()
		close(errors)
		for err := range errors {
			require.NoError(t, err)
		}
		if sameKey {
			require.EqualValues(t, 1, requests.Load(), "one exact observation per batch")
		} else {
			require.EqualValues(t, 9, requests.Load(), "different credentials each reach the upstream")
		}
	}
	assert.EqualValues(t, 1, peak.Load(), "one host must never receive concurrent balance probes")
	require.NoError(t, readBalanceProbe(balanceProbeFixtureContext(), &model.Channel{Type: constant.ChannelTypeSub2API, Key: "shared-fixture"}, server.URL))
	assert.EqualValues(t, 10, requests.Load(), "a new batch must observe upstream state again")
}

func TestBalanceProbeIdentitySeparatesAllRequestInputs(t *testing.T) {
	channel := &model.Channel{Type: constant.ChannelTypeSub2API, Key: "credential"}
	request, err := http.NewRequest(http.MethodGet, "https://balance.fixture/v1/usage", nil)
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer credential")
	baseline, reusable := balanceProbeIdentity(channel, request)
	require.True(t, reusable)
	for _, name := range []string{"tenant", "type", "key", "route", "host", "header", "proxy", "tls"} {
		t.Run(name, func(t *testing.T) {
			changed := *channel
			next := request.Clone(context.Background())
			switch name {
			case "tenant":
				changed.SubsiteID = 2
			case "type":
				changed.Type = constant.ChannelTypeOpenAI
			case "key":
				changed.Key = "other-credential"
			case "route":
				next.URL.Path = "/other"
			case "host":
				next.Host = "other.fixture"
			case "header":
				next.Header.Set("X-Tenant", "other")
			case "proxy":
				changed.SetSetting(dto.ChannelSettings{Proxy: "http://proxy.fixture:8080"})
			case "tls":
				changed.SetSetting(dto.ChannelSettings{TLSInsecureSkipVerify: true})
			}
			identity, reusable := balanceProbeIdentity(&changed, next)
			require.True(t, reusable)
			assert.NotEqual(t, baseline, identity)
		})
	}
	request.Method = http.MethodPost
	_, reusable = balanceProbeIdentity(channel, request)
	assert.False(t, reusable)
}

func TestBalanceProbeAuthenticationFailureIsNeverCached(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Error(w, "invalid credential", http.StatusUnauthorized)
	}))
	defer server.Close()
	ctx := balanceProbeFixtureContext()
	for range 2 {
		require.NoError(t, readBalanceProbe(ctx, &model.Channel{Key: "expired-fixture"}, server.URL))
	}
	assert.EqualValues(t, 2, requests.Load())
}

func TestBalanceProbeExactObservationStillCommitsEachChannel(t *testing.T) {
	setupSub2APIBalanceTest(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, `{"balance":12}`)
	}))
	defer server.Close()
	ctx := balanceProbeFixtureContext()
	for range 2 {
		channel := &model.Channel{Type: constant.ChannelTypeSub2API, Key: "shared-fixture", BaseURL: &server.URL}
		require.NoError(t, model.DB.Create(channel).Error)
		result, err := updateChannelBalanceContext(ctx, channel)
		require.NoError(t, err)
		assert.EqualValues(t, 12, result.Balance)
		var stored model.Channel
		require.NoError(t, model.DB.First(&stored, channel.Id).Error)
		assert.EqualValues(t, 12, stored.Balance)
		require.NotNil(t, stored.GetBalanceDetail())
		assert.Positive(t, stored.BalanceUpdatedTime)
	}
	assert.EqualValues(t, 1, requests.Load())
}

func TestBalanceProbeCancellationStopsNetworkReleasesGateAndPreservesBalance(t *testing.T) {
	setupSub2APIBalanceTest(t)
	started, stopped := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer slow-fixture" {
			close(started)
			<-r.Context().Done()
			close(stopped)
			return
		}
		_, _ = io.WriteString(w, `{"balance":12}`)
	}))
	defer server.Close()
	channel := &model.Channel{Type: constant.ChannelTypeSub2API, Key: "slow-fixture", BaseURL: &server.URL, Balance: 7, BalanceUpdatedTime: 91}
	require.NoError(t, model.DB.Create(channel).Error)
	batch := balanceProbeFixtureContext()
	ctx, cancel := context.WithCancel(batch)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := updateChannelBalanceContext(ctx, channel); done <- err }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("balance request did not reach the fixture")
	}
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(3 * time.Second):
		t.Fatal("balance probe did not return on cancellation")
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("actual upstream request remained live")
	}
	fast, stop := context.WithTimeout(batch, time.Second)
	defer stop()
	require.NoError(t, readBalanceProbe(fast, &model.Channel{Key: "fast-fixture"}, server.URL))
	var stored model.Channel
	require.NoError(t, model.DB.First(&stored, channel.Id).Error)
	assert.EqualValues(t, 7, stored.Balance)
	assert.EqualValues(t, 91, stored.BalanceUpdatedTime)
	assert.Nil(t, stored.GetBalanceDetail())
}
