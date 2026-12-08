package middleware

import (
	"bufio"
	"bytes"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// MapleResponseFuse is the fail-closed last line of the upstream shield. It
// wraps the writer of every request and acts only on relay routes (route tag
// "relay"). Error projection and response header filtering always apply:
//
//   - headers: when the response is committed, every header outside the
//     allow-list is dropped (server, upstream request ids, cookies, CDN and
//     vendor headers) and the gateway's own headers get back the values they
//     had before the handler ran;
//   - non-2xx bodies are buffered (mapleFuseErrorBodyLimit) and scanned with
//     the denylist and the generic URL/domain/IP/secret detectors; a finding,
//     an oversized or an encoded body is replaced by the sanitized error of
//     the request's protocol;
//   - event streams are cut into frames: an error frame written by an
//     upstream is replaced by the client protocol's own error frame and the
//     stream is terminated; other frames get the denylist and follow
//     SuccessBodyMode (monitor logs, block terminates);
//   - other 2xx text bodies get the denylist in SuccessBodyMode; in block
//     mode up to mapleFuseSuccessBodyLimit is buffered so it can still be
//     replaced. Binary bodies and large frames are never scanned.
//
// The wrapper keeps gin's Written/Status/Size semantics, Flush, Hijack,
// CloseNotify and Unwrap (http.ResponseController reaches the connection for
// write deadlines through it).
func MapleResponseFuse() gin.HandlerFunc {
	return func(c *gin.Context) {
		writer := &mapleFuseWriter{ResponseWriter: c.Writer, c: c, own: c.Writer.Header().Clone()}
		c.Writer = writer
		defer writer.finish()
		c.Next()
	}
}

const (
	mapleFuseErrorBodyLimit   = 64 << 10
	mapleFuseSuccessBodyLimit = 1 << 20
	mapleFuseFrameLimit       = 256 << 10
	mapleFuseScanLimit        = 256 << 10
)

type mapleFuseMode int

const (
	mapleFusePassthrough mapleFuseMode = iota
	mapleFuseErrorBuffer
	mapleFuseStream
	mapleFuseSuccessScan
	mapleFuseSuccessBuffer
)

type mapleFuseWriter struct {
	gin.ResponseWriter
	c   *gin.Context
	own http.Header

	mu           sync.Mutex
	decided      bool
	mode         mapleFuseMode
	format       types.RelayFormat
	buf          bytes.Buffer
	written      bool
	overflow     bool
	terminated   bool
	finished     bool
	monitorHit   bool
	trustedError bool
	tail         []byte
	// midFrame marks that part of an oversized frame went out unchecked; its
	// rest is forwarded raw up to the next frame boundary.
	midFrame bool
	started  bool
}

// markStarted records that the client received response data (not only
// keep-alive comments), after which no retry may write a second response.
func (w *mapleFuseWriter) markStarted() {
	if !w.started {
		w.started = true
		w.c.Set(service.MapleResponseStartedKey, true)
	}
}

// decide picks the mode when the response is about to be committed.
func (w *mapleFuseWriter) decide() {
	if w.decided {
		return
	}
	w.decided = true
	if w.finished || w.c.GetString(RouteTagKey) != "relay" {
		w.mode = mapleFusePassthrough
		return
	}
	w.format = service.MapleProtocolFromRequest(w.c)
	w.trustedError = w.c.GetBool(service.MapleTrustedWriteKey)
	w.filterHeaders()
	status := w.ResponseWriter.Status()
	contentType := strings.ToLower(w.Header().Get("Content-Type"))
	switch {
	case status >= http.StatusBadRequest:
		w.mode = mapleFuseErrorBuffer
	case strings.HasPrefix(contentType, "text/event-stream"):
		w.mode = mapleFuseStream
	case status >= 200 && status < 300 && mapleFuseScannableType(contentType) && w.Header().Get("Content-Encoding") == "":
		switch service.MapleSuccessBodyMode() {
		case system_setting.MapleShieldModeOff:
			w.mode = mapleFusePassthrough
		case system_setting.MapleShieldModeBlock:
			w.mode = mapleFuseSuccessBuffer
			if length, err := strconv.Atoi(w.Header().Get("Content-Length")); err == nil && length > mapleFuseSuccessBodyLimit {
				w.mode = mapleFuseSuccessScan
			}
		default:
			w.mode = mapleFuseSuccessScan
		}
	default:
		w.mode = mapleFusePassthrough
	}
}

func mapleFuseScannableType(contentType string) bool {
	return contentType == "" || strings.Contains(contentType, "json") || strings.HasPrefix(contentType, "text/") ||
		strings.Contains(contentType, "xml")
}

// filterHeaders applies the allow-list to the headers about to be sent.
func (w *mapleFuseWriter) filterHeaders() {
	header := w.Header()
	for name := range header {
		if service.MapleOwnResponseHeader(name) {
			if values, ok := w.own[http.CanonicalHeaderKey(name)]; ok {
				header[name] = append([]string(nil), values...)
			}
			continue
		}
		if !service.MapleUpstreamHeaderValuesAllowed(name, header.Values(name)) {
			delete(header, name)
		}
	}
	for name, values := range w.own {
		if service.MapleOwnResponseHeader(name) && len(header.Values(name)) == 0 {
			header[name] = append([]string(nil), values...)
		}
	}
	if _, ok := w.own["X-Request-Id"]; !ok {
		if requestID := w.c.GetString(common.RequestIdKey); requestID != "" {
			header.Set("X-Request-Id", requestID)
		} else {
			header.Del("X-Request-Id")
		}
	}
}

func (w *mapleFuseWriter) buffered() bool {
	return w.mode == mapleFuseErrorBuffer || w.mode == mapleFuseSuccessBuffer
}

func (w *mapleFuseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *mapleFuseWriter) WriteHeader(code int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.decided && w.buffered() && w.written {
		return
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *mapleFuseWriter) WriteHeaderNow() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.decide()
	if w.buffered() {
		w.written = true
		return
	}
	w.ResponseWriter.WriteHeaderNow()
}

func (w *mapleFuseWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.write(data)
}

func (w *mapleFuseWriter) WriteString(data string) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.write([]byte(data))
}

