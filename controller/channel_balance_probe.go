package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

// The batch owns both gates and observations. No result from a previous manual
// run can hide an authentication failure, and no plaintext identity is logged.
type balanceProbeBatch struct {
	mu       sync.Mutex
	sites    map[string]chan struct{}
	requests map[[32]byte]*balanceProbeFlight
	bytes    int
	stagger  time.Duration
}

type balanceProbeFlight struct {
	done   chan struct{}
	body   []byte
	header http.Header
	status int
	err    error
}

type balanceProbeBatchKey struct{}

func withBalanceProbeBatch(ctx context.Context) context.Context {
	return context.WithValue(ctx, balanceProbeBatchKey{}, &balanceProbeBatch{
		sites: make(map[string]chan struct{}), requests: make(map[[32]byte]*balanceProbeFlight), stagger: 500 * time.Millisecond,
	})
}

func balanceProbeIdentity(channel *model.Channel, request *http.Request) ([32]byte, bool) {
	if request.Method != http.MethodGet || request.Body != nil {
		return [32]byte{}, false
	}
	identity, err := json.Marshal(struct {
		Tenant  int         `json:"tenant"`
		Type    int         `json:"type"`
		Key     string      `json:"key"`
		URL     string      `json:"url"`
		Host    string      `json:"host"`
		Headers http.Header `json:"headers"`
		Setting any         `json:"setting"`
	}{channel.SubsiteID, channel.Type, channel.Key, request.URL.String(), request.Host, request.Header, channel.GetSetting()})
	return sha256.Sum256(identity), err == nil
}

func (batch *balanceProbeBatch) acquire(ctx context.Context, request *http.Request) (func(), error) {
	host := strings.TrimSuffix(strings.ToLower(request.URL.Hostname()), ".")
	port := request.URL.Port()
	if port == "" {
		port = "443"
		if request.URL.Scheme == "http" {
			port = "80"
		}
	}
	site := strings.ToLower(request.URL.Scheme) + "://" + net.JoinHostPort(host, port)
	batch.mu.Lock()
	gate := batch.sites[site]
	if gate == nil {
		gate = make(chan struct{}, 1)
		batch.sites[site] = gate
	}
	batch.mu.Unlock()
	select {
	case gate <- struct{}{}:
		return func() {
			timer := time.NewTimer(batch.stagger)
			defer timer.Stop()
			select {
			case <-ctx.Done():
			case <-timer.C:
			}
			<-gate
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// sendBalanceRequest reuses only a successful exact HTTP observation inside the
// current batch. Each channel still parses and commits its own result. Distinct
// tenant, key, route, headers or proxy/TLS settings always remain independent.
func sendBalanceRequest(channel *model.Channel, request *http.Request) (*http.Response, error) {
	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	client, err := service.GetChannelHTTPClient(channel)
	if err != nil {
		return nil, err
	}
	batch, _ := request.Context().Value(balanceProbeBatchKey{}).(*balanceProbeBatch)
	if batch == nil {
		return client.Do(request)
	}
	identity, reusable := balanceProbeIdentity(channel, request)
	var flight *balanceProbeFlight
	if reusable {
		batch.mu.Lock()
		if prior := batch.requests[identity]; prior != nil {
			batch.mu.Unlock()
			select {
			case <-prior.done:
				return prior.response(request)
			case <-request.Context().Done():
				return nil, request.Context().Err()
			}
		}
		flight = &balanceProbeFlight{done: make(chan struct{})}
		batch.requests[identity] = flight
		batch.mu.Unlock()
	}
	release, err := batch.acquire(request.Context(), request)
	var response *http.Response
	if err == nil {
		response, err = client.Do(request)
		if !reusable {
			// Non-GET plugin requests are serialized but never cached. The body
			// wrapper releases the host gate once the consumer has finished.
			if err != nil {
				release()
				return nil, err
			}
			response.Body = &balanceProbeBody{ReadCloser: response.Body, release: release}
			return response, nil
		}
		if err == nil {
			flight.status, flight.header = response.StatusCode, response.Header.Clone()
			flight.body, err = io.ReadAll(io.LimitReader(response.Body, maxAdvancedCustomBalanceResponseBytes+1))
			_ = response.Body.Close()
			if len(flight.body) > maxAdvancedCustomBalanceResponseBytes {
				flight.body = nil
				err = fmt.Errorf("balance response exceeds %d bytes", maxAdvancedCustomBalanceResponseBytes)
			}
		}
		release()
	}
	if !reusable {
		return nil, err
	}
	flight.err = err
	batch.mu.Lock()
	if err != nil || flight.status != http.StatusOK || len(batch.requests) > 1024 || batch.bytes+len(flight.body) > 16<<20 {
		delete(batch.requests, identity)
	} else {
		batch.bytes += len(flight.body)
	}
	close(flight.done)
	batch.mu.Unlock()
	return flight.response(request)
}

func (flight *balanceProbeFlight) response(request *http.Request) (*http.Response, error) {
	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	if flight.err != nil {
		return nil, flight.err
	}
	return &http.Response{StatusCode: flight.status, Header: flight.header.Clone(), Body: io.NopCloser(bytes.NewReader(flight.body)), ContentLength: int64(len(flight.body)), Request: request}, nil
}

type balanceProbeBody struct {
	io.ReadCloser
	release func()
	once    sync.Once
}

func (body *balanceProbeBody) Close() error {
	err := body.ReadCloser.Close()
	body.once.Do(body.release)
	return err
}
