package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type tokenAdmissionRoundTripper func(*http.Request) (*http.Response, error)

func (fn tokenAdmissionRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestTokenAdmissionDatacenterHTTP(t *testing.T) {
	for _, endpoint := range []string{"http://classifier.example/batch", "https://a:b@classifier.example/batch", "https://classifier.example/batch?key=secret", "https://classifier.example/batch#fragment"} {
		_, err := NewTokenDatacenterHTTPClassifier(endpoint, "")
		require.Error(t, err)
	}
	client := &http.Client{Transport: tokenAdmissionRoundTripper(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "Bearer fixture-token", req.Header.Get("Authorization"))
		data, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.Equal(t, `["192.0.2.1","192.0.2.2"]`, string(data))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`[{"status":"success","query":"192.0.2.1","hosting":true},{"status":"success","query":"192.0.2.2","hosting":false},{"status":"success","query":"203.0.113.99","hosting":true}]`))}, nil
	})}
	classifier := tokenDatacenterHTTPClassifier("https://classifier.example/batch", "fixture-token", client)
	require.Equal(t, map[string]bool{"192.0.2.1": true, "192.0.2.2": false}, classifier(context.Background(), []string{"192.0.2.1", "192.0.2.2"}))
	client.Transport = tokenAdmissionRoundTripper(func(req *http.Request) (*http.Response, error) { return nil, errors.New("fixture offline") })
	require.Empty(t, classifier(context.Background(), []string{"192.0.2.1"}))
	client.Transport = tokenAdmissionRoundTripper(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", 65537)))}, nil
	})
	require.Empty(t, classifier(context.Background(), []string{"192.0.2.1"}))
}
