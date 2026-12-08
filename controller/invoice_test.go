package controller

import (
	"context"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInvoiceAdminRequiresMainSiteRootBrowserSession(t *testing.T) {
	for _, scenario := range []string{"common user", "administrator", "machine token", "missing session", "tenant host", "tenant user", "root session"} {
		t.Run(scenario, func(t *testing.T) {
			user, identity, _ := setupAdminUserTest(t)
			for _, table := range model.InvoiceMigrationModels() {
				require.NoError(t, model.DB.AutoMigrate(table))
			}
			role := common.RoleRootUser
			handler := InvoiceAdminConfig
			switch scenario {
			case "common user":
				role = common.RoleCommonUser
			case "administrator":
				role = common.RoleAdminUser
			case "machine token":
				identity.SessionID = "pat:42"
			case "missing session":
				identity.SessionID = ""
			case "tenant host":
				handler = func(c *gin.Context) {
					c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: 7}))
					InvoiceAdminConfig(c)
				}
			case "tenant user":
				require.NoError(t, model.DB.Model(user).Update("subsite_id", 7).Error)
			}
			response := adminUserRequest(http.MethodGet, "/api/admin/invoices/config", "", "", identity, role, nil, handler)
			if scenario == "root session" {
				assert.Equal(t, http.StatusOK, response.Code, response.Body.String())
			} else {
				assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
			}
		})
	}
}

func TestInvoiceConfigProofBindsBodyAndConsumesOnce(t *testing.T) {
	_, identity, _ := setupAdminUserTest(t)
	for _, table := range model.InvoiceMigrationModels() {
		require.NoError(t, model.DB.AutoMigrate(table))
	}
	cfg, err := model.ReadInvoiceConfig(context.Background())
	require.NoError(t, err)
	cfg.DefaultItem = "Fixture service fee"
	body, err := common.Marshal(service.InvoiceConfigUpdate{Configuration: cfg})
	require.NoError(t, err)
	op, err := service.InvoiceOperation("configure", 0, cfg.Version, body)
	require.NoError(t, err)
	response := adminUserRequest(http.MethodPut, "/api/admin/invoices/config", string(body), "", identity, common.RoleRootUser, nil, InvoiceAdminSaveConfig)
	assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	stored, err := model.ReadInvoiceConfig(context.Background())
	require.NoError(t, err)
	assert.Equal(t, cfg.Version, stored.Version)
	proof := issueSecurityEnrollmentProof(t, identity, op, service.VerificationMethodPassword)
	changed := cfg
	changed.DefaultItem = "Different service fee"
	tampered, err := common.Marshal(service.InvoiceConfigUpdate{Configuration: changed})
	require.NoError(t, err)
	response = adminUserRequest(http.MethodPut, "/api/admin/invoices/config", string(tampered), proof, identity, common.RoleRootUser, nil, InvoiceAdminSaveConfig)
	assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	proof = issueSecurityEnrollmentProof(t, identity, op, service.VerificationMethodPassword)
	response = adminUserRequest(http.MethodPut, "/api/admin/invoices/config", string(body), proof, identity, common.RoleRootUser, nil, InvoiceAdminSaveConfig)
	assert.Equal(t, http.StatusOK, response.Code, response.Body.String())
	stored, err = model.ReadInvoiceConfig(context.Background())
	require.NoError(t, err)
	assert.Equal(t, cfg.Version+1, stored.Version)
	assert.Equal(t, cfg.DefaultItem, stored.DefaultItem)
	response = adminUserRequest(http.MethodPut, "/api/admin/invoices/config", string(body), proof, identity, common.RoleRootUser, nil, InvoiceAdminSaveConfig)
	assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
}

func TestInvoiceDetailRejectsAnotherUsersOrder(t *testing.T) {
	user, identity, other := setupAdminUserTest(t)
	for _, table := range model.InvoiceMigrationModels() {
		require.NoError(t, model.DB.AutoMigrate(table))
	}
	row := model.InvoiceRequest{UserID: other.Id, InvoiceNo: "INV-private-fixture", IdempotencyKey: "private-fixture-key", Version: 1, Status: model.InvoicePendingReview}
	require.NoError(t, model.DB.Create(&row).Error)
	response := adminUserRequest(http.MethodGet, "/api/user/invoices/1", "", "", identity, user.Role, gin.Params{{Key: "id", Value: "1"}}, InvoiceUserDetail)
	assert.Equal(t, http.StatusNotFound, response.Code, response.Body.String())
	assert.NotContains(t, response.Body.String(), row.InvoiceNo)
}
