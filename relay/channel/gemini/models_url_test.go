package gemini

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type geminiModelsRoundTripper func(*http.Request) (*http.Response, error)

func (f geminiModelsRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestFetchGeminiModelsKeepsParentContextAndCancellation(t *testing.T) {
	type contextKey struct{}
	parent, cancel := context.WithCancel(context.WithValue(context.Background(), contextKey{}, "operation"))
	t.Cleanup(cancel)
	calls := 0
	client := &http.Client{Transport: geminiModelsRoundTripper(func(request *http.Request) (*http.Response, error) {
		calls++
		require.Equal(t, "operation", request.Context().Value(contextKey{}))
		deadline, ok := request.Context().Deadline()
		require.True(t, ok)
		require.WithinDuration(t, time.Now().Add(30*time.Second), deadline, time.Second)
		cancel()
		<-request.Context().Done()
		return nil, request.Context().Err()
	})}
	models, err := FetchGeminiModelsWithClientContext(parent, "https://models.example", "selected-key", client)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, models)
	require.Equal(t, 1, calls)
}

func TestFetchGeminiModelsNormalizesBaseAndKeepsPageTokenOpaque(t *testing.T) {
	const token = "opaque&key=not-a-key+value/#?"
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		require.Equal(t, "/deployment/v1beta/models", r.URL.Path)
		require.Equal(t, "selected-channel-key", r.Header.Get("x-goog-api-key"))
		w.Header().Set("Content-Type", "application/json")
		if requests == 1 {
			require.Empty(t, r.URL.RawQuery)
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-one"}],"nextPageToken":"` + token + `"}`))
			return
		}
		require.Equal(t, token, r.URL.Query().Get("pageToken"))
		require.Len(t, r.URL.Query(), 1)
		_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-two"}]}`))
	}))
	t.Cleanup(server.Close)
	models, err := FetchGeminiModelsWithClient(server.URL+"/deployment/v1/chat/completions/", "selected-channel-key", server.Client())
	require.NoError(t, err)
	require.Equal(t, []string{"gemini-one", "gemini-two"}, models)
	require.Equal(t, 2, requests)
}