func (w *mapleFuseWriter) write(data []byte) (int, error) {
	w.decide()
	switch w.mode {
	case mapleFuseErrorBuffer:
		w.written = true
		if room := mapleFuseErrorBodyLimit - w.buf.Len(); len(data) > room {
			w.buf.Write(data[:max(room, 0)])
			w.overflow = true
		} else {
			w.buf.Write(data)
		}
		return len(data), nil
	case mapleFuseSuccessBuffer:
		w.written = true
		if w.terminated {
			return len(data), nil
		}
		w.buf.Write(data)
		if w.buf.Len() <= mapleFuseSuccessBodyLimit {
			return len(data), nil
		}
		// Too large to hold back: decide on what we have, then stream the
		// rest under monitor rules.
		if w.blockSuccessBody(w.buf.Bytes()) {
			return len(data), nil
		}
		pending := bytes.Clone(w.buf.Bytes())
		w.buf.Reset()
		w.mode = mapleFuseSuccessScan
		if _, err := w.ResponseWriter.Write(pending); err != nil {
			return 0, err
		}
		return len(data), nil
	case mapleFuseSuccessScan:
		w.markStarted()
		w.monitorChunk(data)
		return w.ResponseWriter.Write(data)
	case mapleFuseStream:
		return w.writeStream(data)
	}
	return w.ResponseWriter.Write(data)
}

// monitorChunk runs the denylist over a 2xx chunk, keeping a short tail so a
// term split across writes is still found.
func (w *mapleFuseWriter) monitorChunk(data []byte) {
	if w.monitorHit || len(data) > mapleFuseScanLimit {
		return
	}
	scan := append(w.tail, data...)
	if rule, hit := service.MapleDetectLeak(scan, false); hit {
		w.monitorHit = true
		service.MapleRecordLeak(w.c, "response body", rule, false)
		return
	}
	w.tail = append(w.tail[:0], scan[max(len(scan)-128, 0):]...)
}

// blockSuccessBody replaces a buffered 2xx body that names an upstream.
func (w *mapleFuseWriter) blockSuccessBody(body []byte) bool {
	rule, hit := service.MapleDetectLeak(body, false)
	if !hit {
		return false
	}
	service.MapleRecordLeak(w.c, "response body", rule, true)
	w.terminated = true
	w.buf.Reset()
	w.writeReplacement(service.MapleFuseReplacement(http.StatusBadGateway))
	return true
}

func (w *mapleFuseWriter) writeReplacement(pub service.MaplePublicError) {
	body := service.MaplePublicErrorBody(w.format, pub, service.MapleWithRequestID(w.c, pub.Message))
	header := w.Header()
	header.Del("Content-Encoding")
	header.Del("Content-Disposition")
	header.Set("Content-Type", "application/json; charset=utf-8")
	header.Set("Content-Length", strconv.Itoa(len(body)))
	w.ResponseWriter.WriteHeader(pub.Status)
	_, _ = w.ResponseWriter.Write(body)
}

func (w *mapleFuseWriter) writeStream(data []byte) (int, error) {
	if w.terminated {
		return len(data), nil
	}
	w.buf.Write(data)
	for !w.terminated {
		pending := w.buf.Bytes()
		end := bytes.Index(pending, []byte("\n\n"))
		size := end + 2
		if crlf := bytes.Index(pending, []byte("\r\n\r\n")); crlf >= 0 && (end < 0 || crlf < end) {
			end, size = crlf, crlf+4
		}
		partial := end < 0
		if partial {
			if len(pending) <= mapleFuseFrameLimit {
				break
			}
			size = len(pending)
		}
		frame := bytes.Clone(pending[:size])
		w.buf.Next(size)
		if partial || w.midFrame {
			if !w.midFrame && service.MapleIsErrorFrame(frame) {
				return len(data), w.terminateStream(service.MaplePublicStreamFrame(w.format, service.MapleFuseReplacement(http.StatusBadGateway), service.MapleWithRequestID(w.c, "The model service returned an error, please retry later")))
			}
			// An oversized event (a large image or tool payload) is never cut
			// or delayed: its pieces go out unchanged.
			w.midFrame = partial
			w.markStarted()
			if _, err := w.ResponseWriter.Write(frame); err != nil {
				return 0, err
			}
			continue
		}
		if err := w.emitFrame(frame); err != nil {
			return 0, err
		}
	}
	if w.terminated {
		w.buf.Reset()
	}
	return len(data), nil
}

