package middleware

import (
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
)

var requestBodyBudgetOnce sync.Once
var requestBodyBudget *common.RequestBodyBudget

// RequestBodyAdmission is shared by authenticated relay groups. The budget is
// decoded body bytes, not the process's total memory or WebSocket frame size.
func RequestBodyAdmission() gin.HandlerFunc {
	requestBodyBudgetOnce.Do(func() {
		budgetMB := common.GetEnvOrDefault("REQUEST_BODY_MEMORY_BUDGET_MB", 256)
		if budgetMB < 128 || budgetMB > 4096 {
			budgetMB = 256
		}
		requests := common.GetEnvOrDefault("RELAY_MAX_INFLIGHT_REQUESTS", 64)
		if requests < 1 || requests > 4096 {
			requests = 64
		}
		requestBodyBudget = common.NewRequestBodyBudget(int64(budgetMB)<<20, requests)
	})
	return requestBodyAdmission(requestBodyBudget)
}

func requestBodyAdmission(budget *common.RequestBodyBudget) gin.HandlerFunc {
	return requestBodyAdmissionWithTimeout(budget, 2*time.Minute)
}

// Only body intake is timed. EOF/Close clears the connection's read deadline,
// so an admitted long-lived SSE response retains its normal lifetime.
type admissionIntakeBody struct {
	io.ReadCloser
	finish func()
}

func (body *admissionIntakeBody) Read(p []byte) (int, error) {
	n, err := body.ReadCloser.Read(p)
	if err != nil {
		body.finish()
	}
	return n, err
}

func (body *admissionIntakeBody) Close() error {
	body.finish()
	return body.ReadCloser.Close()
}

func requestBodyAdmissionWithTimeout(budget *common.RequestBodyBudget, intakeTimeout time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body == nil || c.Request.Body == http.NoBody {
			c.Next()
			return
		}
		if _, admitted := c.Get(common.KeyRequestBodyReservation); admitted {
			c.Next()
			return
		}
		maxMB := constant.MaxRequestBodyMB
		if maxMB <= 0 {
			maxMB = 128
		}
		size := int64(maxMB) << 20
		if c.Request.ContentLength > size {
			_ = http.NewResponseController(c.Writer).SetReadDeadline(time.Now())
			abortWithOpenAiMessage(c, http.StatusRequestEntityTooLarge, "Request body is too large")
			return
		}
		if c.Request.ContentLength > 0 {
			size = c.Request.ContentLength
		}
		reservation := budget.TryAcquire(size)
		if reservation == nil {
			// Stop the unread upload without a synchronous body drain before the
			// busy response. The HTTP server closes its body after the response.
			_ = http.NewResponseController(c.Writer).SetReadDeadline(time.Now())
			c.Header("Retry-After", "1")
			abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "The service is temporarily busy, please retry later")
			return
		}
		c.Set(common.KeyRequestBodyReservation, reservation)
		controller := http.NewResponseController(c.Writer)
		_ = controller.SetReadDeadline(time.Now().Add(intakeTimeout))
		clearDeadline := sync.OnceFunc(func() { _ = controller.SetReadDeadline(time.Time{}) })
		c.Request.Body = &admissionIntakeBody{ReadCloser: c.Request.Body, finish: clearDeadline}
		// Also bound handlers that consume Body directly instead of using the
		// reusable storage helper. This is the decoded reader after decompression.
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, size)
		defer func() {
			clearDeadline()
			// The global cleanup middleware runs after this defer. Close here as
			// well so retained storage never outlives its budget reservation.
			common.CleanupBodyStorage(c)
			reservation.Release()
		}()
		c.Next()
	}
}
