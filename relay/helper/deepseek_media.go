package helper

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"unicode"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

func DeepSeekTTSCharacters(body []byte) (int, error) {
	if !ojson.ValidBytes(body) || !ojson.ParseBytes(body).IsObject() || len(body) > 64<<10 {
		return 0, errors.New("TTS requires a JSON object of at most 64 KiB")
	}
	fields := 0
	ojson.ParseBytes(body).ForEach(func(key, _ ojson.Result) bool {
		if strings.EqualFold(key.String(), "text") {
			fields++
		}
		return true
	})
	text := ojson.GetBytes(body, "text")
	if fields != 1 || text.Type != ojson.String || strings.TrimSpace(text.String()) == "" {
		return 0, errors.New("text must occur exactly once and be a non-empty string")
	}
	characters := 0
	for _, runeValue := range text.String() {
		characters++
		if unicode.Is(unicode.Han, runeValue) {
			characters++
		}
		if characters > 10_000 {
			return 0, errors.New("text exceeds 10,000 billable characters")
		}
	}
	return characters, nil
}

func validateDeepSeekMediaRequest(c *gin.Context) (*dto.DeepSeekToolsRequest, error) {
	request := &dto.DeepSeekToolsRequest{}
	switch c.Request.URL.Path {
	case "/v1/tools/asr":
		request.MediaKind, request.Model, request.MediaUsageKey, request.EstimatedUnits = "asr", constant.DeepSeekASRModel, "seconds", 120
	case "/v1/tools/tts":
		request.MediaKind, request.Model, request.MediaUsageKey = "tts", constant.DeepSeekTTSModel, "characters"
	case "/v1/tools/ocr":
		request.MediaKind, request.Model, request.MediaUsageKey = "ocr", constant.DeepSeekOCRModel, "pages"
	default:
		return nil, errors.New("unsupported media endpoint")
	}
	mediaType, parameters, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil {
		return nil, errors.New("invalid media Content-Type")
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return nil, err
	}
	limit := int64(9 << 20)
	if request.MediaKind == "ocr" {
		limit = 101 << 20
	} else if request.MediaKind == "tts" {
		limit = 64 << 10
	}
	if storage.Size() > limit {
		return nil, common.ErrRequestBodyTooLarge
	}
	if request.MediaKind == "tts" {
		if mediaType != "application/json" {
			return nil, errors.New("Content-Type must be application/json")
		}
		request.RawBody, err = storage.Bytes()
		if err != nil {
			return nil, err
		}
		characters, err := DeepSeekTTSCharacters(request.RawBody)
		if err != nil {
			return nil, err
		}
		request.EstimatedUnits = float64(characters)
		return request, nil
	}
	if mediaType != "multipart/form-data" || parameters["boundary"] == "" {
		return nil, errors.New("Content-Type must be multipart/form-data with a boundary")
	}
	reader, err := storage.NewReader()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	form := multipart.NewReader(reader, parameters["boundary"])
	files, parts := 0, 0
	for {
		part, err := form.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("invalid multipart media upload")
		}
		parts++
		if parts > 32 || (part.FileName() != "" && part.FormName() != "file") {
			_ = part.Close()
			return nil, errors.New("media upload requires one file field")
		}
		if part.FormName() != "file" {
			n, readErr := io.Copy(io.Discard, io.LimitReader(part, (1<<20)+1))
			_ = part.Close()
			if readErr != nil || n > 1<<20 {
				return nil, errors.New("multipart field exceeds 1 MiB")
			}
			continue
		}
		files++
		if files != 1 {
			_ = part.Close()
			return nil, errors.New("media upload requires one file field")
		}
		head := make([]byte, 512)
		headBytes, readErr := io.ReadFull(part, head)
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			_ = part.Close()
			return nil, readErr
		}
		var pdfPages deepSeekPDFPageEstimate
		isPDF := request.MediaKind == "ocr" && bytes.Contains(head[:headBytes], []byte("%PDF-"))
		var sink io.Writer = io.Discard
		if isPDF {
			_, _ = pdfPages.Write(head[:headBytes])
			sink = &pdfPages
		}
		n, readErr := io.Copy(sink, part)
		_ = part.Close()
		size := int64(headBytes) + n
		fileLimit := limit - 1<<20
		if readErr != nil || size == 0 || size > fileLimit {
			return nil, errors.New("media file is empty or exceeds the endpoint file limit")
		}
		if request.MediaKind == "ocr" {
			request.EstimatedUnits = float64(min(1000, max(1, (size+(100<<10)-1)/(100<<10))))
			if isPDF {
				pdfPages.finish()
				if pdfPages.pages > 0 {
					request.EstimatedUnits = float64(pdfPages.pages)
				}
			}
			switch http.DetectContentType(head[:headBytes]) {
			case "image/png", "image/jpeg", "image/gif", "image/bmp", "image/webp":
				request.EstimatedUnits = 1
			}
		}
	}
	if files != 1 {
		return nil, errors.New("media upload requires one file field")
	}
	return request, nil
}

