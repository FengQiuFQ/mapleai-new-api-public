package middleware

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// RequestCapture observes authenticated main-site traffic before body rewriting.
// It never reads ahead, retries requests or changes transport cancellation.
func RequestCapture(managers ...*requestcapture.Manager) gin.HandlerFunc {
	return func(c *gin.Context) {
		m := service.GetRequestCaptureManager()
		if len(managers) > 0 {
			m = managers[0]
		}
		if m == nil || c.GetInt("id") <= 0 || service.SubsiteTenantID(c.Request.Context()) != 0 {
			c.Next()
			return
		}
		protocol := "http"
		if strings.EqualFold(c.GetHeader("Upgrade"), "websocket") {
			protocol = "websocket"
		}
		s := m.BeginContext(c.Request.Context(), requestcapture.Meta{RequestID: c.GetString(common.RequestIdKey), ClientRequestID: c.GetHeader("X-Client-Request-ID"), SessionID: c.GetHeader("Session-Id"), ThreadID: c.GetHeader("Thread-Id"), UserID: int64(c.GetInt("id")), Group: common.GetContextKeyString(c, constant.ContextKeyTokenGroup), Method: c.Request.Method, Path: c.Request.URL.RequestURI(), Protocol: protocol})
		if s == nil {
			c.Next()
			return
		}
		c.Request = c.Request.WithContext(requestcapture.WithSession(c.Request.Context(), s))
		var input *requestcapture.Stream
		if c.Request.Body != nil && protocol != "websocket" {
			input = s.NewStream("client_request", 0, 0, c.GetHeader("Content-Type"), c.Request.Header)
			c.Request.Body = requestcapture.ObserveBody(c.Request.Body, input)
		}
		writer := &captureResponseWriter{ResponseWriter: c.Writer, session: s}
		c.Writer = writer
		defer func() {
			if input != nil {
				_ = input.Close()
			}
			s.SetRoutedGroupName(common.GetContextKeyString(c, constant.ContextKeyUsingGroup))
			if writer.stream != nil {
				_ = writer.stream.Close()
			}
			if c.Request.Method == http.MethodPost && protocol != "websocket" {
				s.RequireClientInput()
			}
			s.Finish(c.Writer.Status())
		}()
		c.Next()
	}
}

type captureResponseWriter struct {
	gin.ResponseWriter
	session *requestcapture.Session
	stream  *requestcapture.Stream
}

func (w *captureResponseWriter) observe(p []byte) {
	if strings.EqualFold(w.Header().Get("Upgrade"), "websocket") {
		return
	}
	if w.stream == nil {
		w.stream = w.session.NewStream("client_response", 0, 0, w.Header().Get("Content-Type"), w.Header())
	}
	_, _ = w.stream.Write(p)
}
func (w *captureResponseWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if n > 0 {
		w.observe(p[:n])
	}
	if err != nil {
		w.session.MarkPartial("client_write_failed")
		w.session.MarkError("client_write_failed")
	}
	return n, err
}
func (w *captureResponseWriter) WriteString(p string) (int, error) { return w.Write([]byte(p)) }
func (w *captureResponseWriter) Unwrap() http.ResponseWriter       { return w.ResponseWriter }
func (w *captureResponseWriter) FlushError() error {
	err := http.NewResponseController(w.ResponseWriter).Flush()
	if err != nil {
		w.session.MarkError("client_flush_failed")
		w.session.MarkPartial("client_flush_failed")
	}
	return err
}
func (w *captureResponseWriter) Flush() { _ = w.FlushError() }
