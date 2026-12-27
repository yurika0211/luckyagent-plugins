//go:build windows || linux || darwin || freebsd || openbsd || netbsd || dragonfly

package plugins

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestMutationGuardOwnerExit(t *testing.T) {
	if len(os.Args) == 5 && os.Args[2] == "--" && os.Args[3] == "crash-guard-owner" {
		root := os.Args[4]
		// This test child performs no install. Exit before normal lock cleanup.
		m, err := NewManager(root)
		if err != nil {
			t.Fatal(err)
		}
		unlock, err := m.lock()
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		os.Exit(23)
	}
	m := storeManager(t)
	initial, err := m.Install(context.Background(), storeFixture(t, "review", false), InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	other, err := NewManager(m.Root())
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := m.lock()
	if err != nil {
		t.Fatal(err)
	}
	err = other.Enable("review", false)
	unlock()
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("active owner lost lock: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMutationGuardOwnerExit$", "--", "crash-guard-owner", m.Root())
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatalf("unexpected test child exit: %v %s", err, output)
	}
	lock := filepath.Join(m.Root(), ".mutation.lock")
	if !interruptedMutation(lock) {
		t.Fatal("missing interrupted lock")
	}
	if err := other.Enable("review", false); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(lock); !os.IsNotExist(err) {
		t.Fatalf("lock after release: %v", err)
	}
	entries, err := m.List()
	if err != nil || len(entries) != 1 || entries[0].Error != "" || entries[0].Entry.Enabled || entries[0].Entry.Digest != initial.Entry.Digest || entries[0].Bundle == nil {
		t.Fatalf("unexpected snapshot after recovery: %+v, %v", entries, err)
	}
}

func TestMutationGuardUnknownDirectory(t *testing.T) {
	m := storeManager(t)
	lock := filepath.Join(m.Root(), ".mutation.lock")
	bad := filepath.Join(lock, guardMarker, "unexpected")
	storeWrite(t, bad, "preserve")
	if err := m.Enable("review", false); !errors.Is(err, ErrBusy) {
		t.Fatalf("unexpected lock accepted: %v", err)
	}
	if got, err := os.ReadFile(bad); err != nil || string(got) != "preserve" {
		t.Fatalf("foreign file changed: %q %v", got, err)
	}
}
