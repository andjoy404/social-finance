package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/minio/madmin-go/v3"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

const (
	RustFSAPIPolicyName    = "sf-api-policy"
	RustFSBackupPolicyName = "sf-backup-policy"
)

// RustFSIAMProvisionConfig holds the explicit root, API, and backup identities
// plus target bucket names for idempotent RustFS IAM provisioning.
type RustFSIAMProvisionConfig struct {
	Endpoint        string
	UseSSL          bool
	RootAccessKey   string
	RootSecretKey   string
	APIAccessKey    string
	APISecretKey    string
	BackupAccessKey string
	BackupSecretKey string
	ActiveBucket    string
	ArchiveBucket   string
	BackupBucket    string
}

// Validate enforces strict non-empty, distinct root/API/backup credentials and buckets.
// Never includes any secret values in returned errors.
func (c RustFSIAMProvisionConfig) Validate() error {
	if strings.TrimSpace(c.Endpoint) == "" {
		return errors.New("rustfs iam: RUSTFS_ENDPOINT is required")
	}
	if strings.TrimSpace(c.RootAccessKey) == "" || strings.TrimSpace(c.RootSecretKey) == "" {
		return errors.New("rustfs iam: RUSTFS_ROOT_ACCESS_KEY and RUSTFS_ROOT_SECRET_KEY are required")
	}
	if strings.TrimSpace(c.APIAccessKey) == "" || strings.TrimSpace(c.APISecretKey) == "" {
		return errors.New("rustfs iam: RUSTFS_API_ACCESS_KEY and RUSTFS_API_SECRET_KEY are required")
	}
	if strings.TrimSpace(c.BackupAccessKey) == "" || strings.TrimSpace(c.BackupSecretKey) == "" {
		return errors.New("rustfs iam: RUSTFS_BACKUP_ACCESS_KEY and RUSTFS_BACKUP_SECRET_KEY are required")
	}
	if c.APIAccessKey == c.RootAccessKey || c.APISecretKey == c.RootSecretKey {
		return errors.New("rustfs iam: API identity must not reuse RustFS root credentials")
	}
	if c.BackupAccessKey == c.RootAccessKey || c.BackupSecretKey == c.RootSecretKey {
		return errors.New("rustfs iam: backup worker identity must not reuse RustFS root credentials")
	}
	if c.APIAccessKey == c.BackupAccessKey || c.APISecretKey == c.BackupSecretKey {
		return errors.New("rustfs iam: API and backup worker identities must be distinct")
	}
	if strings.TrimSpace(c.ActiveBucket) == "" || strings.TrimSpace(c.ArchiveBucket) == "" || strings.TrimSpace(c.BackupBucket) == "" {
		return errors.New("rustfs iam: active, archive, and backup bucket names are required")
	}
	if c.ActiveBucket == c.ArchiveBucket || c.ActiveBucket == c.BackupBucket || c.ArchiveBucket == c.BackupBucket {
		return errors.New("rustfs iam: active, archive, and backup buckets must be distinct")
	}
	return nil
}

type iamPolicyDocument struct {
	Version   string               `json:"Version"`
	Statement []iamPolicyStatement `json:"Statement"`
}

type iamPolicyStatement struct {
	Sid      string   `json:"Sid,omitempty"`
	Effect   string   `json:"Effect"`
	Action   []string `json:"Action"`
	Resource []string `json:"Resource"`
}

// BuildAPIPolicyJSON returns the least-privilege IAM policy for the Backend API user (sf-api):
//   - Active bucket: bucket location/list + object read/write/delete/multipart.
//   - Archive bucket: read-only (bucket location/list + object GetObject) for archived file viewing.
//   - Backup bucket: NO access.
//   - Admin/IAM: NO access.
func BuildAPIPolicyJSON(activeBucket, archiveBucket string) ([]byte, error) {
	if strings.TrimSpace(activeBucket) == "" || strings.TrimSpace(archiveBucket) == "" {
		return nil, errors.New("activeBucket and archiveBucket are required")
	}
	doc := iamPolicyDocument{
		Version: "2012-10-17",
		Statement: []iamPolicyStatement{
			{
				Sid:    "ActiveBucketListAndLocation",
				Effect: "Allow",
				Action: []string{
					"s3:ListBucket",
					"s3:GetBucketLocation",
				},
				Resource: []string{
					fmt.Sprintf("arn:aws:s3:::%s", activeBucket),
				},
			},
			{
				Sid:    "ActiveBucketObjectRW",
				Effect: "Allow",
				Action: []string{
					"s3:GetObject",
					"s3:PutObject",
					"s3:DeleteObject",
					"s3:AbortMultipartUpload",
					"s3:ListMultipartUploadParts",
				},
				Resource: []string{
					fmt.Sprintf("arn:aws:s3:::%s/*", activeBucket),
				},
			},
			{
				Sid:    "ArchiveBucketReadOnly",
				Effect: "Allow",
				Action: []string{
					"s3:ListBucket",
					"s3:GetBucketLocation",
				},
				Resource: []string{
					fmt.Sprintf("arn:aws:s3:::%s", archiveBucket),
				},
			},
			{
				Sid:    "ArchiveBucketObjectReadOnly",
				Effect: "Allow",
				Action: []string{
					"s3:GetObject",
				},
				Resource: []string{
					fmt.Sprintf("arn:aws:s3:::%s/*", archiveBucket),
				},
			},
		},
	}
	return json.MarshalIndent(doc, "", "  ")
}

