package channel

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type subsiteRequestAdaptor struct {
	Adaptor
	endpoint string
	host     string
}

func (a subsiteRequestAdaptor) GetRequestURL(*relaycommon.RelayInfo) (string, error) {
	return a.endpoint, nil
}

func (a subsiteRequestAdaptor) SetupRequestHeader(_ *gin.Context, header *http.Header, _ *relaycommon.RelayInfo) error {
	if a.host != "" {
		header.Set("Host", a.host)
	}
	return nil
}

func TestSubsiteRelayRequestsRejectUnsafeTargetsBeforeContact(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(server.Close)
	for _, test := range []struct {
		name, endpoint, host string
		settings             dto.ChannelSettings
	}{
		{name: "loopback", endpoint: server.URL},
		{name: "metadata", endpoint: "https://169.254.169.254/v1"},
		{name: "proxy", endpoint: "https://provider.example/v1", settings: dto.ChannelSettings{Proxy: server.URL}},
		{name: "insecure TLS", endpoint: "https://provider.example/v1", settings: dto.ChannelSettings{TLSInsecureSkipVerify: true}},
		{name: "host override", endpoint: "https://provider.example/v1", host: "localhost"},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelSubsiteID: 7, ChannelSetting: test.settings}}
			request, err := http.NewRequest(http.MethodPost, test.endpoint, strings.NewReader(`{}`))
			require.NoError(t, err)
			request.Host = test.host
			response, err := DoRequest(c, request, info)
			if test.settings.Proxy != "" || test.settings.TLSInsecureSkipVerify {
				require.ErrorIs(t, err, service.ErrSubsiteRelayTarget)
			} else {
				var relayError *types.NewAPIError
				require.ErrorAs(t, err, &relayError)
				assert.Equal(t, types.ErrorCodeDoRequestFailed, relayError.GetErrorCode())
				assert.NotContains(t, err.Error(), test.endpoint)
			}
			assert.Nil(t, response)
			connection, err := DoWssRequest(subsiteRequestAdaptor{endpoint: test.endpoint, host: test.host}, c, info, nil)
			require.ErrorIs(t, err, service.ErrSubsiteRelayTarget)
			assert.Nil(t, connection)
		})
	}
	assert.Zero(t, calls.Load())
}

func TestAPIAndFormRequestsFollowClientCancellation(t *testing.T) {
	service.InitHttpClient()
	for _, form := range []bool{false, true} {
		t.Run(map[bool]string{false: "JSON", true: "form"}[form], func(t *testing.T) {
			started := make(chan struct{})
			stopped := make(chan struct{})
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				_, _ = io.Copy(io.Discard, request.Body)
				close(started)
				select {
				case <-request.Context().Done():
					close(stopped)
				case <-release:
				}
			}))
			t.Cleanup(server.Close)
			t.Cleanup(server.CloseClientConnections)
			t.Cleanup(func() { close(release) })
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}
			result := make(chan error, 1)
			go func() {
				var err error
				if form {
					_, err = DoFormRequest(subsiteRequestAdaptor{endpoint: server.URL}, c, info, strings.NewReader(`{}`))
				} else {
					_, err = DoApiRequest(subsiteRequestAdaptor{endpoint: server.URL}, c, info, strings.NewReader(`{}`))
				}
				result <- err
			}()
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("upstream request did not start")
			}
			cancel()
			select {
			case err := <-result:
				var relayError *types.NewAPIError
				require.ErrorAs(t, err, &relayError)
				assert.Equal(t, types.ErrorCodeDoRequestFailed, relayError.GetErrorCode())
				assert.ErrorIs(t, c.Request.Context().Err(), context.Canceled)
			case <-time.After(2 * time.Second):
				t.Fatal("upstream request did not stop with its client")
			}
			select {
			case <-stopped:
			case <-time.After(2 * time.Second):
				t.Fatal("upstream did not observe client cancellation")
			}
		})
	}
}
