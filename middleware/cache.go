package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

type frontendCacheWriter struct {
	gin.ResponseWriter
}

func (w *frontendCacheWriter) WriteHeader(status int) {
	if !w.Written() && status >= http.StatusBadRequest {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *frontendCacheWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func Cache() func(c *gin.Context) {
	return func(c *gin.Context) {
		c.Writer = &frontendCacheWriter{ResponseWriter: c.Writer}
		if mapleIsAPIPath(c.Request.URL.Path) {
			// Unknown API paths also pass through the web fallback cache handler.
			c.Header("Cache-Control", "no-store")
		} else if c.Request.RequestURI == "/" {
			c.Header("Cache-Control", "no-cache")
		} else {
			c.Header("Cache-Control", "max-age=604800") // one week
		}
		c.Header("Cache-Version", "b688f2fb5be447c25e5aa3bd063087a83db32a288bf6a4f35f2d8db310e40b14")
		c.Next()
	}
}