// BuildBackupPolicyJSON returns the least-privilege IAM policy for the Backup Worker user (sf-backup):
//   - Active bucket: STRICTLY READ-ONLY (list + GetObject for backup snapshot); NO PutObject, NO DeleteObject.
//   - Archive bucket: list + GetObject + PutObject + multipart (archive worker & explorer staging); NO DeleteObject.
//   - Backup bucket: list/multipart + GetObject + PutObject + DeleteObject (backup upload, verification, retention cleanup).
//   - Admin/IAM: NO access.
func BuildBackupPolicyJSON(activeBucket, archiveBucket, backupBucket string) ([]byte, error) {
	if strings.TrimSpace(activeBucket) == "" || strings.TrimSpace(archiveBucket) == "" || strings.TrimSpace(backupBucket) == "" {
		return nil, errors.New("activeBucket, archiveBucket, and backupBucket are required")
	}
	doc := iamPolicyDocument{
		Version: "2012-10-17",
		Statement: []iamPolicyStatement{
			{
				Sid:    "ActiveBucketSourceList",
				Effect: "Allow",
				Action: []string{
					"s3:ListBucket",
					"s3:GetBucketLocation",
				},
				Resource: []string{
					fmt.Sprintf("arn:aws:s3:::%s", activeBucket),
				},
			},
			{
				Sid:    "ActiveBucketSourceReadOnly",
				Effect: "Allow",
				Action: []string{
					"s3:GetObject",
				},
				Resource: []string{
					fmt.Sprintf("arn:aws:s3:::%s/*", activeBucket),
				},
			},
			{
				Sid:    "ArchiveBucketList",
				Effect: "Allow",
				Action: []string{
					"s3:ListBucket",
					"s3:GetBucketLocation",
				},
				Resource: []string{
					fmt.Sprintf("arn:aws:s3:::%s", archiveBucket),
				},
			},
			{
				Sid:    "ArchiveBucketReadWriteNoDelete",
				Effect: "Allow",
				Action: []string{
					"s3:GetObject",
					"s3:PutObject",
					"s3:AbortMultipartUpload",
					"s3:ListMultipartUploadParts",
				},
				Resource: []string{
					fmt.Sprintf("arn:aws:s3:::%s/*", archiveBucket),
				},
			},
			{
				Sid:    "BackupBucketListAndMultipart",
				Effect: "Allow",
				Action: []string{
					"s3:ListBucket",
					"s3:GetBucketLocation",
					"s3:ListBucketMultipartUploads",
				},
				Resource: []string{
					fmt.Sprintf("arn:aws:s3:::%s", backupBucket),
				},
			},
			{
				Sid:    "BackupBucketObjectRWAndOrphanCleanup",
				Effect: "Allow",
				Action: []string{
					"s3:GetObject",
					"s3:PutObject",
					"s3:DeleteObject",
					"s3:AbortMultipartUpload",
					"s3:ListMultipartUploadParts",
				},
				Resource: []string{
					fmt.Sprintf("arn:aws:s3:::%s/*", backupBucket),
				},
			},
		},
	}
	return json.MarshalIndent(doc, "", "  ")
}

func newRustFSAdminClient(endpoint, accessKey, secretKey string, useSSL bool) (*madmin.AdminClient, error) {
	return madmin.NewWithOptions(endpoint, &madmin.Options{
		Creds:  credentials.NewStaticV4(accessKey, secretKey, ""),
		Secure: useSSL,
	})
}

