package middleware

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestBodyAdmissionTimesOutStalledIntakeAndReleasesCapacity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	budget := common.NewRequestBodyBudget(64, 1)
	router := gin.New()
	router.POST("/", requestBodyAdmissionWithTimeout(budget, 50*time.Millisecond), func(c *gin.Context) {
		if _, err := io.Copy(io.Discard, c.Request.Body); err != nil {
			c.Status(http.StatusRequestTimeout)
			return
		}
		c.Status(http.StatusNoContent)
	})
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	connection, err := net.Dial("tcp", server.Listener.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	require.NoError(t, connection.SetDeadline(time.Now().Add(2*time.Second)))
	_, err = io.WriteString(connection, "POST / HTTP/1.1\r\nHost: example.test\r\nContent-Length: 8\r\nConnection: close\r\n\r\nx")
	require.NoError(t, err)
	response, err := http.ReadResponse(bufio.NewReader(connection), nil)
	require.NoError(t, err)
	defer response.Body.Close()
	assert.Equal(t, http.StatusRequestTimeout, response.StatusCode)
	result := httptest.NewRecorder()
	router.ServeHTTP(result, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("complete")))
	assert.Equal(t, http.StatusNoContent, result.Code, "timed-out intake releases the shared slot")
}

type admissionReadCounter struct {
	io.Reader
	reads atomic.Int32
}

func TestRequestBodyAdmissionRejectsSlowUploadsBeforeBodyArrives(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, http2 := range []bool{false, true} {
		t.Run(map[bool]string{false: "http1", true: "http2"}[http2], func(t *testing.T) {
			router := gin.New()
			router.Use(MapleResponseFuse(), DecompressRequestMiddleware())
			router.POST("/v1/chat/completions", RouteTag("relay"), requestBodyAdmission(common.NewRequestBodyBudget(1, 1)), func(c *gin.Context) { c.Status(http.StatusOK) })
			server := httptest.NewUnstartedServer(router)
			server.EnableHTTP2 = http2
			server.StartTLS()
			t.Cleanup(server.Close)
			client := server.Client()
			client.Timeout = 3 * time.Second
			for _, tc := range []struct {
				length int64
				status int
			}{
				{length: 8, status: http.StatusServiceUnavailable},
				{length: 129 << 20, status: http.StatusRequestEntityTooLarge},
			} {
				reader, writer := io.Pipe()
				t.Cleanup(func() { _ = reader.Close(); _ = writer.Close() })
				request, err := http.NewRequest(http.MethodPost, server.URL+"/v1/chat/completions", reader)
				require.NoError(t, err)
				request.ContentLength = tc.length
				response, err := client.Do(request)
				require.NoError(t, err, "the response must arrive while no request body has been supplied")
				assert.Equal(t, tc.status, response.StatusCode)
				assert.Equal(t, map[bool]int{false: 1, true: 2}[http2], response.ProtoMajor)
				require.NoError(t, response.Body.Close())
				_ = reader.Close()
				_ = writer.Close()
			}
		})
	}
}

