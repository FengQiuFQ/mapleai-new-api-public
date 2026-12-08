package service

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTenantChannelHTTPClientKeepsActualDialPolicy(t *testing.T) {
	for _, setting := range []dto.ChannelSettings{{Proxy: "http://127.0.0.1:8888"}, {TLSInsecureSkipVerify: true}} {
		channel := &model.Channel{SubsiteID: 7}
		channel.SetSetting(setting)
		client, err := GetChannelHTTPClient(channel)
		assert.ErrorIs(t, err, ErrSubsiteRelayTarget)
		assert.Nil(t, client)
	}
	channel := &model.Channel{SubsiteID: 7}
	client, err := GetChannelHTTPClient(channel)
	require.NoError(t, err)
	assert.Same(t, SubsiteRelayHTTPClient(), client)
	assert.ErrorIs(t, client.CheckRedirect(nil, nil), http.ErrUseLastResponse)
}

func TestMainChannelHTTPClientRetainsLocalAdaptorSupport(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		writer.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, err := GetChannelHTTPClient(&model.Channel{})
	require.NoError(t, err)
	request, err := http.NewRequest(http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	response, err := client.Do(request)
	require.NoError(t, err)
	defer response.Body.Close()
	assert.Equal(t, http.StatusNoContent, response.StatusCode)
	assert.Equal(t, int32(1), calls.Load())
}
