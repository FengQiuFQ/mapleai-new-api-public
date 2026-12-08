package controller

import (
	stdcontext "context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cryptopay"
	"github.com/QuantumNous/new-api/pkg/cryptopay/wallet"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// This is the sole typed body for prepare and execution. Its canonical host
// serialization is hashed; proofs never contain an RPC credential or a seed.
type cryptoChainOperation struct {
	Action          string            `json:"action"`
	Resource        string            `json:"resource"`
	Revision        int64             `json:"revision"`
	Config          *cryptopay.Config `json:"config,omitempty"`
	DepositMnemonic string            `json:"deposit_mnemonic,omitempty"`
	HotMnemonic     string            `json:"hot_mnemonic,omitempty"`
	RecoveryShare   string            `json:"recovery_share,omitempty"`
	TTLMinutes      int               `json:"ttl_minutes,omitempty"`
	Chain           string            `json:"chain,omitempty"`
	AddressID       int               `json:"address_id,omitempty"`
	Token           string            `json:"token,omitempty"`
	DryRun          bool              `json:"dry_run,omitempty"`
	JobID           int               `json:"job_id,omitempty"`
	OrderID         int               `json:"order_id,omitempty"`
	TxHash          string            `json:"tx_hash,omitempty"`
	LogIndex        *int              `json:"log_index,omitempty"`
	Note            string            `json:"note,omitempty"`
}
type cryptoChainProofContext struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Revision int64  `json:"revision"`
	Digest   string `json:"digest"`
}

// RegisterCryptoChainRoutes keeps merchant callbacks and self-custodial chain
// operations in separate namespaces. Every management operation is session-only.
func RegisterCryptoChainRoutes(api *gin.RouterGroup) {
	noStore := func(c *gin.Context) { c.Header("Cache-Control", "no-store"); c.Header("Pragma", "no-cache"); c.Next() }
	user := api.Group("/user/crypto-chain", middleware.UserAuth(), noStore)
	user.GET("/options", getCryptoChainOptions)
	user.POST("/address", allocateCryptoChainAddress)
	user.GET("/deposits", listSelfCryptoChainDeposits)
	user.GET("/shared-orders", listSelfCryptoSharedOrders)
	user.GET("/shared-orders/active", listActiveCryptoSharedOrders)
	user.GET("/shared-orders/:id", getSelfCryptoSharedOrder)
	user.POST("/shared-orders", middleware.CriticalRateLimit(), createCryptoSharedOrder)
	user.POST("/shared-orders/:id/cancel", middleware.CriticalRateLimit(), cancelSelfCryptoSharedOrder)
	admin := api.Group("/admin/crypto-chain", middleware.RootAuth(), noStore)
	admin.GET("/config", getAdminCryptoChainConfig)
	admin.GET("/addresses", listAdminCryptoChainAddresses)
	admin.GET("/deposits", listAdminCryptoChainDeposits)
	admin.GET("/sweeps", listAdminCryptoChainSweeps)
	admin.GET("/shared-orders", listAdminCryptoSharedOrders)
	admin.GET("/shared-orders/:id", getAdminCryptoSharedOrder)
	admin.POST("/prepare", prepareCryptoChainOperation)
	admin.POST("/operation", executeCryptoChainOperation)
}

