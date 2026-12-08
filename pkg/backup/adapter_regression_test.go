package backup

import (
	"bytes"
	"context"
	"database/sql"
	"github.com/QuantumNous/new-api/common"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	mysqlconfig "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
)

func TestSQLiteDumperWALRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 CLI is required for this isolated adapter test")
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "source.db")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE accounts(id INTEGER PRIMARY KEY, balance INTEGER); CREATE TABLE telemetry(id INTEGER); INSERT INTO accounts VALUES(1,73); INSERT INTO telemetry VALUES(1)")
	require.NoError(t, err)
	var guarded atomic.Int32
	dumper := &SQLiteDumper{DB: db, Path: path, RestoreGuard: func(context.Context) (func(error), error) {
		guarded.Add(1)
		return func(err error) { require.NoError(t, err) }, nil
	}}
	reader, err := dumper.Dump(ctx)
	require.NoError(t, err)
	info, err := reader.(*removeOnClose).Stat()
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	archive, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	_, err = db.Exec("UPDATE accounts SET balance=19")
	require.NoError(t, err)
	require.NoError(t, dumper.Restore(ctx, bytes.NewReader(archive)))
	var balance int
	require.NoError(t, db.QueryRow("SELECT balance FROM accounts").Scan(&balance))
	require.Equal(t, 73, balance)
	require.EqualValues(t, 1, guarded.Load())

	partial, err := dumper.DumpWithOptions(ctx, BackupDumpOptions{ExcludeTableData: []string{"telemetry"}})
	require.NoError(t, err)
	partialPath := filepath.Join(t.TempDir(), "partial.db")
	out, err := os.Create(partialPath)
	require.NoError(t, err)
	_, err = io.Copy(out, partial)
	require.NoError(t, err)
	require.NoError(t, out.Close())
	require.NoError(t, partial.Close())
	snapshot, err := sql.Open("sqlite", partialPath)
	require.NoError(t, err)
	defer snapshot.Close()
	var count int
	require.NoError(t, snapshot.QueryRow("SELECT COUNT(*) FROM telemetry").Scan(&count))
	require.Zero(t, count)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM telemetry").Scan(&count))
	require.Equal(t, 1, count)
	require.Error(t, dumper.Restore(ctx, strings.NewReader("invalid")))
	require.EqualValues(t, 1, guarded.Load(), "invalid archives must be rejected before maintenance")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = dumper.Dump(cancelled)
	require.Error(t, err)
}

func TestMySQLDumperRoundTrip(t *testing.T) {
	raw := os.Getenv("TEST_MYSQL_DSN")
	if raw == "" {
		t.Skip("TEST_MYSQL_DSN is not configured")
	}
	config, err := mysqlconfig.ParseDSN(raw)
	require.NoError(t, err)
	admin, err := sql.Open("mysql", raw)
	require.NoError(t, err)
	defer admin.Close()
	schema := "backup_fixture_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec("CREATE DATABASE " + mysqlIdent(schema))
	require.NoError(t, err)
	defer admin.Exec("DROP DATABASE " + mysqlIdent(schema))
	config.DBName = schema
	db, err := sql.Open("mysql", config.FormatDSN())
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("CREATE TABLE entries(id BIGINT PRIMARY KEY, text_value TEXT NULL, bytes_value BLOB NULL) ENGINE=InnoDB")
	require.NoError(t, err)
	texts := []any{nil, "", "a\x00b", "测试"}
	binaries := []any{nil, []byte{}, []byte("a\x00b"), []byte{0, 255, 7}}
	for i := range texts {
		_, err = db.Exec("INSERT INTO entries VALUES(?,?,?)", i, texts[i], binaries[i])
		require.NoError(t, err)
	}
	dumper := &MySQLDumper{DB: db, Schema: schema, RestoreGuard: func(context.Context) (func(error), error) { return func(error) {}, nil }}
	reader, err := dumper.Dump(context.Background())
	require.NoError(t, err)
	archive, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	_, err = db.Exec("DELETE FROM entries")
	require.NoError(t, err)
	require.NoError(t, dumper.Restore(context.Background(), bytes.NewReader(archive)))
	rows, err := db.Query("SELECT id, text_value, bytes_value, text_value IS NULL, bytes_value IS NULL FROM entries ORDER BY id")
	require.NoError(t, err)
	defer rows.Close()
	for i, value := range [][]byte{nil, {}, []byte("a\x00b"), {0, 255, 7}} {
		require.True(t, rows.Next())
		var id int
		var text, binary []byte
		var textNull, binaryNull bool
		require.NoError(t, rows.Scan(&id, &text, &binary, &textNull, &binaryNull))
		require.Equal(t, i, id)
		if i == 3 {
			require.Equal(t, []byte("测试"), text)
		} else {
			require.Equal(t, value, text)
		}
		require.Equal(t, value, binary)
		require.Equal(t, i == 0, textNull)
		require.Equal(t, i == 0, binaryNull)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())

	// A missing completion marker rolls back deletes and rows already streamed.
	lines := bytes.Split(bytes.TrimSpace(archive), []byte("\n"))
	archive = bytes.Join(lines[:len(lines)-1], []byte("\n"))
	require.Error(t, dumper.Restore(context.Background(), bytes.NewReader(archive)))
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entries").Scan(&count))
	require.Equal(t, 4, count)
	var checks int
	require.NoError(t, db.QueryRow("SELECT @@FOREIGN_KEY_CHECKS").Scan(&checks))
	require.Equal(t, 1, checks)
	_, err = db.Exec("CREATE TABLE derived_values(id INT, doubled INT GENERATED ALWAYS AS(id*2) STORED) ENGINE=InnoDB")
	require.NoError(t, err)
	reader, err = dumper.Dump(context.Background())
	require.NoError(t, err)
	_, err = io.ReadAll(reader)
	require.ErrorContains(t, err, "generated columns")
	_ = reader.Close()
}

