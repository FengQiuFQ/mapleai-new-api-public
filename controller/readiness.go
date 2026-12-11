package controller

import (
	"context"
	"database/sql"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
)

type databaseReadiness struct {
	databases [2]*gorm.DB
	checkedAt time.Time
	ready     bool
}

var readinessCache atomic.Pointer[databaseReadiness]
var readinessChecks singleflight.Group

// GetReadiness keeps dependency failures out of the public configuration API.
// A shared, bounded check prevents concurrent probes from opening extra connections.
func GetReadiness(c *gin.Context) {
	databases := [2]*gorm.DB{model.DB, model.LOG_DB}
	cached := readinessCache.Load()
	ready := false
	if cached != nil && cached.databases == databases && time.Since(cached.checkedAt) < time.Second {
		ready = cached.ready
	} else {
		result := readinessChecks.DoChan("databases", func() (any, error) {
			cached := readinessCache.Load()
			if cached != nil && cached.databases == databases && time.Since(cached.checkedAt) < time.Second {
				return cached.ready, nil
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			ready := true
			var previous *sql.DB
			for _, db := range databases {
				if db == nil {
					ready = false
					break
				}
				pool, err := db.DB()
				if err != nil || pool != previous && pool.PingContext(ctx) != nil {
					ready = false
					break
				}
				previous = pool
			}
			readinessCache.Store(&databaseReadiness{databases: databases, checkedAt: time.Now(), ready: ready})
			return ready, nil
		})
		select {
		case checked := <-result:
			ready, _ = checked.Val.(bool)
		case <-c.Request.Context().Done():
		}
	}
	c.Header("Cache-Control", "no-store")
	status := http.StatusOK
	if !ready {
		status = http.StatusServiceUnavailable
	}
	c.JSON(status, gin.H{"success": ready})
}