func requireCryptoChainRoot(c *gin.Context) bool {
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok || c.GetBool("use_access_token") || identity.SubsiteID != 0 || identity.UserID != c.GetInt("id") || c.GetInt("role") != common.RoleRootUser {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "A root administrator dashboard session is required"})
		return false
	}
	return true
}
func cryptoChainError(c *gin.Context, err error) {
	status, code, message := http.StatusBadRequest, "CRYPTO_CHAIN_OPERATION_FAILED", "Crypto chain operation failed; refresh its status before continuing"
	var rule *cryptopay.RuleError
	switch {
	case errors.As(err, &rule):
		code, message = rule.Code, rule.Message
	case errors.Is(err, cryptopay.ErrConflict):
		status, code, message = http.StatusConflict, "CRYPTO_CHAIN_CONFLICT", "Chain state changed; refresh and verify this operation again"
	case errors.Is(err, cryptopay.ErrLocked), errors.Is(err, wallet.ErrVault):
		status, code, message = http.StatusLocked, "CRYPTO_CHAIN_LOCKED", "Unlock the configured wallet before continuing"
	case errors.Is(err, cryptopay.ErrDisabled):
		status, code, message = http.StatusServiceUnavailable, "CRYPTO_CHAIN_DISABLED", "Chain payments are disabled"
	}
	c.JSON(status, gin.H{"success": false, "code": code, "message": message})
}
func cryptoChainSnapshot(c *gin.Context, admin bool) {
	config, err := service.ReadCryptoChainConfiguration()
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	for i := range config.Chains {
		if admin && len(config.Chains[i].RPC) > 0 {
			config.Chains[i].RPC = []string{"configured"}
		} else {
			config.Chains[i].RPC = nil
		}
	}
	if config.Chains == nil {
		config.Chains = []cryptopay.Chain{}
	}
	vault, err := model.ReadCryptoChainVault()
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	summary := gin.H{"revision": vault.Revision, "initialized": vault.Ciphertext != "", "unlocked": service.ChainPayments.Vault.Ready(vault.Revision)}
	if admin {
		summary["hot_address"] = vault.HotAddress
	}
	data := gin.H{"config": config, "vault": summary}
	if !admin {
		address, err := model.FindCryptoChainAddress(c.GetInt("id"))
		if err != nil {
			cryptoChainError(c, err)
			return
		}
		data["address"] = address
	}
	common.ApiSuccess(c, data)
}
func getCryptoChainOptions(c *gin.Context) { cryptoChainSnapshot(c, false) }
func getAdminCryptoChainConfig(c *gin.Context) {
	if requireCryptoChainRoot(c) {
		cryptoChainSnapshot(c, true)
	}
}
func allocateCryptoChainAddress(c *gin.Context) {
	if _, ok := middleware.GetSessionAuthIdentity(c); !ok || c.GetBool("use_access_token") {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	if !requirePaymentCompliance(c) {
		return
	}
	address, err := service.ChainPayments.Address(c.GetInt("id"))
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	common.ApiSuccess(c, address)
}
func listSelfCryptoChainDeposits(c *gin.Context) {
	rows, err := model.ListCryptoChainDeposits(c.GetInt("id"), 100)
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	common.ApiSuccess(c, rows)
}
func listAdminCryptoChainAddresses(c *gin.Context) {
	if !requireCryptoChainRoot(c) {
		return
	}
	rows, err := model.ListCryptoChainAddresses()
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	common.ApiSuccess(c, rows)
}
func listAdminCryptoChainDeposits(c *gin.Context) {
	if !requireCryptoChainRoot(c) {
		return
	}
	rows, err := model.ListCryptoChainDeposits(0, 100)
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	common.ApiSuccess(c, rows)
}
func listAdminCryptoChainSweeps(c *gin.Context) {
	if !requireCryptoChainRoot(c) {
		return
	}
	rows, err := model.ListCryptoChainSweeps(100)
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	common.ApiSuccess(c, rows)
}

func strictCryptoChainShape(raw common.RawMessage, t reflect.Type) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct:
		var object map[string]common.RawMessage
		if err := common.Unmarshal(raw, &object); err != nil || object == nil {
			return errors.New("object is required")
		}
		fields := map[string]reflect.Type{}
		for i := 0; i < t.NumField(); i++ {
			field := t.Field(i)
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if name != "" && name != "-" {
				fields[name] = field.Type
			}
		}
		for name, value := range object {
			field, ok := fields[name]
			if !ok {
				return errors.New("unknown request field")
			}
			if strings.TrimSpace(string(value)) == "null" {
				return errors.New("null request field")
			}
			if err := strictCryptoChainShape(value, field); err != nil {
				return err
			}
		}
	case reflect.Slice:
		var items []common.RawMessage
		if err := common.Unmarshal(raw, &items); err != nil || items == nil {
			return errors.New("array is required")
		}
		for _, item := range items {
			if err := strictCryptoChainShape(item, t.Elem()); err != nil {
				return err
			}
		}
	case reflect.Map:
		var entries map[string]common.RawMessage
		if err := common.Unmarshal(raw, &entries); err != nil || entries == nil {
			return errors.New("object is required")
		}
		for _, value := range entries {
			if err := strictCryptoChainShape(value, t.Elem()); err != nil {
				return err
			}
		}
	}
	return nil
}
func decodeCryptoChainOperation(c *gin.Context) (cryptoChainOperation, cryptoChainProofContext, error) {
	var request cryptoChainOperation
	var context cryptoChainProofContext
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10))
	if err != nil {
		return request, context, errors.New("request exceeds limits")
	}
	defer clear(raw)
	if err := strictCryptoChainShape(raw, reflect.TypeOf(request)); err != nil {
		return request, context, err
	}
	if err := common.Unmarshal(raw, &request); err != nil {
		return request, context, err
	}
	var fields map[string]common.RawMessage
	if err := common.Unmarshal(raw, &fields); err != nil {
		return request, context, err
	}
	allowed := " action resource revision "
	if request.Revision < 0 || fields["revision"] == nil {
		return request, context, errors.New("revision is required")
	}
	switch request.Action {
	case "configure":
		allowed += "config "
		if request.Resource != "global" || request.Config == nil || request.Config.Revision != request.Revision {
			return request, context, errors.New("configuration revision differs")
		}
	case "wallet_import", "wallet_rotate":
		allowed += "deposit_mnemonic hot_mnemonic "
		if request.Resource != "global" || request.DepositMnemonic == "" || request.HotMnemonic == "" || len(request.DepositMnemonic) > 1024 || len(request.HotMnemonic) > 1024 {
			return request, context, errors.New("wallet seed input is required")
		}
	case "wallet_unlock":
		allowed += "recovery_share ttl_minutes "
		if request.Resource != "global" || request.RecoveryShare == "" || len(request.RecoveryShare) > 4096 || request.TTLMinutes < 1 || request.TTLMinutes > 30 {
			return request, context, errors.New("wallet unlock parameters are invalid")
		}
	case "wallet_lock":
		if request.Resource != "global" {
			return request, context, errors.New("wallet resource differs")
		}
	case "sweep":
		allowed += "chain address_id token dry_run "
		if request.Resource != "chain:"+request.Chain || request.Chain == "" || request.AddressID <= 0 || request.Token == "" {
			return request, context, errors.New("sweep parameters are invalid")
		}
	case "reconcile":
		if request.Chain != "" {
			allowed += "chain "
			if request.Resource != "chain:"+request.Chain {
				return request, context, errors.New("chain resource differs")
			}
		} else {
			allowed += "job_id "
			if request.JobID <= 0 || request.Resource != "sweep:"+strconv.Itoa(request.JobID) {
				return request, context, errors.New("sweep resource differs")
			}
		}
	case "revoke":
		allowed += "job_id "
		if request.JobID <= 0 || request.Resource != "sweep:"+strconv.Itoa(request.JobID) {
			return request, context, errors.New("unsigned sweep resource differs")
		}
	case "shared_confirm", "shared_cancel":
		allowed += "order_id note "
		if request.OrderID <= 0 || request.Revision < 1 || request.Resource != model.CryptoSharedOrderResource(request.OrderID) || utf8.RuneCountInString(request.Note) > 200 {
			return request, context, errors.New("shared order resource differs")
		}
		if request.Action == "shared_confirm" {
			allowed += "tx_hash log_index "
			if len(request.TxHash) != 66 || !strings.HasPrefix(request.TxHash, "0x") || request.LogIndex != nil && *request.LogIndex < 0 {
				return request, context, errors.New("shared transaction parameters are invalid")
			}
			if _, err := hex.DecodeString(request.TxHash[2:]); err != nil {
				return request, context, errors.New("shared transaction hash is invalid")
			}
		}
	default:
		return request, context, errors.New("unsupported chain operation")
	}
	for name := range fields {
		if !strings.Contains(allowed, " "+name+" ") {
			return request, context, errors.New("field does not belong to this action")
		}
	}
	encoded, err := common.Marshal(request)
	if err != nil {
		return request, context, err
	}
	defer clear(encoded)
	digest := sha256.Sum256(encoded)
	context = cryptoChainProofContext{Action: request.Action, Resource: request.Resource, Revision: request.Revision, Digest: hex.EncodeToString(digest[:])}
	return request, context, nil
}
func prepareCryptoChainOperation(c *gin.Context) {
	if !requireCryptoChainRoot(c) {
		return
	}
	_, context, err := decodeCryptoChainOperation(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid chain operation parameters"})
		return
	}
	encoded, err := common.Marshal(context)
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	if _, err := service.BindVerificationOperation(service.VerificationOperation{Scope: service.VerificationScopeCryptoWalletManage, Context: encoded}); err != nil {
		cryptoChainError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"scope": service.VerificationScopeCryptoWalletManage, "context": context})
}
func executeCryptoChainOperation(c *gin.Context) {
	if !requireCryptoChainRoot(c) {
		return
	}
	request, context, err := decodeCryptoChainOperation(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid chain operation parameters"})
		return
	}
	encoded, err := common.Marshal(context)
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopeCryptoWalletManage, Context: encoded}) == nil {
		return
	}
	actor := c.GetInt("id")
	var result any
	switch request.Action {
	case "configure":
		if (request.Config.Enabled || request.Config.SharedEnabled()) && !requirePaymentCompliance(c) {
			return
		}
		err = service.ChainPayments.Configure(*request.Config, actor)
	case "wallet_import", "wallet_rotate":
		var shares []string
		shares, err = service.ChainPayments.ImportVault(wallet.Seeds{Deposit: request.DepositMnemonic, Hot: request.HotMnemonic}, request.Revision, actor, request.Action == "wallet_rotate")
		request.DepositMnemonic = ""
		request.HotMnemonic = ""
		if err == nil {
			result = gin.H{"recovery_shares": shares}
		}
	case "wallet_unlock":
		err = service.ChainPayments.Unlock(request.RecoveryShare, request.Revision, time.Duration(request.TTLMinutes)*time.Minute)
		request.RecoveryShare = ""
	case "wallet_lock":
		err = service.ChainPayments.Lock(request.Revision)
	case "sweep":
		result, err = service.ChainPayments.Sweep(c.Request.Context(), request.Chain, request.AddressID, request.Token, request.DryRun, request.Revision)
	case "reconcile":
		if request.Chain != "" {
			err = service.ChainPayments.Scan(c.Request.Context(), request.Chain, request.Revision)
		} else {
			result, err = service.ChainPayments.ResumeSweep(c.Request.Context(), request.JobID, request.Revision)
		}
	case "revoke":
		err = service.ChainPayments.CancelPreparedSweep(c.Request.Context(), request.JobID, request.Revision)
	case "shared_cancel":
		result, err = model.CancelCryptoSharedOrder(request.OrderID, 0, request.Revision, request.Note)
	case "shared_confirm":
		ctx, cancel := stdcontext.WithTimeout(c.Request.Context(), 55*time.Second)
		defer cancel()
		result, err = service.ChainPayments.ConfirmSharedOrder(ctx, request.OrderID, request.Revision, request.TxHash, request.LogIndex, request.Note)
	}
	// Only typed public identifiers enter the audit; request bodies, RPC URLs,
	// mnemonics, shares, signed bytes and proof values never enter the log.
	_ = model.RecordAuditLog(c, model.AuditLog{UserId: actor, ActorRole: common.RoleRootUser, Category: model.AuditCategoryOperation, Action: "crypto_chain." + request.Action, Success: err == nil, Content: request.Resource})
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	if result != nil {
		common.ApiSuccess(c, result)
		return
	}
	cryptoChainSnapshot(c, true)
}