func TestPgDumperConnectionPolicyRoundTrip(t *testing.T) {
	raw := os.Getenv("TEST_POSTGRES_DSN")
	if raw == "" {
		t.Skip("TEST_POSTGRES_DSN is not configured")
	}
	if _, err := exec.LookPath("pg_dump"); err != nil {
		t.Skip("PostgreSQL client tools are required for this isolated adapter test")
	}
	parsed, err := pgx.ParseConfig(raw)
	require.NoError(t, err)
	admin, err := sql.Open("pgx", raw)
	require.NoError(t, err)
	defer admin.Close()
	schema := "backup_fixture_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec("CREATE DATABASE " + schema)
	require.NoError(t, err)
	defer admin.Exec("DROP DATABASE " + schema + " WITH (FORCE)")
	// URL DSN from the isolated fixture; password and TLS parameters stay in env.
	connection := strings.Replace(raw, "/"+parsed.Database+"?", "/"+schema+"?", 1)
	db, err := sql.Open("pgx", connection)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("CREATE TABLE accounts(id BIGINT PRIMARY KEY, balance BIGINT); INSERT INTO accounts VALUES(1,73)")
	require.NoError(t, err)
	dumper := NewPgDumper(&RuntimeConfig{Database: DatabaseConfig{ConnectionString: connection, Password: parsed.Password}}, db)
	reader, err := dumper.Dump(context.Background())
	require.NoError(t, err)
	archive, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	_, err = db.Exec("UPDATE accounts SET balance=19")
	require.NoError(t, err)
	require.NoError(t, dumper.Restore(context.Background(), bytes.NewReader(archive)))
	var balance int
	require.NoError(t, db.QueryRow("SELECT balance FROM accounts").Scan(&balance))
	require.Equal(t, 73, balance)
	malicious := append(append([]byte{}, archive...), []byte("\n\\! touch /tmp/backup-untrusted-command\n")...)
	require.Error(t, dumper.Restore(context.Background(), bytes.NewReader(malicious)))
	require.NoError(t, db.QueryRow("SELECT balance FROM accounts").Scan(&balance))
	require.Equal(t, 73, balance)
}

func TestPgDumperPreservesTLSWithoutCommandLineSecrets(t *testing.T) {
	connection := "postgres://fixture:secret@db.invalid/app?sslmode=verify-full&sslrootcert=%2Fprivate%2Froot.crt&sslcert=%2Fprivate%2Fclient.crt&sslkey=%2Fprivate%2Fclient.key"
	d := &PgDumper{cfg: &DatabaseConfig{ConnectionString: connection}}
	_, args := d.pgDumpCommandForExcludes(nil)
	require.NotContains(t, strings.Join(args, " "), "secret")
	cmd := exec.Command("pg_dump", args...)
	require.NoError(t, d.configureConnection(cmd))
	require.Contains(t, cmd.Env, "PGSSLMODE=verify-full")
	require.Contains(t, cmd.Env, "PGPASSWORD=secret")
	require.Contains(t, cmd.Env, "PGSSLROOTCERT=/private/root.crt")
	require.NotContains(t, cmd.Env, "PGSSLMODE=require")
}

func TestBackupNullValueEncoding(t *testing.T) {
	for _, value := range []mysqlValue{{Null: true}, {Value: []byte{}}, {Value: []byte{0, 255}}} {
		data, err := common.Marshal(value)
		require.NoError(t, err)
		var decoded mysqlValue
		require.NoError(t, common.Unmarshal(data, &decoded))
		require.Equal(t, value.Null, decoded.Null)
		if !decoded.Null {
			parameter := append([]byte{}, decoded.Value...)
			require.NotNil(t, parameter)
			require.Equal(t, value.Value, parameter)
		}
	}
}

func TestPostgresConnectionEnvironment(t *testing.T) {
	environment, err := postgresConnectionEnvironment(`host='db.example.test' port=5432 dbname=fixture user=fixture password='quote\' and space' sslmode=verify-ca sslrootcert='/private/ca bundle.crt'`)
	require.NoError(t, err)
	require.Contains(t, environment, "PGPASSWORD=quote' and space")
	require.Contains(t, environment, "PGSSLMODE=verify-ca")
	require.Contains(t, environment, "PGSSLROOTCERT=/private/ca bundle.crt")
	environment, err = postgresConnectionEnvironment("postgresql://fixture:p%40ss@[::1]:5432/fixture?sslmode=verify-full")
	require.NoError(t, err)
	require.Contains(t, environment, "PGHOST=::1")
	require.Contains(t, environment, "PGPASSWORD=p@ss")
	for _, raw := range []string{"sslmode='unfinished", "host=example.invalid password=trailing\\", "host='a'port=3", "postgres://host/db?sslmode=verify-full&sslmode=disable", "host=host unknown_parameter=value", "host=host sslpassword=private", "host=host sslnegotiation=direct"} {
		_, err = postgresConnectionEnvironment(raw)
		require.Error(t, err)
	}
}