// emitFrame forwards one complete SSE frame, or its replacement.
func (w *mapleFuseWriter) emitFrame(frame []byte) error {
	if len(bytes.TrimSpace(frame)) == 0 || frame[0] == ':' {
		_, err := w.ResponseWriter.Write(frame)
		return err
	}
	w.markStarted()
	if service.MapleIsErrorFrame(frame) {
		if w.c.GetBool(service.MapleTrustedWriteKey) {
			if rule, hit := service.MapleDetectLeak(frame, true); hit {
				service.MapleRecordLeak(w.c, "stream error frame", rule, true)
				return w.terminateStream(service.MaplePublicStreamFrame(w.format, service.MapleFuseReplacement(http.StatusBadGateway), service.MapleWithRequestID(w.c, "The model service returned an error, please retry later")))
			}
			_, err := w.ResponseWriter.Write(frame)
			return err
		}
		replacement, terminate := service.MapleStreamErrorReplacement(w.c, w.format, frame)
		if terminate {
			return w.terminateStream(replacement)
		}
		_, err := w.ResponseWriter.Write(replacement)
		return err
	}
	mode := service.MapleSuccessBodyMode()
	if mode != system_setting.MapleShieldModeOff && len(frame) <= mapleFuseScanLimit {
		if rule, hit := service.MapleDetectLeak(frame, false); hit {
			block := mode == system_setting.MapleShieldModeBlock
			service.MapleRecordLeak(w.c, "stream frame", rule, block)
			if block {
				return w.terminateStream(service.MaplePublicStreamFrame(w.format, service.MapleFuseReplacement(http.StatusBadGateway), service.MapleWithRequestID(w.c, "The model service returned an error, please retry later")))
			}
		}
	}
	_, err := w.ResponseWriter.Write(frame)
	return err
}

// terminateStream sends the replacement frame and drops every later write;
// the handler keeps reading the upstream so usage and billing are unchanged.
func (w *mapleFuseWriter) terminateStream(replacement []byte) error {
	w.terminated = true
	if _, err := w.ResponseWriter.Write(replacement); err != nil {
		return err
	}
	w.ResponseWriter.Flush()
	return nil
}

func (w *mapleFuseWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.decide()
	if w.buffered() {
		w.written = true
		return
	}
	w.ResponseWriter.Flush()
}

func (w *mapleFuseWriter) Written() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.decided && w.buffered() {
		return w.written
	}
	return w.ResponseWriter.Written()
}

func (w *mapleFuseWriter) Size() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.decided && w.buffered() {
		if !w.written {
			return -1
		}
		return w.buf.Len()
	}
	return w.ResponseWriter.Size()
}

func (w *mapleFuseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.mu.Lock()
	w.decided = true
	w.mode = mapleFusePassthrough
	w.mu.Unlock()
	return w.ResponseWriter.Hijack()
}

// finish sends a held-back body once the handler chain has returned.
func (w *mapleFuseWriter) finish() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finished {
		return
	}
	w.finished = true
	if !w.decided {
		return
	}
	switch w.mode {
	case mapleFuseErrorBuffer:
		if !w.written {
			return
		}
		body := w.buf.Bytes()
		encoded := w.Header().Get("Content-Encoding")
		replace := w.overflow || encoded != "" && !strings.EqualFold(encoded, "identity")
		if !replace && len(body) > 0 {
			if rule, hit := service.MapleDetectLeak(body, true); hit {
				service.MapleRecordLeak(w.c, "error body", rule, true)
				replace = true
			}
		}
		if replace {
			w.writeReplacement(service.MapleFuseReplacement(w.ResponseWriter.Status()))
			return
		}
		if !w.trustedError {
			status, projected := service.MapleSanitizeErrorBody(w.c, w.format, w.ResponseWriter.Status(), body)
			w.Header().Del("Content-Length")
			w.ResponseWriter.WriteHeader(status)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.ResponseWriter.WriteHeaderNow()
			_, _ = w.ResponseWriter.Write(projected)
			return
		}
		w.ResponseWriter.WriteHeaderNow()
		if len(body) > 0 {
			_, _ = w.ResponseWriter.Write(body)
		}
	case mapleFuseSuccessBuffer:
		if !w.written || w.terminated {
			return
		}
		if w.blockSuccessBody(w.buf.Bytes()) {
			return
		}
		w.ResponseWriter.WriteHeaderNow()
		if w.buf.Len() > 0 {
			_, _ = w.ResponseWriter.Write(w.buf.Bytes())
		}
	case mapleFuseStream:
		if w.terminated || w.buf.Len() == 0 {
			return
		}
		frame := bytes.Clone(w.buf.Bytes())
		w.buf.Reset()
		_ = w.emitFrame(frame)
	}
}
