package service

import "context"

type backupExpectedRevisionKey struct{}
type backupExpectedRevision struct {
	key      string
	revision int64
}

func WithBackupExpectedRevision(ctx context.Context, action string, revision int64) context.Context {
	key := "backup_records"
	switch action {
	case "s3_config", "test_s3":
		key = "backup_s3_config"
	case "github_config", "test_github":
		key = "backup_github_config"
	case "schedule", "create":
		key = "backup_schedule"
	}
	return context.WithValue(ctx, backupExpectedRevisionKey{}, backupExpectedRevision{key: key, revision: revision})
}
