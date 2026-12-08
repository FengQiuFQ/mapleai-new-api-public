package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	_ "github.com/glebarez/go-sqlite"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// SQLiteDumper uses sqlite3's online backup/restore API. It never copies the
// live main database or WAL files. The destination is an owned 0600 temp file.
type SQLiteDumper struct {
	DB           *sql.DB
	Path         string
	Binary       string
	RestoreGuard func(context.Context) (func(error), error)
}

func (d *SQLiteDumper) command(ctx context.Context, args ...string) *exec.Cmd {
	name := d.Binary
	if name == "" {
		name = "sqlite3"
	}
	return exec.CommandContext(ctx, name, args...)
}
func sqliteDotQuote(value string) string {
	return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(value) + "\""
}
func (d *SQLiteDumper) Dump(ctx context.Context) (io.ReadCloser, error) {
	return d.DumpWithOptions(ctx, BackupDumpOptions{})
}
func (d *SQLiteDumper) DumpWithOptions(ctx context.Context, opts BackupDumpOptions) (io.ReadCloser, error) {
	if d.DB == nil || d.Path == "" || strings.ContainsAny(d.Path, "\r\n\x00") {
		return nil, errors.New("SQLite backup is not configured")
	}
	file, err := os.CreateTemp("", "mapleai-backup-stage-sqlite-*.db")
	if err != nil {
		return nil, err
	}
	name := file.Name()
	if err = file.Close(); err != nil {
		_ = os.Remove(name)
		return nil, err
	}
	clean := func() { _ = os.Remove(name) }
	cmd := d.command(ctx, "-batch", "-bail", d.Path, ".timeout 30000", ".backup "+sqliteDotQuote(name))
	if output, err := cmd.CombinedOutput(); err != nil {
		clean()
		return nil, fmt.Errorf("SQLite backup failed: %w (%s)", err, pgDumpFailureDetail(output, ""))
	}
	if err := os.Chmod(name, 0600); err != nil {
		clean()
		return nil, err
	}
	snapshot, err := sql.Open("sqlite", name+"?_pragma=busy_timeout(30000)")
	if err != nil {
		clean()
		return nil, err
	}
	defer snapshot.Close()
	if len(opts.ExcludeTableData) > 0 {
		tables, err := snapshot.QueryContext(ctx, "SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
		if err != nil {
			clean()
			return nil, err
		}
		var names []string
		for tables.Next() {
			var table string
			if err := tables.Scan(&table); err != nil {
				tables.Close()
				clean()
				return nil, err
			}
			names = append(names, table)
		}
		err = tables.Err()
		tables.Close()
		if err != nil {
			clean()
			return nil, err
		}
		tx, err := snapshot.BeginTx(ctx, nil)
		if err != nil {
			clean()
			return nil, err
		}
		defer tx.Rollback()
		for _, pattern := range opts.ExcludeTableData {
			pattern = strings.TrimPrefix(pattern, "public.")
			if !runtimeExcludeTablePattern.MatchString(pattern) {
				clean()
				return nil, errors.New("invalid excluded table")
			}
			for _, table := range names {
				matches, _ := filepath.Match(pattern, table)
				if matches {
					if _, err := tx.ExecContext(ctx, `DELETE FROM "`+strings.ReplaceAll(table, `"`, `""`)+`"`); err != nil {
						clean()
						return nil, err
					}
				}
			}
		}
		if err := tx.Commit(); err != nil {
			clean()
			return nil, err
		}
	}
	var integrity string
	if err := snapshot.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&integrity); err != nil || integrity != "ok" {
		clean()
		return nil, errors.New("SQLite snapshot integrity check failed")
	}
	out, err := os.Open(name)
	if err != nil {
		clean()
		return nil, err
	}
	return &removeOnClose{File: out, path: name}, nil
}
func (d *SQLiteDumper) Restore(ctx context.Context, src io.Reader) (result error) {
	if d.RestoreGuard == nil {
		return errors.New("SQLite restore maintenance is not configured")
	}
	file, err := os.CreateTemp("", "mapleai-backup-stage-restore-*.db")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if _, err := io.Copy(file, src); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	snapshot, err := sql.Open("sqlite", "file:"+name+"?mode=ro&immutable=1")
	if err != nil {
		return err
	}
	var integrity string
	err = snapshot.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&integrity)
	snapshot.Close()
	if err != nil || integrity != "ok" {
		return errors.New("SQLite restore archive integrity check failed")
	}
	finish, err := d.RestoreGuard(ctx)
	if err != nil {
		return err
	}
	defer func() { finish(result) }()
	cmd := d.command(ctx, "-batch", "-bail", d.Path, ".timeout 30000", ".restore "+sqliteDotQuote(name))
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("SQLite restore result requires reconciliation: %w (%s)", err, pgDumpFailureDetail(output, ""))
	}
	return nil
}

type removeOnClose struct {
	*os.File
	path string
	once sync.Once
	err  error
}

func (r *removeOnClose) Close() error {
	r.once.Do(func() { r.err = errors.Join(r.File.Close(), os.Remove(r.path)) })
	return r.err
}
