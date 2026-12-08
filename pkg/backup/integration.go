package backup

import (
	"context"
	"errors"
	"strings"
	"time"
)

func (s *BackupService) acquireOperation(ctx context.Context) (context.Context, func(), error) {
	if s.OperationContextLease != nil {
		return s.OperationContextLease(ctx)
	}
	if s.OperationLease == nil {
		return ctx, func() {}, nil
	}
	release, err := s.OperationLease(ctx)
	return ctx, release, err
}

func (s *BackupService) acquireRestoreOperation(ctx context.Context) (func(), error) {
	if s.RestoreOperationLease != nil {
		return s.RestoreOperationLease(ctx)
	}
	if s.OperationLease != nil {
		return s.OperationLease(ctx)
	}
	return func() {}, nil
}

func (s *BackupService) enterRestore(ctx context.Context) (context.Context, func(error), error) {
	if s.RestoreMaintenance != nil {
		return s.RestoreMaintenance(ctx)
	}
	return ctx, func(error) {}, nil
}

func (s *BackupService) backgroundOperation(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 30*time.Minute)
	stop := context.AfterFunc(s.bgCtx, cancel)
	return ctx, func() { stop(); cancel() }
}

func (s *BackupService) saveAfterOperation(ctx context.Context, record *BackupRecord) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return s.saveRecord(ctx, record)
}
func (t resolvedBackupTarget) endpoint() string {
	if t.s3Cfg == nil {
		return ""
	}
	return strings.TrimRight(t.s3Cfg.Endpoint, "/")
}
func (t resolvedBackupTarget) bucket() string {
	if t.s3Cfg == nil {
		return ""
	}
	return t.s3Cfg.Bucket
}
func (t resolvedBackupTarget) region() string {
	if t.s3Cfg == nil {
		return ""
	}
	return t.s3Cfg.Region
}
func s3CredentialDestinationMatches(a, b *BackupS3Config) bool {
	return strings.TrimRight(a.Endpoint, "/") == strings.TrimRight(b.Endpoint, "/") && a.Bucket == b.Bucket && a.Region == b.Region && a.AccessKeyID == b.AccessKeyID
}
func (s *BackupService) Cleanup(ctx context.Context) error {
	ctx, release, err := s.acquireOperation(ctx)
	if err != nil {
		return err
	}
	defer release()
	cfg, err := s.GetSchedule(ctx)
	if err != nil {
		return err
	}
	return s.cleanupOldBackups(ctx, cfg)
}
func (s *BackupService) SetLifetime(ctx context.Context) {
	if ctx != nil {
		if s.bgCancel != nil {
			s.bgCancel()
		}
		s.bgCtx, s.bgCancel = context.WithCancel(ctx)
	}
}

// StopAndWait reports completion only after every tracked writer has exited.
// A timeout leaves shutdown in progress; callers must retain the process lock.
func (s *BackupService) StopAndWait(ctx context.Context) error {
	s.shuttingDown.Store(true)
	if s.bgCancel != nil {
		s.bgCancel()
	}
	s.syncMu.Lock()
	if s.syncCancel != nil {
		s.syncCancel()
		s.syncCancel = nil
	}
	s.syncMu.Unlock()
	s.cronMu.Lock()
	var cronDone context.Context
	if s.cronSched != nil {
		cronDone = s.cronSched.Stop()
	}
	s.cronMu.Unlock()
	done := make(chan struct{})
	go func() {
		s.syncWG.Wait()
		if cronDone != nil {
			<-cronDone.Done()
		}
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func IsOperationConflict(err error) bool {
	return errors.Is(err, ErrBackupInProgress) || errors.Is(err, ErrRestoreInProgress)
}
