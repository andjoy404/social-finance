package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

func TestRustFSIAMProvisionConfigValidate(t *testing.T) {
	base := func() RustFSIAMProvisionConfig {
		return RustFSIAMProvisionConfig{
			Endpoint:        "rustfs:9000",
			UseSSL:          false,
			RootAccessKey:   "root-admin",
			RootSecretKey:   "root-secret-0123456789abcdef",
			APIAccessKey:    "sf-api",
			APISecretKey:    "api-secret-0123456789abcdef",
			BackupAccessKey: "sf-backup",
			BackupSecretKey: "backup-secret-0123456789abcdef",
			ActiveBucket:    "social-finance-payment-proofs",
			ArchiveBucket:   "social-finance-archive",
			BackupBucket:    "social-finance-backups",
		}
	}

	if err := base().Validate(); err != nil {
		t.Fatalf("expected valid config, got error: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*RustFSIAMProvisionConfig)
	}{
		{"missing endpoint", func(c *RustFSIAMProvisionConfig) { c.Endpoint = "" }},
		{"missing root secret", func(c *RustFSIAMProvisionConfig) { c.RootSecretKey = "" }},
		{"missing api key", func(c *RustFSIAMProvisionConfig) { c.APIAccessKey = "" }},
		{"missing backup secret", func(c *RustFSIAMProvisionConfig) { c.BackupSecretKey = "" }},
		{"api reuses root key", func(c *RustFSIAMProvisionConfig) { c.APIAccessKey = c.RootAccessKey }},
		{"api reuses root secret", func(c *RustFSIAMProvisionConfig) { c.APISecretKey = c.RootSecretKey }},
		{"backup reuses root key", func(c *RustFSIAMProvisionConfig) { c.BackupAccessKey = c.RootAccessKey }},
		{"backup reuses root secret", func(c *RustFSIAMProvisionConfig) { c.BackupSecretKey = c.RootSecretKey }},
		{"api equals backup key", func(c *RustFSIAMProvisionConfig) { c.BackupAccessKey = c.APIAccessKey }},
		{"api equals backup secret", func(c *RustFSIAMProvisionConfig) { c.BackupSecretKey = c.APISecretKey }},
		{"duplicate active and archive bucket", func(c *RustFSIAMProvisionConfig) { c.ArchiveBucket = c.ActiveBucket }},
		{"duplicate active and backup bucket", func(c *RustFSIAMProvisionConfig) { c.BackupBucket = c.ActiveBucket }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base()
			tc.mutate(&cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("expected validation error for %s, got nil", tc.name)
			}
			// Ensure no secret value is ever leaked in validation error messages.
			for _, secret := range []string{cfg.RootSecretKey, cfg.APISecretKey, cfg.BackupSecretKey} {
				if secret != "" && strings.Contains(err.Error(), secret) {
					t.Fatalf("validation error leaked secret value: %v", err)
				}
			}
		})
	}
}

func TestBuildAPIPolicyJSON(t *testing.T) {
	raw, err := BuildAPIPolicyJSON("social-finance-payment-proofs", "social-finance-archive")
	if err != nil {
		t.Fatalf("BuildAPIPolicyJSON failed: %v", err)
	}
	var doc iamPolicyDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("invalid policy JSON: %v", err)
	}
	if doc.Version != "2012-10-17" {
		t.Fatalf("unexpected policy version: %s", doc.Version)
	}
	text := string(raw)
	if strings.Contains(text, "social-finance-backups") {
		t.Fatalf("API policy must not reference backup bucket: %s", text)
	}
	if strings.Contains(text, "admin:") || strings.Contains(text, "s3:*") {
		t.Fatalf("API policy must not contain wildcard or admin permissions: %s", text)
	}
	// Archive bucket statement must only allow GetObject (no PutObject/DeleteObject).
	for _, st := range doc.Statement {
		for _, res := range st.Resource {
			if strings.HasPrefix(res, "arn:aws:s3:::social-finance-archive/") {
				for _, act := range st.Action {
					if act != "s3:GetObject" {
						t.Fatalf("API archive object statement must be read-only, found action %s", act)
					}
				}
			}
		}
	}
}

