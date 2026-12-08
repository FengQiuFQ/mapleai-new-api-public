package processlock

import (
	"errors"
	"os"
	"sync"
)

var ErrBusy = errors.New("another application process holds the database maintenance lock")

// Lock is held shared by every normal application process. A restoring process
// upgrades only after its own complete operations have drained, so an exclusive
// lock proves no participating application process is still using the database.
type Lock struct {
	mu        sync.Mutex
	file      *os.File
	exclusive bool
	valid     bool
}

func OpenShared(path string) (*Lock, error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err := shared(file); err != nil {
		file.Close()
		return nil, errors.Join(ErrBusy, err)
	}
	return &Lock{file: file, valid: true}, nil
}

func (lock *Lock) Upgrade() error {
	lock.mu.Lock()
	defer lock.mu.Unlock()
	if lock.file == nil {
		return os.ErrClosed
	}
	if lock.exclusive {
		return nil
	}
	if err := exclusive(lock.file); err != nil {
		// flock upgrades and Windows lock conversions may relinquish the old
		// shared lock. Reacquire it; a failure means this process must stay fenced.
		if sharedErr := shared(lock.file); sharedErr != nil {
			lock.valid = false
			return errors.Join(ErrBusy, err, sharedErr)
		}
		return errors.Join(ErrBusy, err)
	}
	lock.exclusive = true
	return nil
}

func (lock *Lock) Valid() bool {
	lock.mu.Lock()
	defer lock.mu.Unlock()
	return lock.file != nil && lock.valid
}

func (lock *Lock) Close() error {
	lock.mu.Lock()
	defer lock.mu.Unlock()
	if lock.file == nil {
		return nil
	}
	err := errors.Join(unlock(lock.file), lock.file.Close())
	lock.file = nil
	return err
}
