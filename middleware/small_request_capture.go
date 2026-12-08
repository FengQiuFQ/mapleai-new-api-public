package middleware

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Small capture observes only consumed decoded request bytes and successfully
// written response bytes. It never reads ahead or changes transport behavior.
func SmallRequestCapture(recorders ...*requestcapture.SmallRecorder) gin.HandlerFunc {
	return func(c *gin.Context) {
		recorder := service.GetSmallRequestRecorder()
		if len(recorders) > 0 {
			recorder = recorders[0]
		}
		if recorder == nil || c.GetInt("id") <= 0 || service.SubsiteTenantID(c.Request.Context()) != 0 || !requestcapture.SmallTextEndpoint(c.Request.Method, c.Request.URL.Path) || strings.EqualFold(c.GetHeader("Upgrade"), "websocket") || !strings.Contains(strings.ToLower(c.GetHeader("Content-Type")), "application/json") {
			c.Next()
			return
		}
		handle := recorder.BeginContext(c.Request.Context(), c.Request.Method, c.Request.URL.RequestURI(), int64(c.GetInt("id")), int64(c.GetInt("token_id")), 0)
		if handle == nil {
			c.Next()
			return
		}
		c.Request = c.Request.WithContext(requestcapture.WithSmallHandle(c.Request.Context(), handle))
		writer := &smallCaptureWriter{ResponseWriter: c.Writer, handle: handle}
		c.Writer = writer
		defer func() { handle.Finish(c.Writer.Status(), c.Writer.Header(), writer.partial) }()
		c.Next()
	}
}

type smallCaptureWriter struct {
	gin.ResponseWriter
	handle  *requestcapture.SmallHandle
	partial bool
}

func (w *smallCaptureWriter) Write(body []byte) (int, error) {
	n, err := w.ResponseWriter.Write(body)
	if n > 0 {
		w.handle.Response(body[:n], w.Header())
	}
	if err != nil || n < len(body) {
		w.partial = true
	}
	return n, err
}
func (w *smallCaptureWriter) WriteString(body string) (int, error) { return w.Write([]byte(body)) }
func (w *smallCaptureWriter) Unwrap() http.ResponseWriter          { return w.ResponseWriter }
func (w *smallCaptureWriter) FlushError() error {
	err := http.NewResponseController(w.ResponseWriter).Flush()
	if err != nil {
		w.partial = true
	}
	return err
}
func (w *smallCaptureWriter) Flush() { _ = w.FlushError() }