func TestBuildBackupPolicyJSON(t *testing.T) {
	raw, err := BuildBackupPolicyJSON("social-finance-payment-proofs", "social-finance-archive", "social-finance-backups")
	if err != nil {
		t.Fatalf("BuildBackupPolicyJSON failed: %v", err)
	}
	var doc iamPolicyDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("invalid policy JSON: %v", err)
	}
	text := string(raw)
	if strings.Contains(text, "admin:") || strings.Contains(text, "s3:*") {
		t.Fatalf("backup policy must not contain wildcard or admin permissions: %s", text)
	}
	for _, st := range doc.Statement {
		for _, res := range st.Resource {
			if strings.HasPrefix(res, "arn:aws:s3:::social-finance-payment-proofs/") {
				for _, act := range st.Action {
					if act == "s3:PutObject" || act == "s3:DeleteObject" {
						t.Fatalf("backup policy must be strictly read-only on active bucket (found %s)", act)
					}
				}
			}
			if strings.HasPrefix(res, "arn:aws:s3:::social-finance-archive/") {
				for _, act := range st.Action {
					if act == "s3:DeleteObject" {
						t.Fatalf("backup policy must not allow DeleteObject on archive bucket")
					}
				}
			}
		}
	}
}

// TestRustFSIAMProvisioning_Disposable exercises the full Opsi B IAM lifecycle against
// a disposable RustFS container (configured via TEST_RUSTFS_IAM_ENDPOINT).
// Never run this against a persistent/production RustFS instance.
func TestRustFSIAMProvisioning_Disposable(t *testing.T) {
	endpoint := strings.TrimSpace(os.Getenv("TEST_RUSTFS_IAM_ENDPOINT"))
	if endpoint == "" {
		t.Skip("skipping disposable RustFS IAM integration test: set TEST_RUSTFS_IAM_ENDPOINT to run against a disposable RustFS container")
	}
	rootKey := strings.TrimSpace(os.Getenv("TEST_RUSTFS_IAM_ROOT_KEY"))
	if rootKey == "" {
		rootKey = "disposable-root-admin"
	}
	rootSecret := strings.TrimSpace(os.Getenv("TEST_RUSTFS_IAM_ROOT_SECRET"))
	if rootSecret == "" {
		rootSecret = "disposable-root-secret-0123456789"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	cfg := RustFSIAMProvisionConfig{
		Endpoint:        endpoint,
		UseSSL:          false,
		RootAccessKey:   rootKey,
		RootSecretKey:   rootSecret,
		APIAccessKey:    "sf-api",
		APISecretKey:    "disposable-api-secret-v1-0123456789",
		BackupAccessKey: "sf-backup",
		BackupSecretKey: "disposable-backup-secret-v1-0123456789",
		ActiveBucket:    "social-finance-payment-proofs",
		ArchiveBucket:   "social-finance-archive",
		BackupBucket:    "social-finance-backups",
	}

	// 1. Fresh initialization.
	t.Run("1_fresh_init", func(t *testing.T) {
		if err := ProvisionRustFSIAM(ctx, cfg); err != nil {
			t.Fatalf("fresh ProvisionRustFSIAM failed: %v", err)
		}
	})

	// 2. Restart idempotency (no duplicate users or policy errors).
	t.Run("2_restart_idempotency", func(t *testing.T) {
		if err := ProvisionRustFSIAM(ctx, cfg); err != nil {
			t.Fatalf("idempotent re-run ProvisionRustFSIAM failed: %v", err)
		}
		admin, err := newRustFSAdminClient(cfg.Endpoint, cfg.RootAccessKey, cfg.RootSecretKey, cfg.UseSSL)
		if err != nil {
			t.Fatalf("create admin client: %v", err)
		}
		users, err := admin.ListUsers(ctx)
		if err != nil {
			t.Fatalf("ListUsers failed: %v", err)
		}
		if _, ok := users[cfg.APIAccessKey]; !ok {
			t.Fatalf("expected API user %s in ListUsers", cfg.APIAccessKey)
		}
		if _, ok := users[cfg.BackupAccessKey]; !ok {
			t.Fatalf("expected backup user %s in ListUsers", cfg.BackupAccessKey)
		}
		if len(users) != 2 {
			t.Fatalf("expected exactly 2 IAM users (no duplicates), got %d", len(users))
		}
	})

	// 3. Policy update idempotency: degrade sf-api-policy, re-provision, verify restored.
	t.Run("3_policy_update", func(t *testing.T) {
		admin, err := newRustFSAdminClient(cfg.Endpoint, cfg.RootAccessKey, cfg.RootSecretKey, cfg.UseSSL)
		if err != nil {
			t.Fatalf("create admin client: %v", err)
		}
		minimalPolicy := []byte(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:GetBucketLocation"],"Resource":["arn:aws:s3:::social-finance-payment-proofs"]}]}`)
		if err := admin.AddCannedPolicy(ctx, RustFSAPIPolicyName, minimalPolicy); err != nil {
			t.Fatalf("failed to set degraded policy: %v", err)
		}
		if err := ProvisionRustFSIAM(ctx, cfg); err != nil {
			t.Fatalf("re-provision after policy change failed: %v", err)
		}
	})

	// 4. Credential mismatch / rotation sync.
	oldAPISecret := cfg.APISecretKey
	oldBackupSecret := cfg.BackupSecretKey
	t.Run("4_credential_rotation_sync", func(t *testing.T) {
		cfg.APISecretKey = "disposable-api-secret-v2-9876543210"
		cfg.BackupSecretKey = "disposable-backup-secret-v2-9876543210"
		if err := ProvisionRustFSIAM(ctx, cfg); err != nil {
			t.Fatalf("ProvisionRustFSIAM with rotated secrets failed: %v", err)
		}
		// Old API secret must no longer authenticate.
		staleAPI, err := minio.New(cfg.Endpoint, &minio.Options{
			Creds:  credentials.NewStaticV4(cfg.APIAccessKey, oldAPISecret, ""),
			Secure: false,
		})
		if err != nil {
			t.Fatalf("create stale API client: %v", err)
		}
		if _, err := staleAPI.BucketExists(ctx, cfg.ActiveBucket); err == nil {
			t.Fatalf("expected stale API secret to be rejected after rotation")
		}
		// Old backup secret must no longer authenticate.
		staleBackup, err := minio.New(cfg.Endpoint, &minio.Options{
			Creds:  credentials.NewStaticV4(cfg.BackupAccessKey, oldBackupSecret, ""),
			Secure: false,
		})
		if err != nil {
			t.Fatalf("create stale backup client: %v", err)
		}
		if _, err := staleBackup.BucketExists(ctx, cfg.BackupBucket); err == nil {
			t.Fatalf("expected stale backup secret to be rejected after rotation")
		}
	})

	apiClient, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.APIAccessKey, cfg.APISecretKey, ""),
		Secure: false,
	})
	if err != nil {
		t.Fatalf("create API s3 client: %v", err)
	}
	backupClient, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.BackupAccessKey, cfg.BackupSecretKey, ""),
		Secure: false,
	})
	if err != nil {
		t.Fatalf("create backup s3 client: %v", err)
	}

	// 5. API allowed operations + archive read-only enforcement.
	t.Run("5_api_allowed_operations", func(t *testing.T) {
		payload := []byte("active-proof-payload")
		if _, err := apiClient.PutObject(ctx, cfg.ActiveBucket, "test/proof.txt", bytes.NewReader(payload), int64(len(payload)), minio.PutObjectOptions{ContentType: "text/plain"}); err != nil {
			t.Fatalf("API PutObject on active bucket failed: %v", err)
		}
		obj, err := apiClient.GetObject(ctx, cfg.ActiveBucket, "test/proof.txt", minio.GetObjectOptions{})
		if err != nil {
			t.Fatalf("API GetObject on active bucket failed: %v", err)
		}
		got, err := io.ReadAll(obj)
		_ = obj.Close()
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("API GetObject content mismatch: got=%q err=%v", string(got), err)
		}
		if err := apiClient.RemoveObject(ctx, cfg.ActiveBucket, "test/proof.txt", minio.RemoveObjectOptions{}); err != nil {
			t.Fatalf("API DeleteObject on active bucket failed: %v", err)
		}

		// Seed an archived object via backup user so API can verify read-only archive access.
		archPayload := []byte("archived-proof-payload")
		if _, err := backupClient.PutObject(ctx, cfg.ArchiveBucket, "archive/proof.txt", bytes.NewReader(archPayload), int64(len(archPayload)), minio.PutObjectOptions{ContentType: "text/plain"}); err != nil {
			t.Fatalf("backup PutObject on archive bucket failed: %v", err)
		}
		archObj, err := apiClient.GetObject(ctx, cfg.ArchiveBucket, "archive/proof.txt", minio.GetObjectOptions{})
		if err != nil {
			t.Fatalf("API GetObject on archive bucket failed: %v", err)
		}
		archGot, err := io.ReadAll(archObj)
		_ = archObj.Close()
		if err != nil || !bytes.Equal(archGot, archPayload) {
			t.Fatalf("API GetObject archive content mismatch: got=%q err=%v", string(archGot), err)
		}
		// API must NOT be able to write to archive bucket.
		if _, err := apiClient.PutObject(ctx, cfg.ArchiveBucket, "archive/illegal-api-write.txt", bytes.NewReader(payload), int64(len(payload)), minio.PutObjectOptions{}); err == nil {
			t.Fatalf("SECURITY VIOLATION: API user wrote to archive bucket")
		}
	})

	// 6. Backup allowed operations + strict active read-only (no PutObject, no DeleteObject) + archive no-delete enforcement.
	t.Run("6_backup_allowed_operations", func(t *testing.T) {
		// Seed active object via API; verify backup can READ, but CANNOT PutObject or DeleteObject on active bucket.
		srcPayload := []byte("active-to-archive-payload")
		if _, err := apiClient.PutObject(ctx, cfg.ActiveBucket, "source/item.txt", bytes.NewReader(srcPayload), int64(len(srcPayload)), minio.PutObjectOptions{}); err != nil {
			t.Fatalf("seed active object failed: %v", err)
		}
		obj, err := backupClient.GetObject(ctx, cfg.ActiveBucket, "source/item.txt", minio.GetObjectOptions{})
		if err != nil {
			t.Fatalf("backup GetObject on active bucket failed: %v", err)
		}
		got, err := io.ReadAll(obj)
		_ = obj.Close()
		if err != nil || !bytes.Equal(got, srcPayload) {
			t.Fatalf("backup GetObject active mismatch: got=%q err=%v", string(got), err)
		}
		if err := backupClient.RemoveObject(ctx, cfg.ActiveBucket, "source/item.txt", minio.RemoveObjectOptions{}); err == nil {
			t.Fatalf("SECURITY VIOLATION: backup user deleted from active bucket (must be strictly read-only)")
		}
		if _, err := backupClient.PutObject(ctx, cfg.ActiveBucket, "source/illegal-backup-write.txt", bytes.NewReader(srcPayload), int64(len(srcPayload)), minio.PutObjectOptions{}); err == nil {
			t.Fatalf("SECURITY VIOLATION: backup user wrote to active bucket")
		}
		// Backup CAN stage read-only explorer objects in archive bucket; API CAN read them; backup CANNOT delete from archive bucket.
		explorerPayload := []byte("historical-explorer-sample")
		if _, err := backupClient.PutObject(ctx, cfg.ArchiveBucket, "explorer/tenant/test/sample.txt", bytes.NewReader(explorerPayload), int64(len(explorerPayload)), minio.PutObjectOptions{ContentType: "text/plain"}); err != nil {
			t.Fatalf("backup PutObject on archive explorer prefix failed: %v", err)
		}
		expObj, err := apiClient.GetObject(ctx, cfg.ArchiveBucket, "explorer/tenant/test/sample.txt", minio.GetObjectOptions{})
		if err != nil {
			t.Fatalf("API GetObject on archive explorer prefix failed: %v", err)
		}
		expGot, err := io.ReadAll(expObj)
		_ = expObj.Close()
		if err != nil || !bytes.Equal(expGot, explorerPayload) {
			t.Fatalf("API GetObject archive explorer mismatch: got=%q err=%v", string(expGot), err)
		}
		// Backup must NOT be able to delete from archive bucket.
		if err := backupClient.RemoveObject(ctx, cfg.ArchiveBucket, "archive/proof.txt", minio.RemoveObjectOptions{}); err == nil {
			t.Fatalf("SECURITY VIOLATION: backup user deleted from archive bucket")
		}
		// Clean up active seed via API (which owns active bucket RW).
		_ = apiClient.RemoveObject(ctx, cfg.ActiveBucket, "source/item.txt", minio.RemoveObjectOptions{})
		// Backup full RW + orphan cleanup on backup bucket.
		bkpPayload := []byte("backup-archive-bundle")
		if _, err := backupClient.PutObject(ctx, cfg.BackupBucket, "backups/run1/bundle.tar.gz", bytes.NewReader(bkpPayload), int64(len(bkpPayload)), minio.PutObjectOptions{}); err != nil {
			t.Fatalf("backup PutObject on backup bucket failed: %v", err)
		}
		bkpObj, err := backupClient.GetObject(ctx, cfg.BackupBucket, "backups/run1/bundle.tar.gz", minio.GetObjectOptions{})
		if err != nil {
			t.Fatalf("backup GetObject on backup bucket failed: %v", err)
		}
		bkpGot, err := io.ReadAll(bkpObj)
		_ = bkpObj.Close()
		if err != nil || !bytes.Equal(bkpGot, bkpPayload) {
			t.Fatalf("backup GetObject mismatch: got=%q err=%v", string(bkpGot), err)
		}
		if err := backupClient.RemoveObject(ctx, cfg.BackupBucket, "backups/run1/bundle.tar.gz", minio.RemoveObjectOptions{}); err != nil {
			t.Fatalf("backup DeleteObject on backup bucket failed: %v", err)
		}
	})

	// 7. Cross-access blocked (API denied backup bucket; neither API nor Backup has admin access).
	t.Run("7_cross_access_blocked", func(t *testing.T) {
		payload := []byte("illegal-api-backup-write")
		if _, err := apiClient.PutObject(ctx, cfg.BackupBucket, "illegal.txt", bytes.NewReader(payload), int64(len(payload)), minio.PutObjectOptions{}); err == nil {
			t.Fatalf("SECURITY VIOLATION: API user wrote to backup bucket")
		}
		if _, err := apiClient.StatObject(ctx, cfg.BackupBucket, "illegal.txt", minio.StatObjectOptions{}); err == nil {
			t.Fatalf("SECURITY VIOLATION: API user stat'd backup bucket")
		}
		if err := VerifyRustFSProvisionedAccess(ctx, cfg); err != nil {
			t.Fatalf("VerifyRustFSProvisionedAccess failed: %v", err)
		}
	})

	// 8. Provisioning failure returns error (wrong root credentials).
	t.Run("8_provisioning_failure_returns_error", func(t *testing.T) {
		badCfg := cfg
		badCfg.RootSecretKey = "wrong-root-secret-0123456789"
		shortCtx, shortCancel := context.WithTimeout(ctx, 4*time.Second)
		defer shortCancel()
		if err := ProvisionRustFSIAM(shortCtx, badCfg); err == nil {
			t.Fatalf("expected ProvisionRustFSIAM to fail with wrong root credentials")
		}
	})
}
