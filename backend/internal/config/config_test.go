package config_test

import (
	"os"
	"testing"

	"social-finance/internal/config"
)

func TestLoadUsesDefaultsWhenEnvIsMissing(t *testing.T) {
	os.Setenv("DB_HOST", "postgres")
	defer os.Unsetenv("DB_HOST")
	os.Unsetenv("HTTP_PORT")
	os.Unsetenv("DB_PORT")
	os.Unsetenv("DB_NAME")
	os.Unsetenv("DB_USER")
	os.Unsetenv("DB_PASSWORD")
	os.Unsetenv("DB_SSLMODE")
	os.Unsetenv("APP_ENV")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.AppEnv != "development" {
		t.Errorf("AppEnv = %q; want development", cfg.AppEnv)
	}
	if cfg.HTTPPort != 8080 {
		t.Errorf("HTTPPort = %d; want 8080", cfg.HTTPPort)
	}
	if cfg.DBPort != "5432" {
		t.Errorf("DBPort = %q; want 5432", cfg.DBPort)
	}
	if cfg.DBName != "social_finance" {
		t.Errorf("DBName = %q; want social_finance", cfg.DBName)
	}
	if cfg.DBSSLMode != "prefer" {
		t.Errorf("DBSSLMode = %q; want prefer", cfg.DBSSLMode)
	}
}

func TestLoadReadsEnvValues(t *testing.T) {
	setenv(t, "DB_HOST", "postgres")
	setenv(t, "HTTP_PORT", "9090")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.DBHost != "postgres" {
		t.Errorf("DBHost = %q; want postgres", cfg.DBHost)
	}
	if cfg.HTTPPort != 9090 {
		t.Errorf("HTTPPort = %d; want 9090", cfg.HTTPPort)
	}
}

func TestLoadSetsAppEnv(t *testing.T) {
	t.Setenv("DB_HOST", "postgres")
	t.Setenv("APP_ENV", "production")
	t.Setenv("DB_USER", "live-db-user")
	t.Setenv("DB_PASSWORD", "live-db-password")
	t.Setenv("JWT_SECRET", "prod-jwt-secret-0123456789abcdef0123456789")
	t.Setenv("BACKUP_SIGNING_KEY", "prod-backup-signing-key-fedcba987654321000")
	t.Setenv("RUSTFS_ACCESS_KEY", "live-rustfs-key")
	t.Setenv("RUSTFS_SECRET_KEY", "live-rustfs-secret")
	t.Setenv("RECOVERY_DB_HOST", "recovery-postgres")
	t.Setenv("RECOVERY_DB_PORT", "5432")
	t.Setenv("RECOVERY_DB_USER", "recovery-db-user")
	t.Setenv("RECOVERY_DB_PASSWORD", "recovery-db-password")
	t.Setenv("RECOVERY_DB_SSLMODE", "prefer")
	t.Setenv("RECOVERY_RUSTFS_ENDPOINT", "recovery-rustfs:9000")
	t.Setenv("RECOVERY_RUSTFS_ACCESS_KEY", "recovery-rustfs-key")
	t.Setenv("RECOVERY_RUSTFS_SECRET_KEY", "recovery-rustfs-secret")
	t.Setenv("RECOVERY_TARGET_DB_NAME", "recovery_database")
	t.Setenv("RECOVERY_TARGET_ACTIVE_BUCKET", "recovery-active")
	t.Setenv("RECOVERY_TARGET_ARCHIVE_BUCKET", "recovery-archive")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.AppEnv != "production" {
		t.Errorf("AppEnv = %q; want production", cfg.AppEnv)
	}
}

func TestLoadProductionRejectsMissingOrSharedRecoveryCredentials(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("DB_HOST", "postgres")
	t.Setenv("DB_USER", "live-db-user")
	t.Setenv("DB_PASSWORD", "live-db-password")
	t.Setenv("RUSTFS_ACCESS_KEY", "live-rustfs-key")
	t.Setenv("RUSTFS_SECRET_KEY", "live-rustfs-secret")
	t.Setenv("RECOVERY_DB_HOST", "")
	if _, err := config.Load(); err == nil {
		t.Fatal("production config must reject missing dedicated recovery credentials")
	}

	t.Setenv("RECOVERY_DB_HOST", "recovery-postgres")
	t.Setenv("RECOVERY_DB_PORT", "5432")
	t.Setenv("RECOVERY_DB_USER", "recovery-db-user")
	t.Setenv("RECOVERY_DB_PASSWORD", "live-db-password")
	t.Setenv("RECOVERY_DB_SSLMODE", "prefer")
	t.Setenv("RECOVERY_RUSTFS_ENDPOINT", "recovery-rustfs:9000")
	t.Setenv("RECOVERY_RUSTFS_ACCESS_KEY", "recovery-rustfs-key")
	t.Setenv("RECOVERY_RUSTFS_SECRET_KEY", "recovery-rustfs-secret")
	t.Setenv("RECOVERY_TARGET_DB_NAME", "recovery_database")
	t.Setenv("RECOVERY_TARGET_ACTIVE_BUCKET", "recovery-active")
	t.Setenv("RECOVERY_TARGET_ARCHIVE_BUCKET", "recovery-archive")
	if _, err := config.Load(); err == nil {
		t.Fatal("production config must reject a recovery database password reused from live")
	}
}