func TestRequestBodyAdmissionUnknownLengthReservesBeforeReadThenShrinks(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousDisk, previousMax := common.GetDiskCacheConfig(), constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 1
	t.Cleanup(func() {
		common.SetDiskCacheConfig(previousDisk)
		constant.MaxRequestBodyMB = previousMax
	})
	for _, diskFallback := range []bool{false, true} {
		t.Run(map[bool]string{false: "memory", true: "disk-fallback"}[diskFallback], func(t *testing.T) {
			cachePath := filepath.Join(t.TempDir(), "not-a-directory")
			require.NoError(t, os.WriteFile(cachePath, []byte("file"), 0600))
			common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: diskFallback, ThresholdMB: 0, MaxSizeMB: 1, Path: cachePath})
			budget := common.NewRequestBodyBudget(1<<20, 3)
			admitted, readDone := make(chan struct{}), make(chan error, 1)
			readAllowed, finishAllowed := make(chan struct{}), make(chan struct{})
			var readOnce, finishOnce sync.Once
			allowRead := func() { readOnce.Do(func() { close(readAllowed) }) }
			allowFinish := func() { finishOnce.Do(func() { close(finishAllowed) }) }
			t.Cleanup(allowRead)
			t.Cleanup(allowFinish)
			var stored common.BodyStorage
			router := gin.New()
			router.POST("/v1/chat/completions", requestBodyAdmission(budget), func(c *gin.Context) {
				if c.Query("hold") != "" {
					close(admitted)
					<-readAllowed
					var err error
					stored, err = common.GetBodyStorage(c)
					readDone <- err
					<-finishAllowed
					return
				}
				_, err := common.GetBodyStorage(c)
				if err != nil {
					c.AbortWithStatus(invalidRequestStatus(err))
				}
			})
			firstDone := make(chan struct{})
			go func() {
				defer close(firstDone)
				request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions?hold=1", bytes.NewReader([]byte("abc")))
				request.ContentLength = -1
				router.ServeHTTP(httptest.NewRecorder(), request)
			}()
			<-admitted
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader([]byte("x"))))
			assert.Equal(t, http.StatusServiceUnavailable, response.Code, "unknown input reserves the entire per-request allowance before reading")
			allowRead()
			require.NoError(t, <-readDone)
			assert.False(t, stored.IsDisk(), "a failed disk cache uses memory under the same reservation")
			common.SetDiskCacheConfig(common.DiskCacheConfig{})
			response = httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader([]byte("x"))))
			assert.Equal(t, http.StatusOK, response.Code, "completed reads release unused reserved bytes")
			unknown := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader([]byte("x")))
			unknown.ContentLength = -1
			response = httptest.NewRecorder()
			router.ServeHTTP(response, unknown)
			assert.Equal(t, http.StatusServiceUnavailable, response.Code, "retained decoded bytes remain reserved until the response ends")
			allowFinish()
			<-firstDone
			response = httptest.NewRecorder()
			unknown = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader([]byte("x")))
			unknown.ContentLength = -1
			router.ServeHTTP(response, unknown)
			assert.Equal(t, http.StatusOK, response.Code)
		})
	}
}

func TestRequestBodyAdmissionReleasesOnFailureCancellationAndPanic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousDisk, previousMax := common.GetDiskCacheConfig(), constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 1
	common.SetDiskCacheConfig(common.DiskCacheConfig{})
	t.Cleanup(func() {
		common.SetDiskCacheConfig(previousDisk)
		constant.MaxRequestBodyMB = previousMax
	})
	compressed := func(payload []byte) []byte {
		var buffer bytes.Buffer
		writer := gzip.NewWriter(&buffer)
		_, err := writer.Write(payload)
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		return buffer.Bytes()
	}
	for _, tc := range []struct {
		name     string
		payload  []byte
		encoding string
		length   int64
		status   int
	}{
		{name: "decoded gzip length", payload: compressed(bytes.Repeat([]byte("x"), 4096)), encoding: "gzip", length: -2, status: 200},
		{name: "broken gzip header", payload: []byte("bad header"), encoding: "gzip", length: -2, status: 400},
		{name: "broken gzip trailer", payload: compressed([]byte("abc"))[:12], encoding: "gzip", length: -2, status: 400},
		{name: "decoded gzip limit", payload: compressed(bytes.Repeat([]byte("x"), (1<<20)+1)), encoding: "gzip", length: -2, status: 413},
		{name: "understated length", payload: []byte("abc"), length: 1, status: 413},
		{name: "direct reader understated length", payload: []byte("abc"), length: 1, status: 413},
		{name: "oversize length", payload: []byte("abc"), length: (1 << 20) + 1, status: 413},
		{name: "reader error", payload: []byte("abc"), length: 3, status: 400},
		{name: "disk error", payload: []byte("abc"), length: 3, status: 400},
		{name: "panic", payload: []byte("abc"), length: 3, status: 200},
		{name: "cancel", payload: []byte("abc"), length: 3, status: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "disk error" {
				cachePath := filepath.Join(t.TempDir(), "not-a-directory")
				require.NoError(t, os.WriteFile(cachePath, []byte("file"), 0600))
				common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: true, ThresholdMB: 0, MaxSizeMB: 1, Path: cachePath})
			}
			budget := common.NewRequestBodyBudget(1<<20, 1)
			router := gin.New()
			var stored common.BodyStorage
			router.POST("/v1/chat/completions", DecompressRequestMiddleware(), requestBodyAdmission(budget), func(c *gin.Context) {
				var err error
				if c.GetHeader("X-Test-Case") == "direct reader understated length" {
					_, err = io.Copy(io.Discard, c.Request.Body)
				} else {
					stored, err = common.GetBodyStorage(c)
				}
				if err != nil {
					c.AbortWithStatus(invalidRequestStatus(err))
					return
				}
				if c.GetHeader("X-Test-Case") == "panic" {
					panic("handler ended")
				}
				if c.GetHeader("X-Test-Case") == "cancel" {
					<-c.Request.Context().Done()
				}
			})
			var reader io.Reader = bytes.NewReader(tc.payload)
			if tc.name == "reader error" {
				reader = io.MultiReader(reader, admissionErrorReader{})
			}
			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", reader)
			request.Header.Set("X-Test-Case", tc.name)
			if tc.length != -2 {
				request.ContentLength = tc.length
			}
			request.Header.Set("Content-Encoding", tc.encoding)
			if tc.name == "cancel" {
				ctx, cancel := context.WithCancel(request.Context())
				cancel()
				request = request.WithContext(ctx)
			}
			response := httptest.NewRecorder()
			if tc.name == "panic" {
				assert.Panics(t, func() { router.ServeHTTP(response, request) })
			} else {
				router.ServeHTTP(response, request)
				assert.Equal(t, tc.status, response.Code)
			}
			if stored != nil {
				_, err := stored.NewReader()
				assert.ErrorIs(t, err, common.ErrStorageClosed)
			}
			common.SetDiskCacheConfig(common.DiskCacheConfig{})
			response = httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader([]byte("ok"))))
			assert.Equal(t, http.StatusOK, response.Code, "terminal paths release the only request slot")
		})
	}
}