// DeepSeekMediaPriceHelper reuses the expression engine's USD usage semantics.
// No token estimate or default price is invented. Legacy explicit unit prices
// retain the provider's hour / million-character / page units.
func DeepSeekMediaPriceHelper(c *gin.Context, info *relaycommon.RelayInfo, request *dto.DeepSeekToolsRequest) (hosttypes.PriceData, error) {
	group, err := ResolveGroupRatio(c, info)
	if err != nil {
		return hosttypes.PriceData{}, err
	}
	expression, configured := billing_setting.GetGroupBillingExpr(info.UsingGroup, info.OriginModelName)
	if !configured && billing_setting.GetBillingMode(info.OriginModelName) == billing_setting.BillingModeTieredExpr {
		expression, configured = billing_setting.GetBillingExpr(info.OriginModelName)
	}
	if !configured {
		price, exists := ratio_setting.GetModelPrice(info.OriginModelName, false)
		if !exists {
			return hosttypes.PriceData{}, modelPriceNotConfiguredError(c, info.OriginModelName, info.UserId)
		}
		divisor := 1
		if request.MediaKind == "asr" {
			divisor = 3600
		} else if request.MediaKind == "tts" {
			divisor = 1_000_000
		}
		expression = fmt.Sprintf(`tier("media", u("%s") * %.17g / %d)`, request.MediaUsageKey, price, divisor)
	}
	if billingexpr.UsesChatQuantities(expression) || billingexpr.UsesFixedPricingByHash(expression, billingexpr.ExprHashString(expression)) {
		return hosttypes.PriceData{}, errors.New("media pricing must use measured usage units")
	}
	usageKeys := billingexpr.UsedUsageKeys(expression)
	if !usageKeys[request.MediaUsageKey] {
		return hosttypes.PriceData{}, errors.New("media pricing must read its measured usage field")
	}
	for key := range usageKeys {
		if key != request.MediaUsageKey {
			return hosttypes.PriceData{}, fmt.Errorf("media pricing reads unsupported usage field %q", key)
		}
	}
	input, err := ResolveIncomingBillingExprRequestInput(c, info, billingexpr.UsedVars(expression)["param"])
	if err != nil {
		return hosttypes.PriceData{}, err
	}
	input.Usage = map[string]any{request.MediaUsageKey: request.EstimatedUnits}
	cost, trace, err := billingexpr.RunExprWithRequest(expression, billingexpr.TokenParams{}, input)
	if err != nil {
		return hosttypes.PriceData{}, err
	}
	quota, err := billingexpr.QuotaRoundStrict(cost * common.QuotaPerUnit * group.GroupRatio)
	if err != nil {
		return hosttypes.PriceData{}, err
	}
	info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{BillingMode: billing_setting.BillingModeTieredExpr, ModelName: info.OriginModelName, GroupName: info.UsingGroup,
		ExprString: expression, ExprHash: billingexpr.ExprHashString(expression), ExprVersion: billingexpr.ExprVersion(expression), QuotaPerUnit: common.QuotaPerUnit,
		GroupRatio: group.GroupRatio, EstimatedQuotaBeforeGroup: cost * common.QuotaPerUnit, EstimatedQuotaAfterGroup: quota, EstimatedTier: trace.MatchedTier,
		TaskUsageBilling: true, UsageFacts: input.Usage}
	info.BillingRequestInput = &input
	info.PriceData = hosttypes.PriceData{GroupRatioInfo: group, QuotaToPreConsume: quota}
	return info.PriceData, nil
}