func TestLoadProductionRejectsWeakOrSharedSigningKey(t *testing.T) {
	setValidProd := func() {
		t.Setenv("APP_ENV", "production")
		t.Setenv("DB_HOST", "postgres")
		t.Setenv("DB_USER", "live-db-user")
		t.Setenv("DB_PASSWORD", "live-db-password")
		t.Setenv("JWT_SECRET", "prod-jwt-secret-0123456789abcdef0123456789")
		t.Setenv("BACKUP_SIGNING_KEY", "prod-backup-signing-key-fedcba987654321000")
		t.Setenv("RUSTFS_ACCESS_KEY", "live-rustfs-key")
		t.Setenv("RUSTFS_SECRET_KEY", "live-rustfs-secret")
		t.Setenv("RECOVERY_DB_HOST", "recovery-postgres")
		t.Setenv("RECOVERY_DB_PORT", "5432")
		t.Setenv("RECOVERY_DB_USER", "recovery-db-user")
		t.Setenv("RECOVERY_DB_PASSWORD", "recovery-db-password")
		t.Setenv("RECOVERY_DB_SSLMODE", "prefer")
		t.Setenv("RECOVERY_RUSTFS_ENDPOINT", "recovery-rustfs:9000")
		t.Setenv("RECOVERY_RUSTFS_ACCESS_KEY", "recovery-rustfs-key")
		t.Setenv("RECOVERY_RUSTFS_SECRET_KEY", "recovery-rustfs-secret")
		t.Setenv("RECOVERY_TARGET_DB_NAME", "recovery_database")
		t.Setenv("RECOVERY_TARGET_ACTIVE_BUCKET", "recovery-active")
		t.Setenv("RECOVERY_TARGET_ARCHIVE_BUCKET", "recovery-archive")
	}

	setValidProd()
	t.Setenv("BACKUP_SIGNING_KEY", "")
	if _, err := config.Load(); err == nil {
		t.Fatal("production config must reject empty BACKUP_SIGNING_KEY")
	}

	setValidProd()
	t.Setenv("BACKUP_SIGNING_KEY", "too-short")
	if _, err := config.Load(); err == nil {
		t.Fatal("production config must reject BACKUP_SIGNING_KEY shorter than 32 chars")
	}

	setValidProd()
	t.Setenv("BACKUP_SIGNING_KEY", "prod-jwt-secret-0123456789abcdef0123456789")
	if _, err := config.Load(); err == nil {
		t.Fatal("production config must reject BACKUP_SIGNING_KEY equal to JWT_SECRET")
	}
}

func TestLoadInvalidPortReturnsError(t *testing.T) {
	setenv(t, "DB_HOST", "postgres")
	setenv(t, "HTTP_PORT", "not-a-number")

	_, err := config.Load()

	if err == nil {
		t.Fatal("expected error for invalid HTTP_PORT; got nil")
	}
}

func TestLoadValidPortOverridden(t *testing.T) {
	setenv(t, "DB_HOST", "postgres")
	setenv(t, "HTTP_PORT", "4444")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.HTTPPort != 4444 {
		t.Errorf("HTTPPort = %d; want 4444", cfg.HTTPPort)
	}
}

func TestLoadFCMConfig(t *testing.T) {
	setenv(t, "DB_HOST", "postgres")
	setenv(t, "FCM_CREDENTIALS_FILE", "/path/to/creds.json")
	setenv(t, "FCM_PROJECT_ID", "test-project-123")
	defer os.Unsetenv("FCM_CREDENTIALS_FILE")
	defer os.Unsetenv("FCM_PROJECT_ID")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.FCMCredentialsPath != "/path/to/creds.json" {
		t.Errorf("FCMCredentialsPath = %q; want /path/to/creds.json", cfg.FCMCredentialsPath)
	}
	if cfg.FCMProjectID != "test-project-123" {
		t.Errorf("FCMProjectID = %q; want test-project-123", cfg.FCMProjectID)
	}
}

func setenv(t *testing.T, key, val string) {

	t.Helper()
	if err := os.Setenv(key, val); err != nil {
		t.Fatalf("failed to set %s: %v", key, err)
	}
}

func TestBackupSigningKeyDoesNotDefaultToJWTSecret(t *testing.T) {
	t.Setenv("DB_HOST", "postgres")
	t.Setenv("JWT_SECRET", "test-jwt-secret-that-is-long-enough")
	t.Setenv("BACKUP_SIGNING_KEY", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.BackupSigningKey != "" {
		t.Fatalf("BackupSigningKey unexpectedly inherited JWT_SECRET: %q", cfg.BackupSigningKey)
	}
}

func TestLoadReadsDedicatedRecoveryTargetNames(t *testing.T) {
	t.Setenv("DB_HOST", "postgres")
	t.Setenv("RECOVERY_TARGET_DB_NAME", "social_finance_recovery")
	t.Setenv("RECOVERY_TARGET_ACTIVE_BUCKET", "social-finance-recovery-active")
	t.Setenv("RECOVERY_TARGET_ARCHIVE_BUCKET", "social-finance-recovery-archive")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.RecoveryTargetDBName != "social_finance_recovery" ||
		cfg.RecoveryTargetActiveBucket != "social-finance-recovery-active" ||
		cfg.RecoveryTargetArchiveBucket != "social-finance-recovery-archive" {
		t.Fatalf("dedicated recovery target configuration was not loaded: %+v", cfg)
	}
}
