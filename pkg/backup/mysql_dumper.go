package backup

import (
	"bufio"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// MySQLDumper reads every InnoDB table in one repeatable-read snapshot. Its
// typed archive contains data and column identities, never executable SQL.
// Restore is atomic into an identically migrated schema under maintenance.
type MySQLDumper struct {
	DB           *sql.DB
	Schema       string
	RestoreGuard func(context.Context) (func(error), error)
}
type mysqlArchiveRow struct {
	Table   string       `json:"table"`
	Columns []string     `json:"columns,omitempty"`
	Values  []mysqlValue `json:"values,omitempty"`
	Count   int64        `json:"count,omitempty"`
	Kind    string       `json:"kind"`
}
type mysqlValue struct {
	Null  bool   `json:"null,omitempty"`
	Value []byte `json:"value,omitempty"`
}

func mysqlIdent(s string) string { return "`" + strings.ReplaceAll(s, "`", "``") + "`" }
func (d *MySQLDumper) Dump(ctx context.Context) (io.ReadCloser, error) {
	return d.DumpWithOptions(ctx, BackupDumpOptions{})
}
func (d *MySQLDumper) DumpWithOptions(ctx context.Context, opts BackupDumpOptions) (io.ReadCloser, error) {
	if d.DB == nil || d.Schema == "" {
		return nil, errors.New("MySQL backup is not configured")
	}
	read, write := io.Pipe()
	go func() { err := d.dump(ctx, write, opts); _ = write.CloseWithError(err) }()
	return read, nil
}
func (d *MySQLDumper) dump(ctx context.Context, out io.Writer, opts BackupDumpOptions) error {
	tx, err := d.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "SELECT TABLE_NAME, ENGINE FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_TYPE = 'BASE TABLE' ORDER BY TABLE_NAME", d.Schema)
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var name, engine string
		if err := rows.Scan(&name, &engine); err != nil {
			rows.Close()
			return err
		}
		if engine != "InnoDB" {
			rows.Close()
			return errors.New("MySQL backup requires transactional InnoDB tables")
		}
		tables = append(tables, name)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var generated int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND GENERATION_EXPRESSION <> ''", d.Schema).Scan(&generated); err != nil {
		return err
	}
	if generated != 0 {
		return errors.New("MySQL backup requires a schema without generated columns")
	}
	enc := json.NewEncoder(out)
	if err := enc.Encode(mysqlArchiveRow{Kind: "mapleai-mysql-v1"}); err != nil {
		return err
	}
	for _, table := range tables {
		r, err := tx.QueryContext(ctx, "SELECT * FROM "+mysqlIdent(table))
		if err != nil {
			return err
		}
		columns, err := r.Columns()
		if err != nil {
			r.Close()
			return err
		}
		if err := enc.Encode(mysqlArchiveRow{Kind: "table", Table: table, Columns: columns}); err != nil {
			r.Close()
			return err
		}
		excluded := false
		for _, pattern := range opts.ExcludeTableData {
			pattern = strings.TrimPrefix(pattern, "public.")
			if !runtimeExcludeTablePattern.MatchString(pattern) {
				r.Close()
				return errors.New("invalid excluded table")
			}
			if pattern == table || strings.HasSuffix(pattern, "*") && strings.HasPrefix(table, strings.TrimSuffix(pattern, "*")) {
				excluded = true
			}
		}
		count := int64(0)
		for r.Next() {
			if excluded {
				continue
			}
			values := make([]sql.RawBytes, len(columns))
			dest := make([]any, len(columns))
			for i := range dest {
				dest[i] = &values[i]
			}
			if err := r.Scan(dest...); err != nil {
				r.Close()
				return err
			}
			record := mysqlArchiveRow{Kind: "row", Table: table, Values: make([]mysqlValue, len(columns))}
			for i, v := range values {
				record.Values[i] = mysqlValue{Null: v == nil, Value: append([]byte{}, v...)}
			}
			if err := enc.Encode(record); err != nil {
				r.Close()
				return err
			}
			count++
		}
		err = r.Err()
		r.Close()
		if err != nil {
			return err
		}
		if err := enc.Encode(mysqlArchiveRow{Kind: "end", Table: table, Count: count}); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return enc.Encode(mysqlArchiveRow{Kind: "complete", Count: int64(len(tables))})
}
func (d *MySQLDumper) Restore(ctx context.Context, src io.Reader) (result error) {
	if d.RestoreGuard == nil {
		return errors.New("MySQL restore maintenance is not configured")
	}
	finish, err := d.RestoreGuard(ctx)
	if err != nil {
		return err
	}
	defer func() { finish(result) }()
	conn, err := d.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "SET SESSION FOREIGN_KEY_CHECKS=0"); err != nil {
		return err
	}
	defer func() {
		if _, err := conn.ExecContext(context.WithoutCancel(ctx), "SET SESSION FOREIGN_KEY_CHECKS=1"); err != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var generated int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND GENERATION_EXPRESSION <> ''", d.Schema).Scan(&generated); err != nil {
		return err
	}
	if generated != 0 {
		return errors.New("MySQL restore requires a schema without generated columns")
	}
	decoder := json.NewDecoder(bufio.NewReaderSize(src, 64<<10))
	var row mysqlArchiveRow
	if err := decoder.Decode(&row); err != nil || row.Kind != "mapleai-mysql-v1" {
		return errors.New("invalid MySQL backup header")
	}
	tables := map[string]bool{}
	var current string
	var columns []string
	var count int64
	for {
		row = mysqlArchiveRow{}
		if err := decoder.Decode(&row); err != nil {
			return fmt.Errorf("incomplete MySQL backup: %w", err)
		}
		switch row.Kind {
		case "table":
			if current != "" || row.Table == "" || tables[row.Table] || len(row.Columns) == 0 {
				return errors.New("invalid MySQL table framing")
			}
			check, err := tx.QueryContext(ctx, "SELECT * FROM "+mysqlIdent(row.Table)+" LIMIT 0")
			if err != nil {
				return errors.New("restore schema does not match the archive")
			}
			actual, err := check.Columns()
			check.Close()
			if err != nil || strings.Join(actual, "\x00") != strings.Join(row.Columns, "\x00") {
				return errors.New("restore columns do not match the archive")
			}
			var engine string
			if err := tx.QueryRowContext(ctx, "SELECT ENGINE FROM information_schema.TABLES WHERE TABLE_SCHEMA=? AND TABLE_NAME=?", d.Schema, row.Table).Scan(&engine); err != nil || engine != "InnoDB" {
				return errors.New("restore requires transactional InnoDB tables")
			}
			current = row.Table
			columns = row.Columns
			count = 0
			tables[current] = true
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+mysqlIdent(current)); err != nil {
				return err
			}
		case "row":
			if current == "" || row.Table != current || len(row.Values) != len(columns) {
				return errors.New("invalid MySQL row framing")
			}
			names := make([]string, len(columns))
			args := make([]any, len(columns))
			placeholders := make([]string, len(columns))
			for i, column := range columns {
				names[i] = mysqlIdent(column)
				placeholders[i] = "?"
				if !row.Values[i].Null {
					args[i] = append([]byte{}, row.Values[i].Value...)
				}
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO "+mysqlIdent(current)+" ("+strings.Join(names, ",")+") VALUES ("+strings.Join(placeholders, ",")+")", args...); err != nil {
				return err
			}
			count++
		case "end":
			if current == "" || row.Table != current || row.Count != count {
				return errors.New("invalid MySQL table count")
			}
			current = ""
			columns = nil
		case "complete":
			if current != "" || int64(len(tables)) != row.Count {
				return errors.New("invalid MySQL completion marker")
			}
			var total int64
			if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA=? AND TABLE_TYPE='BASE TABLE'", d.Schema).Scan(&total); err != nil || total != row.Count {
				return errors.New("restore table set differs from the archive")
			}
			if err := decoder.Decode(&row); err != io.EOF {
				return errors.New("unexpected MySQL archive trailer")
			}
			return tx.Commit()
		default:
			return errors.New("invalid MySQL archive record")
		}
	}
}
