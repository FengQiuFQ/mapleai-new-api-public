package requestcapture

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Native persistence implementations retain the same prepared, credential-free
// representation on every supported database engine.
type PreparedSmallExchange = preparedSmallExchange
type SmallBlob = smallBlob
type SmallStore interface {
	Ready(context.Context) bool
	Save(context.Context, PreparedSmallExchange) error
	StoredBytes(context.Context) (int64, error)
	AddSkipped(context.Context, time.Time, string, int64) error
	Cleanup(context.Context, time.Time) error
}

var ErrSmallRetentionExpired = errors.New("small request capture expired")
var ErrSmallQuotaFull = errors.New("small request capture storage is full")
var errSmallRetentionExpired = ErrSmallRetentionExpired

func PrepareSmallExchange(exchange SmallExchange, credentialHeader func(string) bool) (PreparedSmallExchange, string) {
	return prepareSmallExchange(exchange, credentialHeader)
}
func DecodeSmallBlob(codec string, body []byte) ([]byte, error) { return decodeSmallBlob(codec, body) }

type SmallRecordData struct {
	Method                 string      `json:"method"`
	Path                   string      `json:"path"`
	GroupID                int64       `json:"group_id"`
	RequestVolatileHeaders http.Header `json:"request_volatile_headers,omitempty"`
	ReplayReasons          []string    `json:"replay_reasons"`
	FirstUsage             *SmallUsage `json:"first_usage,omitempty"`
}
type SmallRecord struct {
	ID                  int64           `json:"id"`
	Bucket              time.Time       `json:"bucket"`
	UserID              int64           `json:"user_id"`
	APIKeyID            int64           `json:"api_key_id"`
	Model               string          `json:"model"`
	Status              int             `json:"status"`
	FirstSeen           time.Time       `json:"first_seen"`
	LastSeen            time.Time       `json:"last_seen"`
	ExpiresAt           time.Time       `json:"expires_at"`
	RepeatCount         int64           `json:"repeat_count"`
	InputTokens         int64           `json:"input_tokens"`
	OutputTokens        int64           `json:"output_tokens"`
	CacheReadTokens     int64           `json:"cache_read_tokens"`
	CacheCreationTokens int64           `json:"cache_creation_tokens"`
	ActualCost          string          `json:"actual_cost"`
	RawBytes            int64           `json:"raw_bytes"`
	OmittedResponses    int64           `json:"omitted_responses"`
	RequestIDs          []string        `json:"request_ids"`
	Data                SmallRecordData `json:"data"`
}
type SmallResponseData struct {
	Status          int         `json:"status"`
	Usage           *SmallUsage `json:"usage,omitempty"`
	VolatileHeaders http.Header `json:"volatile_headers,omitempty"`
	Partial         bool        `json:"partial"`
	ReplayReasons   []string    `json:"replay_reasons"`
}
type SmallResponse struct {
	Fingerprint string            `json:"fingerprint"`
	FirstSeen   time.Time         `json:"first_seen"`
	LastSeen    time.Time         `json:"last_seen"`
	RepeatCount int64             `json:"repeat_count"`
	Data        SmallResponseData `json:"data"`
	Headers     http.Header       `json:"headers"`
	Body        string            `json:"body"`
}
type SmallDetail struct {
	Record         SmallRecord     `json:"record"`
	RequestHeaders http.Header     `json:"request_headers"`
	RequestBody    string          `json:"request_body"`
	Responses      []SmallResponse `json:"responses"`
	Curl           string          `json:"curl"`
}
type SmallFilter struct {
	UserID, APIKeyID, MinRepeats int64
	Model, RequestID             string
	Status                       int
	From, To                     time.Time
	Limit, Offset                int
}
type SmallStats struct {
	Records            int64            `json:"records"`
	Requests           int64            `json:"requests"`
	Duplicates         int64            `json:"duplicates"`
	RawBytes           int64            `json:"raw_bytes"`
	StoredBytes        int64            `json:"stored_bytes"`
	StoredLimitBytes   int64            `json:"stored_limit_bytes"`
	QuotaFull          bool             `json:"quota_full"`
	SavedBytes         int64            `json:"saved_bytes"`
	Oldest             *time.Time       `json:"oldest"`
	Newest             *time.Time       `json:"newest"`
	RepeatDistribution map[string]int64 `json:"repeat_distribution"`
	Skipped            map[string]int64 `json:"skipped"`
	Ready              bool             `json:"ready"`
}