type admissionErrorReader struct{}

func (admissionErrorReader) Read([]byte) (int, error) {
	return 0, errors.New("upload failed")
}

func TestRequestBodyAdmissionKeepsBodylessAndUnauthenticatedRequestsOutsideBudget(t *testing.T) {
	gin.SetMode(gin.TestMode)
	budget := common.NewRequestBodyBudget(1, 1)
	reservation := budget.TryAcquire(1)
	require.NotNil(t, reservation)
	t.Cleanup(reservation.Release)
	router := gin.New()
	router.Use(DecompressRequestMiddleware())
	router.POST("/v1/chat/completions", requestBodyAdmission(budget), func(c *gin.Context) { c.Status(http.StatusOK) })
	router.POST("/unauthenticated", func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) }, requestBodyAdmission(budget))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	assert.Equal(t, http.StatusOK, response.Code)
	counter := &admissionReadCounter{Reader: bytes.NewReader([]byte("x"))}
	request := httptest.NewRequest(http.MethodPost, "/unauthenticated", counter)
	response = httptest.NewRecorder()
	router.ServeHTTP(response, request)
	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.Zero(t, counter.reads.Load())
}

func TestRequestBodyAdmissionBusyUsesShieldForEachProtocol(t *testing.T) {
	mapleFuseTestSetup(t, "monitor")
	budget := common.NewRequestBodyBudget(1, 1)
	for _, tc := range []struct{ path, code string }{
		{path: "/v1/chat/completions", code: "OVERLOADED"},
		{path: "/v1/messages", code: "overloaded_error"},
		{path: "/v1beta/models/gemini:generateContent", code: "UNAVAILABLE"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			response := mapleFuseServe(t, tc.path, requestBodyAdmission(budget))
			assert.Equal(t, http.StatusServiceUnavailable, response.Code)
			assert.Equal(t, "1", response.Header().Get("Retry-After"))
			assert.Contains(t, response.Body.String(), tc.code)
			assert.NotContains(t, response.Body.String(), "budget")
			assert.NotContains(t, response.Body.String(), "256")
		})
	}
}

type admissionZeroReader struct{}

