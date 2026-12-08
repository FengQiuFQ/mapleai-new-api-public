package service

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTurnstileVerifiedHostnameRejectsTenantOnMainSiteAndDatabaseFailure(t *testing.T) {
	_, site := setupSubsiteSecurityFixture(t)
	previousServer, previousTrusted := system_setting.ServerAddress, common.SessionCookieTrustedURLs
	system_setting.ServerAddress, common.SessionCookieTrustedURLs = "https://tenant.example.com", nil
	t.Cleanup(func() {
		system_setting.ServerAddress, common.SessionCookieTrustedURLs = previousServer, previousTrusted
	})
	now := time.Now()
	require.NoError(t, model.DB.Create(&model.SubsiteDomain{SubsiteID: site.ID, Domain: "tenant.example.com", Status: model.SubsiteActive,
		DNSVerifiedAt: &now, CNAMEVerifiedAt: &now, CertStatus: "valid"}).Error)
	allowed, err := TurnstileVerifiedHostnameAllowed(context.Background(), &HumanVerificationConfig{}, "tenant.example.com")
	require.NoError(t, err)
	assert.False(t, allowed)
	allowed, err = TurnstileVerifiedHostnameAllowed(context.Background(), &HumanVerificationConfig{Hostname: "tenant.example.com"}, "TENANT.EXAMPLE.COM.")
	require.NoError(t, err)
	assert.True(t, allowed)
	for _, host := range []string{"", "example.com", "www.tenant.example.com", "other.example.com"} {
		allowed, err = TurnstileVerifiedHostnameAllowed(context.Background(), &HumanVerificationConfig{Hostname: "tenant.example.com"}, host)
		require.NoError(t, err)
		assert.False(t, allowed)
	}
	connection, err := model.DB.DB()
	require.NoError(t, err)
	require.NoError(t, connection.Close())
	allowed, err = TurnstileVerifiedHostnameAllowed(context.Background(), &HumanVerificationConfig{}, "tenant.example.com")
	require.Error(t, err)
	assert.False(t, allowed)
}
