package main

import (
	"os"
	"strings"
	"testing"

	"social-finance/internal/config"
)

func TestNewRecoveryTargetStorageRejectsMissingDedicatedCredentials(t *testing.T) {
	if _, err := newRecoveryTargetStorage(config.Config{
		RecoveryTargetActiveBucket:  "recovery-active-test",
		RecoveryTargetArchiveBucket: "recovery-archive-test",
	}); err == nil {
		t.Fatal("recovery target storage must not fall back to live credentials")
	}
}

func TestNewRecoveryTargetStorageRejectsReusedLiveCredentials(t *testing.T) {
	_, err := newRecoveryTargetStorage(config.Config{
		RustFSAccessKey:             "live-key",
		RustFSSecretKey:             "live-secret",
		RecoveryRustFSEndpoint:      "recovery-rustfs:9000",
		RecoveryRustFSAccessKey:     "live-key",
		RecoveryRustFSSecretKey:     "recovery-secret",
		RecoveryTargetActiveBucket:  "recovery-active-test",
		RecoveryTargetArchiveBucket: "recovery-archive-test",
	})
	if err == nil {
		t.Fatal("recovery object storage must reject reuse of the live access key")
	}
}

func TestRunCLIRestoreRejectsClosedStdin(t *testing.T) {
	stdin, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("create stdin pipe: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close pipe writer: %v", err)
	}
	originalStdin := os.Stdin
	os.Stdin = stdin
	t.Cleanup(func() {
		os.Stdin = originalStdin
		_ = stdin.Close()
	})

	err = runCLIRestore([]string{
		"--restore-backup=backup-code",
		"--recovery-plan-id=plan-id",
		"--recovery-actor-id=actor-id",
		"--confirm-token-stdin",
		"--target-db=social_finance_recovery",
		"--target-active-bucket=recovery-active",
		"--target-archive-bucket=recovery-archive",
	})
	if err == nil || !strings.Contains(err.Error(), "stdin closed") || strings.Contains(err.Error(), "%!w(<nil>)") {
		t.Fatalf("closed stdin must produce a clear error, got %v", err)
	}
}

func TestRunCLIRestoreRejectsDuplicateArgumentsBeforeReadingToken(t *testing.T) {
	err := runCLIRestore([]string{
		"--restore-backup=backup-code",
		"--restore-backup=other-backup",
	})
	if err == nil || !strings.Contains(err.Error(), "duplicate recovery argument") {
		t.Fatalf("duplicate restore arguments must be rejected, got %v", err)
	}
}

func TestRunCLIRestoreRejectsUnknownArgumentsBeforeReadingToken(t *testing.T) {
	err := runCLIRestore([]string{"--backup-worker"})
	if err == nil || !strings.Contains(err.Error(), "unknown recovery argument") {
		t.Fatalf("unknown recovery arguments must be rejected, got %v", err)
	}
}
