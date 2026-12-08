package service

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/model"
)

// GetChannelHTTPClient applies the same actual-dial boundary to owner model
// discovery as to relay requests. Main-site administrator transports keep
// their existing proxy and TLS behavior.
func GetChannelHTTPClient(channel *model.Channel) (*http.Client, error) {
	setting := channel.GetSetting()
	if channel.SubsiteID > 0 {
		if strings.TrimSpace(setting.Proxy) != "" || setting.TLSInsecureSkipVerify {
			return nil, ErrSubsiteRelayTarget
		}
		return SubsiteRelayHTTPClient(), nil
	}
	return GetHttpClientWithProxySettings(setting.Proxy, setting)
}