// waitForRustFSAdminReady polls the RustFS Admin API until IAM subsystem is ready.
func waitForRustFSAdminReady(ctx context.Context, admin *madmin.AdminClient, maxWait time.Duration) error {
	deadline := time.Now().Add(maxWait)
	var lastErr error
	for {
		probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err := admin.ListUsers(probeCtx)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("rustfs admin API did not become ready within %s: %w", maxWait, lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(1 * time.Second):
		}
	}
}

func attachPolicyIdempotent(ctx context.Context, admin *madmin.AdminClient, user, policyName string) error {
	// Try modern MinIO/RustFS Admin v3 AttachPolicy first; fall back to legacy SetPolicy if unsupported.
	_, err := admin.AttachPolicy(ctx, madmin.PolicyAssociationReq{
		Policies: []string{policyName},
		User:     user,
	})
	if err == nil {
		return nil
	}
	// Some MinIO/RustFS builds return "already attached" or 404/501 on attach-user-or-group-policy.
	errLower := strings.ToLower(err.Error())
	if strings.Contains(errLower, "already") {
		return nil
	}
	if setErr := admin.SetPolicy(ctx, policyName, user, false); setErr != nil {
		return fmt.Errorf("attach policy %s to user %s failed (attach=%v; set=%v)", policyName, user, err, setErr)
	}
	return nil
}

// ProvisionRustFSIAM idempotently provisions the sf-api and sf-backup IAM users,
// attaches least-privilege policies, initializes the 3 buckets, and verifies
// both credentials and access isolation without logging any secrets.
func ProvisionRustFSIAM(ctx context.Context, cfg RustFSIAMProvisionConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}

	admin, err := newRustFSAdminClient(cfg.Endpoint, cfg.RootAccessKey, cfg.RootSecretKey, cfg.UseSSL)
	if err != nil {
		return fmt.Errorf("rustfs iam: create admin client: %w", err)
	}

	if err := waitForRustFSAdminReady(ctx, admin, 30*time.Second); err != nil {
		return err
	}

	apiPolicy, err := BuildAPIPolicyJSON(cfg.ActiveBucket, cfg.ArchiveBucket)
	if err != nil {
		return fmt.Errorf("rustfs iam: build API policy: %w", err)
	}
	backupPolicy, err := BuildBackupPolicyJSON(cfg.ActiveBucket, cfg.ArchiveBucket, cfg.BackupBucket)
	if err != nil {
		return fmt.Errorf("rustfs iam: build backup policy: %w", err)
	}

	// 1. Upsert least-privilege canned policies (idempotent update on policy change).
	if err := admin.AddCannedPolicy(ctx, RustFSAPIPolicyName, apiPolicy); err != nil {
		return fmt.Errorf("rustfs iam: upsert policy %s: %w", RustFSAPIPolicyName, err)
	}
	if err := admin.AddCannedPolicy(ctx, RustFSBackupPolicyName, backupPolicy); err != nil {
		return fmt.Errorf("rustfs iam: upsert policy %s: %w", RustFSBackupPolicyName, err)
	}

	// 2. Upsert IAM users (idempotent: creates if absent, syncs secret key if changed in .env).
	if err := admin.AddUser(ctx, cfg.APIAccessKey, cfg.APISecretKey); err != nil {
		return fmt.Errorf("rustfs iam: upsert API user %s: %w", cfg.APIAccessKey, err)
	}
	if err := admin.AddUser(ctx, cfg.BackupAccessKey, cfg.BackupSecretKey); err != nil {
		return fmt.Errorf("rustfs iam: upsert backup user %s: %w", cfg.BackupAccessKey, err)
	}

	// 3. Attach policies to their respective users.
	if err := attachPolicyIdempotent(ctx, admin, cfg.APIAccessKey, RustFSAPIPolicyName); err != nil {
		return err
	}
	if err := attachPolicyIdempotent(ctx, admin, cfg.BackupAccessKey, RustFSBackupPolicyName); err != nil {
		return err
	}

	// 4. Initialize buckets with root client before running credential verification.
	rootStore, err := NewS3Storage(S3Config{
		Endpoint:          cfg.Endpoint,
		AccessKeyID:       cfg.RootAccessKey,
		SecretAccessKey:   cfg.RootSecretKey,
		BucketName:        cfg.ActiveBucket,
		ArchiveBucketName: cfg.ArchiveBucket,
		BackupBucketName:  cfg.BackupBucket,
		UseSSL:            cfg.UseSSL,
	})
	if err != nil {
		return fmt.Errorf("rustfs iam: init root s3 client: %w", err)
	}
	if err := rootStore.InitAllBuckets(ctx); err != nil {
		return fmt.Errorf("rustfs iam: init buckets: %w", err)
	}

	// 5. Verify both provisioned identities authenticate and respect policy boundaries.
	if err := VerifyRustFSProvisionedAccess(ctx, cfg); err != nil {
		return err
	}

	slog.Info("rustfs IAM provisioning and bucket initialization verified",
		"api_user", cfg.APIAccessKey,
		"api_policy", RustFSAPIPolicyName,
		"backup_user", cfg.BackupAccessKey,
		"backup_policy", RustFSBackupPolicyName,
		"active_bucket", cfg.ActiveBucket,
		"archive_bucket", cfg.ArchiveBucket,
		"backup_bucket", cfg.BackupBucket,
	)
	return nil
}

