package backup

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"social-finance/internal/config"
	"social-finance/internal/database"
	"social-finance/internal/storage"
)

// TestPhase4DDisposableProcessKillRecovery performs process-kill checks only
// against the explicitly marked Phase 4D disposable PostgreSQL/RustFS project.
func TestPhase4DDisposableProcessKillRecovery(t *testing.T) {
	if mode := os.Getenv("PHASE4D_CHILD_MODE"); mode != "" {
		if err := runPhase4DChild(mode); err != nil {
			t.Fatal(err)
		}
		return
	}
	if os.Getenv("PHASE4D_DISPOSABLE_RECOVERY") != "1" {
		t.Skip("requires PHASE4D_DISPOSABLE_RECOVERY=1 and dedicated disposable resources")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	cfg, db := phase4DOpenDisposableDB(t, ctx)
	defer db.Close()
	store := phase4DOpenDisposableStore(t)
	if err := store.InitAllBuckets(ctx); err != nil {
		t.Fatal(err)
	}

	t.Run("pg_restore SIGKILL rolls back transaction and retry succeeds", func(t *testing.T) {
		schema := "phase4d_kill_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
		if _, err := db.ExecContext(ctx, `CREATE SCHEMA `+quotePGIdentifier(schema)); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_, _ = db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+quotePGIdentifier(schema)+` CASCADE`)
		}()
		table := quotePGIdentifier(schema) + `.` + quotePGIdentifier("rows")
		seedSQL := `CREATE TABLE ` + table + ` (id integer PRIMARY KEY,payload text NOT NULL); INSERT INTO ` + table + ` SELECT g,repeat(md5(g::text),32) FROM generate_series(1,40000) g`
		if _, err := db.ExecContext(ctx, seedSQL); err != nil {
			t.Fatalf("seed disposable source: %v", err)
		}
		var sourceCount int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&sourceCount); err != nil || sourceCount != 40000 {
			t.Fatalf("source rows=%d err=%v", sourceCount, err)
		}
		network := os.Getenv("PHASE4D_DOCKER_NETWORK")
		worker := os.Getenv("PHASE4D_WORKER_IMAGE")
		pgHost := os.Getenv("PHASE4D_PG_CONTAINER_HOST")
		pgPort := os.Getenv("PHASE4D_PG_CONTAINER_PORT")
		if network == "" || worker == "" || pgHost != "phase4d-disposable-postgres" || pgPort != "5432" {
			t.Fatalf("refusing unexpected Docker target network=%q host=%q port=%q image=%q", network, pgHost, pgPort, worker)
		}
		tmp := t.TempDir()
		dumpPath := filepath.Join(tmp, "source.dump")
		dumpArgs := []string{"run", "--rm", "--network", network, "-e", "PGPASSWORD=" + cfg.DBPassword, "-v", tmp + ":/drill", "--entrypoint", "pg_dump", worker, "-Fc", "-n", schema, "-h", pgHost, "-p", pgPort, "-U", cfg.DBUser, "-f", "/drill/source.dump", cfg.DBName}
		if out, err := exec.CommandContext(ctx, "docker", dumpArgs...).CombinedOutput(); err != nil {
			t.Fatalf("pg_dump disposable source: %v: %s", err, out)
		}
		if st, err := os.Stat(dumpPath); err != nil || st.Size() == 0 {
			t.Fatalf("source dump empty/missing: stat=%v err=%v", st, err)
		}
		targetName := "phase4d_restore_kill_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12] + "_test"
		if _, err := db.ExecContext(ctx, `CREATE DATABASE `+quotePGIdentifier(targetName)); err != nil {
			t.Fatalf("create restore target: %v", err)
		}
		defer func() {
			_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS `+quotePGIdentifier(targetName)+` WITH (FORCE)`)
		}()
		targetDSN := disposableTargetDSN(cfg, targetName, "phase4d-restore-kill")
		container := "phase4d-restore-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
		restoreArgs := []string{"run", "-d", "--name", container, "--network", network, "-e", "PGPASSWORD=" + cfg.DBPassword, "-e", "PGAPPNAME=phase4d-restore-kill", "-v", tmp + ":/drill", "--entrypoint", "pg_restore", worker, "--single-transaction", "--exit-on-error", "--no-owner", "--no-privileges", "-h", pgHost, "-p", pgPort, "-U", cfg.DBUser, "-d", targetName, "/drill/source.dump"}
		if out, err := exec.CommandContext(ctx, "docker", restoreArgs...).CombinedOutput(); err != nil {
			t.Fatalf("start pg_restore child: %v: %s", err, out)
		}
		defer func() { _, _ = exec.Command("docker", "rm", "-f", container).CombinedOutput() }()
		targetDB, err := sql.Open("pgx", targetDSN)
		if err != nil {
			t.Fatal(err)
		}
		defer targetDB.Close()
		seenCopy := false
		deadline := time.Now().Add(45 * time.Second)
		for time.Now().Before(deadline) {
			var n int
			_ = db.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname=$1 AND application_name='phase4d-restore-kill' AND query ILIKE 'COPY %'`, targetName).Scan(&n)
			if n > 0 {
				seenCopy = true
				break
			}
			state, _ := exec.Command("docker", "inspect", "-f", "{{.State.Status}}", container).Output()
			if strings.TrimSpace(string(state)) != "running" {
				t.Fatalf("pg_restore exited before kill point: %s", strings.TrimSpace(string(state)))
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !seenCopy {
			t.Fatal("did not observe pg_restore COPY in progress")
		}
		if out, err := exec.Command("docker", "kill", container).CombinedOutput(); err != nil {
			t.Fatalf("SIGKILL pg_restore: %v: %s", err, out)
		}
		wait, err := exec.Command("docker", "wait", container).CombinedOutput()
		if err != nil || strings.TrimSpace(string(wait)) != "137" {
			t.Fatalf("pg_restore kill exit=%q err=%v", strings.TrimSpace(string(wait)), err)
		}
		var partial sql.NullString
		if err := targetDB.QueryRowContext(ctx, `SELECT to_regclass($1)::text`, schema+".rows").Scan(&partial); err != nil {
			t.Fatal(err)
		}
		if partial.Valid {
			t.Fatalf("single-transaction kill left partial target table %s", partial.String)
		}
		var sourceAfter int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&sourceAfter); err != nil || sourceAfter != sourceCount {
			t.Fatalf("source DB changed: rows=%d err=%v", sourceAfter, err)
		}
		retryName := "phase4d_restore_retry_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12] + "_test"
		if _, err := db.ExecContext(ctx, `CREATE DATABASE `+quotePGIdentifier(retryName)); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS `+quotePGIdentifier(retryName)+` WITH (FORCE)`)
		}()
		retryArgs := []string{"run", "--rm", "--network", network, "-e", "PGPASSWORD=" + cfg.DBPassword, "-v", tmp + ":/drill", "--entrypoint", "pg_restore", worker, "--single-transaction", "--exit-on-error", "--no-owner", "--no-privileges", "-h", pgHost, "-p", pgPort, "-U", cfg.DBUser, "-d", retryName, "/drill/source.dump"}
		if out, err := exec.CommandContext(ctx, "docker", retryArgs...).CombinedOutput(); err != nil {
			t.Fatalf("retry pg_restore: %v: %s", err, out)
		}
		retryDB, err := sql.Open("pgx", disposableTargetDSN(cfg, retryName, ""))
		if err != nil {
			t.Fatal(err)
		}
		defer retryDB.Close()
		var retried int
		if err := retryDB.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&retried); err != nil || retried != sourceCount {
			t.Fatalf("retry rows=%d want=%d err=%v", retried, sourceCount, err)
		}
	})

	t.Run("RustFS killed multipart upload, abort, retry and checksum", func(t *testing.T) {
		bucket := store.BackupBucketName()
		key := "phase4d-process-kill/" + uuid.NewString() + ".bin"
		upload, err := store.NewMultipartUpload(ctx, bucket, key, "application/octet-stream")
		if err != nil {
			t.Fatal(err)
		}
		if err := phase4DRunKilledChild(t, "upload", bucket, key, upload, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := store.StatBucketObject(ctx, bucket, key); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("partial object exposed: %v", err)
		}
		incomplete, err := store.ListIncompleteMultipartUploads(ctx, bucket, "phase4d-process-kill/")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, item := range incomplete {
			if item.Key == key && item.UploadID == upload {
				found = true
			}
		}
		if !found {
			t.Fatalf("incomplete upload not inventoried: %+v", incomplete)
		}
		if err := store.AbortMultipartUpload(ctx, bucket, key, upload); err != nil {
			t.Fatal(err)
		}
		incomplete, err = store.ListIncompleteMultipartUploads(ctx, bucket, "phase4d-process-kill/")
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range incomplete {
			if item.Key == key && item.UploadID == upload {
				t.Fatalf("incomplete upload remained after abort: %+v", item)
			}
		}
		payload := bytes.Repeat([]byte("phase4d-retry-verified-"), 400000)
		retry, err := store.NewMultipartUpload(ctx, bucket, key, "application/octet-stream")
		if err != nil {
			t.Fatal(err)
		}
		etag, err := store.PutObjectPart(ctx, bucket, key, retry, 1, bytes.NewReader(payload), int64(len(payload)))
		if err != nil {
			t.Fatal(err)
		}
		if err := store.CompleteMultipartUpload(ctx, bucket, key, retry, []storage.CompletedPart{{PartNumber: 1, ETag: etag}}); err != nil {
			t.Fatal(err)
		}
		size, sha, err := storage.StreamBucketObjectSHA256(ctx, store, bucket, key)
		if err != nil || size != int64(len(payload)) || sha != storage.SHA256Hex(payload) {
			t.Fatalf("retry checksum size=%d sha=%s err=%v", size, sha, err)
		}
		if _, err := store.StatBucketObject(ctx, bucket, key+"-missing"); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("missing object not detected: %v", err)
		}
		if err := store.PutBucketObject(ctx, bucket, key+"-corrupt", "application/octet-stream", bytes.NewReader(payload[:len(payload)-1]), int64(len(payload)-1), nil); err != nil {
			t.Fatal(err)
		}
		badSize, badSHA, err := storage.StreamBucketObjectSHA256(ctx, store, bucket, key+"-corrupt")
		if err != nil || badSize == int64(len(payload)) || badSHA == storage.SHA256Hex(payload) {
			t.Fatalf("corrupt checksum mismatch not distinguished: %d %s %v", badSize, badSHA, err)
		}
		_ = store.RemoveBucketObject(ctx, bucket, key+"-corrupt")
		_ = store.RemoveBucketObject(ctx, bucket, key)
	})

	t.Run("RustFS killed download staging cleanup leaves source intact", func(t *testing.T) {
		bucket := store.BackupBucketName()
		key := "phase4d-process-kill/download-" + uuid.NewString() + ".bin"
		payload := bytes.Repeat([]byte("download-source-checksum-"), 200000)
		if err := store.PutBucketObject(ctx, bucket, key, "application/octet-stream", bytes.NewReader(payload), int64(len(payload)), nil); err != nil {
			t.Fatal(err)
		}
		temp := filepath.Join(t.TempDir(), "download.part")
		if err := phase4DRunKilledChild(t, "download", bucket, key, "", temp); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(temp)
		if err != nil || st.Size() == 0 {
			t.Fatalf("expected partial staging file after SIGKILL: stat=%v err=%v", st, err)
		}
		if err := os.Remove(temp); err != nil {
			t.Fatal(err)
		}
		size, sha, err := storage.StreamBucketObjectSHA256(ctx, store, bucket, key)
		if err != nil || size != int64(len(payload)) || sha != storage.SHA256Hex(payload) {
			t.Fatalf("source changed after killed download: size=%d sha=%s err=%v", size, sha, err)
		}
		_ = store.RemoveBucketObject(ctx, bucket, key)
	})

	t.Run("reconcile DB row with RustFS orphan prefix", func(t *testing.T) {
		pool, err := database.NewPool(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		repo := NewRepository(pool)
		id := uuid.NewString()
		code := "phase4d-reconcile-" + strings.ReplaceAll(id[:8], "-", "")
		prefix := "backups/2026/12/" + code
		if _, err := repo.DB().ExecContext(ctx, `INSERT INTO system_backups(id,backup_code,original_backup_id,trigger_type,app_version,status,backup_bucket,prefix_key) VALUES($1::uuid,$2,$1::uuid,'manual','phase4d','running',$3,$4)`, id, code, store.BackupBucketName(), prefix); err != nil {
			t.Fatal(err)
		}
		if err := store.PutBucketObject(ctx, store.BackupBucketName(), prefix+"/partial.dump", "application/octet-stream", strings.NewReader("partial"), 7, nil); err != nil {
			t.Fatal(err)
		}
		svc := NewSystemBackupService(repo, store, nil, nil, config.Config{})
		if err := svc.ReconcileOnStartup(ctx); err != nil {
			t.Fatal(err)
		}
		var state string
		if err := repo.DB().QueryRowContext(ctx, `SELECT status FROM system_backups WHERE id=$1::uuid`, id).Scan(&state); err != nil || state != "failed" {
			t.Fatalf("reconciled state=%q err=%v", state, err)
		}
		objects, err := store.ListBucketObjects(ctx, store.BackupBucketName(), prefix+"/")
		if err != nil || len(objects) != 0 {
			t.Fatalf("orphan prefix remains: %+v err=%v", objects, err)
		}
		if _, err := store.StatBucketObject(ctx, store.BackupBucketName(), prefix+"/missing"); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("missing object check: %v", err)
		}
		if err := store.PutBucketObject(ctx, store.BackupBucketName(), prefix+"/corrupt.dump", "application/octet-stream", strings.NewReader("bad-digest"), 10, nil); err != nil {
			t.Fatal(err)
		}
		want := storage.SHA256Hex([]byte("expected-original"))
		gotSize, gotSHA, err := storage.StreamBucketObjectSHA256(ctx, store, store.BackupBucketName(), prefix+"/corrupt.dump")
		if err != nil || gotSize == int64(len("expected-original")) || gotSHA == want {
			t.Fatalf("metadata/checksum mismatch not detected: size=%d sha=%s err=%v", gotSize, gotSHA, err)
		}
		if err := store.RemoveBucketObject(ctx, store.BackupBucketName(), prefix+"/corrupt.dump"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("database success with storage failure is explicitly failed and retry cleaned", func(t *testing.T) {
		pool, err := database.NewPool(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		repo := NewRepository(pool)
		id := uuid.NewString()
		code := "phase4d-db-first-" + strings.ReplaceAll(id[:8], "-", "")
		prefix := "backups/2026/12/" + code
		if _, err := repo.DB().ExecContext(ctx, `INSERT INTO system_backups(id,backup_code,original_backup_id,trigger_type,app_version,status,backup_bucket,prefix_key) VALUES($1::uuid,$2,$1::uuid,'manual','phase4d','running',$3,$4)`, id, code, store.BackupBucketName(), prefix); err != nil {
			t.Fatal(err)
		}
		if err := store.PutBucketObject(ctx, store.BackupBucketName(), prefix+"/partial.dump", "application/octet-stream", strings.NewReader("partial"), 7, nil); err != nil {
			t.Fatal(err)
		}
		svc := NewSystemBackupService(repo, store, nil, nil, config.Config{})
		if err := svc.ReconcileOnStartup(ctx); err != nil {
			t.Fatal(err)
		}
		var status string
		if err := repo.DB().QueryRowContext(ctx, `SELECT status FROM system_backups WHERE id=$1::uuid`, id).Scan(&status); err != nil || status != "failed" {
			t.Fatalf("catalog state=%q err=%v", status, err)
		}
		objects, err := store.ListBucketObjects(ctx, store.BackupBucketName(), prefix+"/")
		if err != nil || len(objects) != 0 {
			t.Fatalf("reconcile retry did not clean prefix: %+v err=%v", objects, err)
		}
	})

	t.Run("storage success followed by catalog failure leaves detectable orphan", func(t *testing.T) {
		key := "phase4d-process-kill/orphan/" + uuid.NewString() + ".bin"
		payload := []byte("uploaded-before-catalog-write")
		if err := store.PutBucketObject(ctx, store.BackupBucketName(), key, "application/octet-stream", bytes.NewReader(payload), int64(len(payload)), nil); err != nil {
			t.Fatal(err)
		}
		orphanID := uuid.NewString()
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO system_backups(id,backup_code,original_backup_id,trigger_type,app_version,status,backup_bucket,prefix_key) VALUES($1::uuid,$2,$1::uuid,'manual','phase4d','completed',$3,$4)`, orphanID, "phase4d-orphan-"+strings.ReplaceAll(orphanID[:8], "-", ""), store.BackupBucketName(), "phase4d-process-kill/orphan-catalog-fail"); err != nil {
			_ = tx.Rollback()
			t.Fatalf("stage catalog transaction: %v", err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatalf("simulate catalog transaction failure: %v", err)
		}
		var catalogRows int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM system_backups WHERE id=$1::uuid`, orphanID).Scan(&catalogRows); err != nil || catalogRows != 0 {
			t.Fatalf("rolled-back catalog row remains: count=%d err=%v", catalogRows, err)
		}
		stat, err := store.StatBucketObject(ctx, store.BackupBucketName(), key)
		if err != nil || stat.Size != int64(len(payload)) {
			t.Fatalf("orphan object not visible for reconciliation: stat=%+v err=%v", stat, err)
		}
		if err := store.RemoveBucketObject(ctx, store.BackupBucketName(), key); err != nil {
			t.Fatal(err)
		}
		if _, err := store.StatBucketObject(ctx, store.BackupBucketName(), key); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("orphan cleanup not verified: %v", err)
		}
	})
}

func disposableTargetDSN(cfg config.Config, dbName, appName string) string {
	query := url.Values{}
	query.Set("sslmode", cfg.DBSSLMode)
	if appName != "" {
		query.Set("application_name", appName)
	}
	return (&url.URL{Scheme: "postgres", User: url.UserPassword(cfg.DBUser, cfg.DBPassword), Host: cfg.DBHost + ":" + cfg.DBPort, Path: "/" + dbName, RawQuery: query.Encode()}).String()
}

func phase4DOpenDisposableDB(t *testing.T, ctx context.Context) (config.Config, *sql.DB) {
	t.Helper()
	cfg := config.Config{DBHost: os.Getenv("DB_HOST"), DBPort: os.Getenv("DB_PORT"), DBName: os.Getenv("DB_NAME"), DBUser: os.Getenv("DB_USER"), DBPassword: os.Getenv("DB_PASSWORD"), DBSSLMode: os.Getenv("DB_SSLMODE")}
	if cfg.DBHost != "127.0.0.1" || cfg.DBPort != "25432" || !strings.Contains(cfg.DBName, "test") || !strings.Contains(cfg.DBName, "fixture") {
		t.Fatalf("refusing non-disposable DB %q at %s:%s", cfg.DBName, cfg.DBHost, cfg.DBPort)
	}
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=%s", cfg.DBUser, cfg.DBPassword, cfg.DBHost, cfg.DBPort, cfg.DBName, cfg.DBSSLMode)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	var name, user, marker string
	if err := db.QueryRowContext(ctx, `SELECT current_database(),current_user,marker_value FROM phase4d_disposable_marker WHERE marker_key='fixture_target'`).Scan(&name, &user, &marker); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if name != cfg.DBName || user != cfg.DBUser || marker != "DISPOSABLE_FIXTURE_DB" {
		db.Close()
		t.Fatalf("DB marker mismatch: name=%q user=%q marker=%q", name, user, marker)
	}
	return cfg, db
}

func phase4DOpenDisposableStore(t *testing.T) *storage.S3Storage {
	t.Helper()
	endpoint := os.Getenv("PHASE4D_RUSTFS_ENDPOINT")
	if endpoint != "127.0.0.1:29000" {
		t.Fatalf("refusing RustFS endpoint %q", endpoint)
	}
	for _, bucket := range []string{os.Getenv("RUSTFS_BUCKET"), os.Getenv("RUSTFS_ARCHIVE_BUCKET"), os.Getenv("RUSTFS_BACKUP_BUCKET")} {
		if !strings.HasPrefix(bucket, "phase4d-") {
			t.Fatalf("refusing bucket %q", bucket)
		}
	}
	store, err := storage.NewS3Storage(storage.S3Config{Endpoint: endpoint, AccessKeyID: os.Getenv("RUSTFS_ACCESS_KEY"), SecretAccessKey: os.Getenv("RUSTFS_SECRET_KEY"), BucketName: os.Getenv("RUSTFS_BUCKET"), ArchiveBucketName: os.Getenv("RUSTFS_ARCHIVE_BUCKET"), BackupBucketName: os.Getenv("RUSTFS_BACKUP_BUCKET")})
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func phase4DRunKilledChild(t *testing.T, mode, bucket, key, uploadID, tempPath string) error {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	signalPath := filepath.Join(t.TempDir(), "child-ready")
	cmd := exec.Command(executable, "-test.run=^TestPhase4DDisposableProcessKillRecovery$")
	cmd.Env = append(os.Environ(), "PHASE4D_CHILD_MODE="+mode, "PHASE4D_SIGNAL_PATH="+signalPath, "PHASE4D_CHILD_BUCKET="+bucket, "PHASE4D_CHILD_KEY="+key, "PHASE4D_CHILD_UPLOAD_ID="+uploadID, "PHASE4D_CHILD_TEMP_PATH="+tempPath)
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(signalPath); err == nil {
			time.Sleep(300 * time.Millisecond)
			if err := cmd.Process.Kill(); err != nil {
				return err
			}
			waitErr := cmd.Wait()
			exit, ok := waitErr.(*exec.ExitError)
			if !ok || exit.ExitCode() != -1 {
				return fmt.Errorf("child termination status: %v", waitErr)
			}
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return errors.New("child did not start before timeout")
}

func runPhase4DChild(mode string) error {
	ctx := context.Background()
	endpoint := os.Getenv("PHASE4D_RUSTFS_ENDPOINT")
	accessKey, secretKey := os.Getenv("RUSTFS_ACCESS_KEY"), os.Getenv("RUSTFS_SECRET_KEY")
	bucket, key, uploadID := os.Getenv("PHASE4D_CHILD_BUCKET"), os.Getenv("PHASE4D_CHILD_KEY"), os.Getenv("PHASE4D_CHILD_UPLOAD_ID")
	switch mode {
	case "upload":
		client, err := minio.New(endpoint, &minio.Options{Creds: credentials.NewStaticV4(accessKey, secretKey, ""), Secure: false})
		if err != nil {
			return err
		}
		if err := os.WriteFile(os.Getenv("PHASE4D_SIGNAL_PATH"), []byte("ready"), 0600); err != nil {
			return err
		}
		core := minio.Core{Client: client}
		_, err = core.PutObjectPart(ctx, bucket, key, uploadID, 1, &phase4DSlowReader{remaining: 8 << 20}, 8<<20, minio.PutObjectPartOptions{})
		return err
	case "download":
		store, err := storage.NewS3Storage(storage.S3Config{Endpoint: endpoint, AccessKeyID: accessKey, SecretAccessKey: secretKey, BucketName: os.Getenv("RUSTFS_BUCKET"), ArchiveBucketName: os.Getenv("RUSTFS_ARCHIVE_BUCKET"), BackupBucketName: os.Getenv("RUSTFS_BACKUP_BUCKET")})
		if err != nil {
			return err
		}
		object, err := store.GetBucketObject(ctx, bucket, key)
		if err != nil {
			return err
		}
		defer object.Body.Close()
		file, err := os.Create(os.Getenv("PHASE4D_CHILD_TEMP_PATH"))
		if err != nil {
			return err
		}
		if err := os.WriteFile(os.Getenv("PHASE4D_SIGNAL_PATH"), []byte("ready"), 0600); err != nil {
			_ = file.Close()
			return err
		}
		defer func() { _ = file.Close(); _ = os.Remove(file.Name()) }()
		_, err = io.Copy(file, &phase4DSlowReader{r: object.Body, delay: 20 * time.Millisecond})
		return err
	default:
		return fmt.Errorf("unknown child mode %q", mode)
	}
}

type phase4DSlowReader struct {
	remaining int64
	r         io.Reader
	delay     time.Duration
}

func (reader *phase4DSlowReader) Read(p []byte) (int, error) {
	if reader.r != nil {
		time.Sleep(reader.delay)
		return reader.r.Read(p)
	}
	if reader.remaining <= 0 {
		return 0, io.EOF
	}
	time.Sleep(30 * time.Millisecond)
	n := len(p)
	if int64(n) > reader.remaining {
		n = int(reader.remaining)
	}
	for i := 0; i < n; i++ {
		p[i] = byte(i % 251)
	}
	reader.remaining -= int64(n)
	return n, nil
}

func quotePGIdentifier(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}
