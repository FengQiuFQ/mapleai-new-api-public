package backup

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const backupDumpAdvisoryKey int64 = 0x4d41504c4241434b

func pgAdvisoryLock(ctx context.Context, conn *sql.Conn) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		var locked bool
		if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", backupDumpAdvisoryKey).Scan(&locked); err != nil {
			return err
		}
		if locked {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
func pgAdvisoryUnlock(ctx context.Context, conn *sql.Conn) error {
	var released bool
	if err := conn.QueryRowContext(ctx, "SELECT pg_advisory_unlock($1)", backupDumpAdvisoryKey).Scan(&released); err != nil {
		return err
	}
	if !released {
		return fmt.Errorf("backup dump lock was not held")
	}
	return nil
}