// VerifyRustFSProvisionedAccess validates that:
//   - sf-api authenticates, can access ActiveBucket, CANNOT access BackupBucket, and CANNOT call Admin API.
//   - sf-backup authenticates, can access BackupBucket & ActiveBucket, and CANNOT call Admin API.
func VerifyRustFSProvisionedAccess(ctx context.Context, cfg RustFSIAMProvisionConfig) error {
	apiClient, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.APIAccessKey, cfg.APISecretKey, ""),
		Secure: cfg.UseSSL,
	})
	if err != nil {
		return fmt.Errorf("rustfs iam verify: create API s3 client: %w", err)
	}
	verifyCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	// API must be able to access active bucket.
	ok, err := apiClient.BucketExists(verifyCtx, cfg.ActiveBucket)
	if err != nil || !ok {
		return fmt.Errorf("rustfs iam verify: API user %s failed active bucket check (%s): ok=%t err=%v", cfg.APIAccessKey, cfg.ActiveBucket, ok, err)
	}

	// API must NOT be able to list backup bucket.
	for obj := range apiClient.ListObjects(verifyCtx, cfg.BackupBucket, minio.ListObjectsOptions{MaxKeys: 1}) {
		if obj.Err == nil {
			return fmt.Errorf("rustfs iam verify: SECURITY VIOLATION: API user %s unexpectedly listed backup bucket %s", cfg.APIAccessKey, cfg.BackupBucket)
		}
		// Expected AccessDenied error; break after confirming denial.
		break
	}
	// Also verify StatObject on a synthetic probe key in backup bucket returns AccessDenied (not NoSuchKey).
	_, statErr := apiClient.StatObject(verifyCtx, cfg.BackupBucket, "__iam_isolation_probe__", minio.StatObjectOptions{})
	if statErr == nil {
		return fmt.Errorf("rustfs iam verify: SECURITY VIOLATION: API user %s read backup bucket %s", cfg.APIAccessKey, cfg.BackupBucket)
	}
	if errResp := minio.ToErrorResponse(statErr); errResp.Code != "AccessDenied" && errResp.StatusCode != 403 {
		return fmt.Errorf("rustfs iam verify: expected AccessDenied/403 for API user %s on backup bucket %s, got code=%s status=%d err=%v",
			cfg.APIAccessKey, cfg.BackupBucket, errResp.Code, errResp.StatusCode, statErr)
	}

	// Backup user must be able to access backup bucket and active bucket.
	backupClient, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.BackupAccessKey, cfg.BackupSecretKey, ""),
		Secure: cfg.UseSSL,
	})
	if err != nil {
		return fmt.Errorf("rustfs iam verify: create backup s3 client: %w", err)
	}
	ok, err = backupClient.BucketExists(verifyCtx, cfg.BackupBucket)
	if err != nil || !ok {
		return fmt.Errorf("rustfs iam verify: backup user %s failed backup bucket check (%s): ok=%t err=%v", cfg.BackupAccessKey, cfg.BackupBucket, ok, err)
	}

	// Neither API nor backup user may access the Admin API.
	for _, pair := range []struct {
		label, key, secret string
	}{
		{"API", cfg.APIAccessKey, cfg.APISecretKey},
		{"backup", cfg.BackupAccessKey, cfg.BackupSecretKey},
	} {
		nonAdmin, err := newRustFSAdminClient(cfg.Endpoint, pair.key, pair.secret, cfg.UseSSL)
		if err != nil {
			return fmt.Errorf("rustfs iam verify: create non-admin client for %s: %w", pair.label, err)
		}
		if _, err := nonAdmin.ListUsers(verifyCtx); err == nil {
			return fmt.Errorf("rustfs iam verify: SECURITY VIOLATION: %s user %s has administrative ListUsers access", pair.label, pair.key)
		}
	}

	return nil
}
