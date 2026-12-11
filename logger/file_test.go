package logger

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFileLogsBoundStorageWithoutDeletingCurrentOrUnrelatedFiles(t *testing.T) {
	previous := GetCurrentLogPath()
	t.Cleanup(func() { currentLogPathMu.Lock(); currentLogPath = previous; currentLogPathMu.Unlock() })
	directory := t.TempDir()
	unrelated := filepath.Join(directory, "other-service.log")
	require.NoError(t, os.WriteFile(unrelated, []byte("preserved"), 0o600))
	legacy := filepath.Join(directory, "oneapi-20260101000000.log")
	require.NoError(t, os.WriteFile(legacy, []byte(strings.Repeat("x", 100)), 0o600))
	require.NoError(t, os.Chtimes(legacy, time.Unix(0, 0), time.Unix(0, 0)))
	matchingDirectory := filepath.Join(directory, "oneapi-20260101000001.log")
	require.NoError(t, os.Mkdir(matchingDirectory, 0o700))
	link := filepath.Join(directory, "oneapi-20260101000002.log")
	hasLink := os.Symlink(unrelated, link) == nil
	w, err := newRetainedLogWriter(directory, 16, 2)
	require.NoError(t, err)
	t.Cleanup(func() { _ = w.Close() })
	_, err = os.Stat(legacy)
	assert.True(t, os.IsNotExist(err), "oversized closed legacy log must not escape the byte budget")

	var writers sync.WaitGroup
	for range 4 {
		writers.Go(func() {
			n, err := w.Write([]byte(strings.Repeat("a", 20)))
			assert.NoError(t, err)
			assert.Equal(t, 20, n)
		})
	}
	writers.Wait()
	active := GetCurrentLogPath()
	_, err = os.Stat(active)
	require.NoError(t, err, "current log must remain present")
	entries, err := os.ReadDir(directory)
	require.NoError(t, err)
	var count int
	var bytes int64
	for _, entry := range entries {
		if !ownedLogName.MatchString(entry.Name()) || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		require.NoError(t, err)
		count++
		bytes += info.Size()
		assert.LessOrEqual(t, info.Size(), int64(16))
	}
	assert.LessOrEqual(t, count, 3)
	assert.LessOrEqual(t, bytes, int64(48))
	preserved, err := os.ReadFile(unrelated)
	require.NoError(t, err)
	assert.Equal(t, "preserved", string(preserved))
	_, err = os.Stat(matchingDirectory)
	assert.NoError(t, err, "matching directory is not an application log")
	if hasLink {
		_, err = os.Lstat(link)
		assert.NoError(t, err, "symlink must not be removed")
	}
	_, err = w.Write([]byte("still open"))
	require.NoError(t, err)
}
