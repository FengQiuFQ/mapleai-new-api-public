package logger

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"
)

var ownedLogName = regexp.MustCompile(`^oneapi-[0-9]{14}(?:-[0-9]+)?\.log$`)

// retainedLogWriter bounds both ordinary logger and Gin file output. Each
// container must have its own log directory; only closed application files age out.
type retainedLogWriter struct {
	sync.Mutex
	directory string
	file      *os.File
	size      int64
	maxBytes  int64
	backups   int
}

func newRetainedLogWriter(directory string, maxBytes int64, backups int) (*retainedLogWriter, error) {
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return nil, err
	}
	w := &retainedLogWriter{directory: absolute, maxBytes: maxBytes, backups: backups}
	if err := w.rotate(); err != nil {
		if w.file != nil {
			_ = w.file.Close()
		}
		return nil, err
	}
	return w, nil
}

func (w *retainedLogWriter) Write(p []byte) (int, error) {
	w.Lock()
	defer w.Unlock()
	total := 0
	for len(p) > 0 {
		if w.size == w.maxBytes {
			if err := w.rotate(); err != nil {
				return total, err
			}
		}
		count := min(int64(len(p)), w.maxBytes-w.size)
		n, err := w.file.Write(p[:count])
		w.size += int64(n)
		total += n
		p = p[n:]
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func (w *retainedLogWriter) Close() error {
	w.Lock()
	defer w.Unlock()
	return w.file.Close()
}

func (w *retainedLogWriter) rotate() error {
	file, err := os.CreateTemp(w.directory, "oneapi-"+time.Now().Format("20060102150405")+"-*.log")
	if err != nil {
		return err
	}
	if w.file != nil {
		_ = w.file.Close()
	}
	w.file, w.size = file, 0
	currentLogPathMu.Lock()
	currentLogPath = file.Name()
	currentLogPathMu.Unlock()

	entries, err := os.ReadDir(w.directory)
	if err != nil {
		return err
	}
	var closed []os.FileInfo
	for _, entry := range entries {
		if !ownedLogName.MatchString(entry.Name()) || entry.Type()&os.ModeSymlink != 0 || filepath.Join(w.directory, entry.Name()) == file.Name() {
			continue
		}
		info, err := entry.Info()
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			closed = append(closed, info)
		}
	}
	slices.SortFunc(closed, func(a, b os.FileInfo) int {
		return b.ModTime().Compare(a.ModTime())
	})
	var kept int
	var bytes int64
	for _, info := range closed {
		if kept < w.backups && bytes+info.Size() <= int64(w.backups)*w.maxBytes {
			kept++
			bytes += info.Size()
			continue
		}
		if err := os.Remove(filepath.Join(w.directory, info.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