func (admissionZeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestRequestBodyAdmissionAcceptsSingle128MiBRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousDisk, previousMax := common.GetDiskCacheConfig(), constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 128
	common.SetDiskCacheConfig(common.DiskCacheConfig{})
	t.Cleanup(func() {
		common.SetDiskCacheConfig(previousDisk)
		constant.MaxRequestBodyMB = previousMax
	})
	const size = int64(128 << 20)
	budget := common.NewRequestBodyBudget(256<<20, 64)
	router := gin.New()
	var readErr error
	var retainedSize, replayedSize int64
	router.POST("/v1/chat/completions", DecompressRequestMiddleware(), requestBodyAdmission(budget), func(c *gin.Context) {
		storage, err := common.GetBodyStorage(c)
		readErr = err
		if err == nil {
			retainedSize = storage.Size()
			replayedSize, readErr = io.Copy(io.Discard, common.NewReplayableBodyReader(storage))
		}
	})
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", io.LimitReader(admissionZeroReader{}, size))
	request.ContentLength = size
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	require.NoError(t, readErr)
	assert.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, size, retainedSize)
	assert.Equal(t, size, replayedSize)
	reservation := budget.TryAcquire(256 << 20)
	require.NotNil(t, reservation, "the full default budget is available after completion")
	reservation.Release()
}

func (r *admissionReadCounter) Read(p []byte) (int, error) {
	r.reads.Add(1)
	return r.Reader.Read(p)
}

func TestRequestBodyAdmissionRejectsBeforeReadAndHoldsUntilResponseEnds(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousDisk := common.GetDiskCacheConfig()
	t.Cleanup(func() { common.SetDiskCacheConfig(previousDisk) })
	for _, mode := range []string{"bytes", "requests", "disk", "disk-full"} {
		t.Run(mode, func(t *testing.T) {
			common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: mode == "disk" || mode == "disk-full", ThresholdMB: 0, MaxSizeMB: 1, Path: t.TempDir()})
			payload := bytes.Repeat([]byte("input"), 1024)
			budgetBytes, slots := int64(len(payload)), 2
			if mode == "requests" {
				budgetBytes, slots = int64(2*len(payload)), 1
			}
			if mode == "disk-full" {
				config := common.GetDiskCacheConfig()
				config.MaxSizeMB = 0
				common.SetDiskCacheConfig(config)
			}
			budget := common.NewRequestBodyBudget(budgetBytes, slots)
			ready := make(chan error, 1)
			release := make(chan struct{})
			var once sync.Once
			finish := func() { once.Do(func() { close(release) }) }
			t.Cleanup(finish)
			var retained common.BodyStorage
			var replay []byte
			router := gin.New()
			router.POST("/v1/chat/completions", RouteTag("relay"), requestBodyAdmission(budget), requestBodyAdmission(budget), func(c *gin.Context) {
				storage, err := common.GetBodyStorage(c)
				if c.Query("hold") != "" {
					retained = storage
					if err == nil {
						var next common.BodyStorage
						next, err = common.GetBodyStorage(c)
						if err == nil {
							body := common.NewReplayableBodyReader(next)
							replay, err = io.ReadAll(body)
						}
					}
					ready <- err
					c.Header("Content-Type", "text/event-stream")
					c.Writer.WriteHeader(http.StatusOK)
					c.Writer.Flush()
					<-release
				}
				if err != nil {
					c.AbortWithStatus(invalidRequestStatus(err))
				}
			})
			firstDone := make(chan struct{})
			go func() {
				defer close(firstDone)
				router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/chat/completions?hold=1", bytes.NewReader(payload)))
			}()
			require.NoError(t, <-ready)
			assert.Equal(t, payload, replay, "repeated reads and retries preserve the request")
			assert.Equal(t, mode == "disk", retained.IsDisk())

			counter := &admissionReadCounter{Reader: bytes.NewReader(payload)}
			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", counter)
			request.ContentLength = int64(len(payload))
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			assert.Equal(t, http.StatusServiceUnavailable, response.Code)
			assert.Equal(t, "1", response.Header().Get("Retry-After"))
			assert.Zero(t, counter.reads.Load(), "busy requests must be rejected before body allocation")
			assert.NotContains(t, response.Body.String(), "budget")
			assert.NotContains(t, response.Body.String(), "memory")
			finish()
			<-firstDone
			_, err := retained.NewReader()
			assert.ErrorIs(t, err, common.ErrStorageClosed, "storage is closed before its reservation is released")
			response = httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(payload)))
			assert.Equal(t, http.StatusOK, response.Code, "completion releases bytes and request slots")
		})
	}
}
