package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config holds all application configuration loaded from environment variables.
type Config struct {
	AppEnv                      string
	HTTPPort                    int
	DBHost                      string
	DBPort                      string
	DBName                      string
	DBUser                      string
	DBPassword                  string
	DBSSLMode                   string
	JWTSecret                   string
	JWTExpiry                   int
	RefreshExpiry               int
	LogLevel                    string
	RustFSEndpoint              string
	RustFSAccessKey             string
	RustFSSecretKey             string
	RustFSBucket                string
	RustFSArchiveBucket         string
	RustFSBackupBucket          string
	RustFSUseSSL                bool
	BackupSigningKey            string
	RecoveryTargetDBName        string
	RecoveryTargetActiveBucket  string
	RecoveryTargetArchiveBucket string
	RecoveryDBHost              string
	RecoveryDBPort              string
	RecoveryDBUser              string
	RecoveryDBPassword          string
	RecoveryDBSSLMode           string
	RecoveryRustFSEndpoint      string
	RecoveryRustFSAccessKey     string
	RecoveryRustFSSecretKey     string
	RecoveryRustFSUseSSL        bool
	AppVersion                  string
	BackupTempDir               string
	FCMCredentialsPath          string
	FCMProjectID                string
}

// Load reads required configuration from environment variables and returns
// a Config populated with validated values. It returns a configuration error
// if any required variable is missing, or if an explicitly-supplied value
// cannot be parsed.
func Load() (Config, error) {
	cfg := Config{
		AppEnv:                      get("APP_ENV", "development"),
		DBHost:                      getOrPanic("DB_HOST"),
		DBPort:                      getOrDie("DB_PORT", "5432"),
		DBName:                      getOrDie("DB_NAME", "social_finance"),
		DBUser:                      getOrDie("DB_USER", "social_finance"),
		DBPassword:                  getOrDie("DB_PASSWORD", "social_finance_dev_password"),
		DBSSLMode:                   getOrDie("DB_SSLMODE", "prefer"),
		JWTSecret:                   getOrDie("JWT_SECRET", "dev-secret-min-32-chars-required"),
		JWTExpiry:                   getint("JWT_EXPIRY", 900),
		RefreshExpiry:               getint("REFRESH_EXPIRY", 604800),
		LogLevel:                    get("LOG_LEVEL", "info"),
		RustFSEndpoint:              get("RUSTFS_ENDPOINT", "rustfs:9000"),
		RustFSAccessKey:             get("RUSTFS_ACCESS_KEY", get("RUSTFS_ROOT_USER", "rustfsadmin")),
		RustFSSecretKey:             get("RUSTFS_SECRET_KEY", get("RUSTFS_ROOT_PASSWORD", "rustfsadmin123")),
		RustFSBucket:                get("RUSTFS_BUCKET", "social-finance-payment-proofs"),
		RustFSArchiveBucket:         get("RUSTFS_ARCHIVE_BUCKET", "social-finance-archive"),
		RustFSBackupBucket:          get("RUSTFS_BACKUP_BUCKET", "social-finance-backups"),
		RustFSUseSSL:                get("RUSTFS_USE_SSL", "false") == "true",
		BackupSigningKey:            get("BACKUP_SIGNING_KEY", ""),
		RecoveryTargetDBName:        get("RECOVERY_TARGET_DB_NAME", ""),
		RecoveryTargetActiveBucket:  get("RECOVERY_TARGET_ACTIVE_BUCKET", ""),
		RecoveryTargetArchiveBucket: get("RECOVERY_TARGET_ARCHIVE_BUCKET", ""),
		RecoveryDBHost:              get("RECOVERY_DB_HOST", ""),
		RecoveryDBPort:              get("RECOVERY_DB_PORT", ""),
		RecoveryDBUser:              get("RECOVERY_DB_USER", ""),
		RecoveryDBPassword:          get("RECOVERY_DB_PASSWORD", ""),
		RecoveryDBSSLMode:           get("RECOVERY_DB_SSLMODE", ""),
		RecoveryRustFSEndpoint:      get("RECOVERY_RUSTFS_ENDPOINT", ""),
		RecoveryRustFSAccessKey:     get("RECOVERY_RUSTFS_ACCESS_KEY", ""),
		RecoveryRustFSSecretKey:     get("RECOVERY_RUSTFS_SECRET_KEY", ""),
		RecoveryRustFSUseSSL:        get("RECOVERY_RUSTFS_USE_SSL", "false") == "true",
		AppVersion:                  get("APP_VERSION", "urena-dev"),
		BackupTempDir:               get("BACKUP_TEMP_DIR", "/tmp/sf-backup"),
		FCMCredentialsPath:          get("FCM_CREDENTIALS_FILE", get("FCM_CREDENTIALS", "")),
		FCMProjectID:                get("FCM_PROJECT_ID", "social-finance-andjoy"),
	}

	port, err := getPort("HTTP_PORT", 8080)
	if err != nil {
		return Config{}, err
	}
	cfg.HTTPPort = port

	if cfg.AppEnv == "production" {
		if cfg.DBUser == "social_finance" || cfg.DBPassword == "social_finance_dev_password" ||
			cfg.RustFSAccessKey == "rustfsadmin" || cfg.RustFSSecretKey == "rustfsadmin123" {
			return Config{}, fmt.Errorf("config: production requires explicit non-development database and RustFS credentials")
		}
		if len(strings.TrimSpace(cfg.JWTSecret)) < 32 || cfg.JWTSecret == "dev-secret-min-32-chars-required" {
			return Config{}, fmt.Errorf("config: production requires a strong JWT_SECRET (minimum 32 characters, non-default)")
		}
		if len(strings.TrimSpace(cfg.BackupSigningKey)) < 32 {
			return Config{}, fmt.Errorf("config: production requires an explicit BACKUP_SIGNING_KEY (minimum 32 characters)")
		}
		if strings.TrimSpace(cfg.BackupSigningKey) == strings.TrimSpace(cfg.JWTSecret) {
			return Config{}, fmt.Errorf("config: BACKUP_SIGNING_KEY must be independent from JWT_SECRET")
		}
		if cfg.RecoveryDBHost == "" || cfg.RecoveryDBPort == "" || cfg.RecoveryDBUser == "" ||
			cfg.RecoveryDBPassword == "" || cfg.RecoveryDBSSLMode == "" ||
			cfg.RecoveryRustFSEndpoint == "" || cfg.RecoveryRustFSAccessKey == "" ||
			cfg.RecoveryRustFSSecretKey == "" || cfg.RecoveryTargetDBName == "" ||
			cfg.RecoveryTargetActiveBucket == "" || cfg.RecoveryTargetArchiveBucket == "" {
			return Config{}, fmt.Errorf("config: production requires dedicated recovery database, RustFS, and target configuration")
		}
		if cfg.RecoveryDBUser == cfg.DBUser || cfg.RecoveryDBPassword == cfg.DBPassword ||
			cfg.RecoveryRustFSAccessKey == cfg.RustFSAccessKey || cfg.RecoveryRustFSSecretKey == cfg.RustFSSecretKey {
			return Config{}, fmt.Errorf("config: recovery credentials must be distinct from live credentials")
		}
	}

	return cfg, nil
}

// get returns the value of the environment variable named by key or the
// default value if the variable is not set.
func get(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

// getOrDie returns the environment variable or the default value.
func getOrDie(key, fallback string) string {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback
	}
	return v
}

// getint parses an integer from the environment variable.
// If the key is absent or blank, return the fallback.
func getint(key string, fallback int) int {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return i
}

// getPort parses an integer from the environment variable.
// If the key is absent or blank, return the fallback.
// If the key is present but invalid, return a configuration error.
func getPort(key string, fallback int) (int, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback, nil
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("config: %q must be a valid integer, got %q", key, v)
	}
	return i, nil
}

// getOrPanic returns the environment variable value or calls os.Exit(1)
// with a diagnostic message if the variable is missing.
func getOrPanic(key string) string {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		fmt.Fprintf(os.Stderr, "fatal: required environment variable %q is not set\n", key)
		os.Exit(1)
	}
	return v
}
