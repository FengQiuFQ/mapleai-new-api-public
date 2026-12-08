package processlock

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestProcessLockFixture(t *testing.T) {
	path := os.Getenv("MAPLE_TEST_PROCESS_LOCK")
	if path == "" {
		return
	}
	lock, err := OpenShared(path)
	if os.Getenv("MAPLE_TEST_PROCESS_LOCK_MODE") == "blocked" {
		if err == nil {
			lock.Close()
			t.Fatal("another process entered an exclusive restore")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	fmt.Println("LOCKED")
	if os.Getenv("MAPLE_TEST_PROCESS_LOCK_MODE") == "hold" {
		_, _ = os.Stdin.Read(make([]byte, 1))
	}
}

func processFixture(t *testing.T, path, mode string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProcessLockFixture$")
	command.Env = append(os.Environ(), "MAPLE_TEST_PROCESS_LOCK="+path, "MAPLE_TEST_PROCESS_LOCK_MODE="+mode)
	return command
}

func TestSharedWritersBlockRestoreAndExclusiveBlocksNewProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "application.lock")
	lock, err := OpenShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	peer := processFixture(t, path, "hold")
	stdin, err := peer.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := peer.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := peer.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "LOCKED\n" && line != "LOCKED\r\n" {
		t.Fatalf("peer did not acquire shared writer lock: %q %v", line, err)
	}
	if err := lock.Upgrade(); err == nil {
		t.Fatal("restore entered while another writer process was live")
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := peer.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := lock.Upgrade(); err != nil {
		t.Fatal(err)
	}
	if output, err := processFixture(t, path, "blocked").CombinedOutput(); err != nil {
		t.Fatalf("exclusive restore failed to exclude a new process: %s %v", output, err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if output, err := processFixture(t, path, "shared").CombinedOutput(); err != nil {
		t.Fatalf("process lock did not release on shutdown: %s %v", output, err)
	}
}
