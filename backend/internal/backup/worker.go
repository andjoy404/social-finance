package backup

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

const defaultWorkerHeartbeatPath = "/tmp/backup-worker.heartbeat"

// Worker coordinates all asynchronous and scheduled backup & retention tasks
// inside the dedicated `--backup-worker` container with graceful shutdown.
type Worker struct {
	repo                         *Repository
	archiveWorker                *ArchiveWorker
	sysBackup                    *SystemBackupService
	importSvc                    *ImportService
	tenantBackup                 *TenantBackupService
	tenantRestore                *TenantRestoreService
	explorerSvc                  *HistoricalExplorerService
	pollInterval                 time.Duration
	heartbeatPath                string
	lastHistoricalRetentionRunAt *time.Time
}

// SetTenantServices attaches Tenant Backup & Restore engines to the background worker.
func (w *Worker) SetTenantServices(tb *TenantBackupService, tr *TenantRestoreService) {
	w.tenantBackup = tb
	w.tenantRestore = tr
}

// SetExplorerService attaches the Historical Explorer & Archive service to the background worker.
func (w *Worker) SetExplorerService(exp *HistoricalExplorerService) {
	w.explorerSvc = exp
}

func NewWorker(repo *Repository, archW *ArchiveWorker, sysBkp *SystemBackupService, impSvc *ImportService) *Worker {
	return &Worker{
		repo:          repo,
		archiveWorker: archW,
		sysBackup:     sysBkp,
		importSvc:     impSvc,
		pollInterval:  10 * time.Second,
		heartbeatPath: defaultWorkerHeartbeatPath,
	}
}

// writeHeartbeat verifies live PostgreSQL connectivity from inside the worker loop
// and writes the current Unix epoch seconds to the heartbeat file so Docker healthchecks
// detect both DB disconnects and a deadlocked/stalled worker loop.
func (w *Worker) writeHeartbeat(ctx context.Context) {
	path := strings.TrimSpace(w.heartbeatPath)
	if path == "" || w.repo == nil || w.repo.DB() == nil {
		return
	}
	pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := w.repo.DB().PingContext(pingCtx); err != nil {
		slog.Warn("backup-worker heartbeat skipped: database ping failed", "error", err)
		return
	}
	ts := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	if err := os.WriteFile(path, []byte(ts), 0o644); err != nil {
		slog.Warn("backup-worker heartbeat write failed", "path", path, "error", err)
	}
}

func (w *Worker) clearHeartbeat() {
	if path := strings.TrimSpace(w.heartbeatPath); path != "" {
		_ = os.Remove(path)
	}
}

// Run verifies PostgreSQL schema readiness (fail-closed), then starts startup crash
// recovery and enters the main polling/scheduling loop until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) error {
	report, err := VerifySchemaReadiness(ctx, w.repo.DB())
	if err != nil {
		slog.Error("backup-worker schema readiness check failed; refusing to start reconciliation or polling",
			"error", err,
		)
		return err
	}
	slog.Info("backup-worker schema readiness verified",
		"database", report.Database,
		"schema", report.CurrentSchema,
		"search_path", report.SearchPath,
		"migration_version", report.MigrationVersion,
		"required_tables", len(RequiredBackupWorkerTables),
	)

	slog.Info("backup-worker starting startup reconciliation")
	if err := w.archiveWorker.ReconcileOnStartup(ctx); err != nil {
		slog.Warn("archive worker startup reconciliation error", "error", err)
	}
	if err := w.sysBackup.ReconcileOnStartup(ctx); err != nil {
		slog.Warn("system backup startup reconciliation error", "error", err)
	}
	if w.tenantRestore != nil {
		if err := w.tenantRestore.ReconcileTenantRestoresOnStartup(ctx); err != nil {
			slog.Warn("tenant restore startup reconciliation error", "error", err)
		}
	}

	pollTicker := time.NewTicker(w.pollInterval)
	defer pollTicker.Stop()

	schedTicker := time.NewTicker(1 * time.Minute)
	defer schedTicker.Stop()

	slog.Info("backup-worker running", "poll_interval", w.pollInterval.String())
	w.writeHeartbeat(ctx)
	defer w.clearHeartbeat()

	for {
		select {
		case <-ctx.Done():
			slog.Info("backup-worker received shutdown signal, exiting cleanly")
			return nil
		case <-pollTicker.C:
			w.writeHeartbeat(ctx)
			w.processQueuedJobs(ctx)
			w.writeHeartbeat(ctx)
		case <-schedTicker.C:
			w.checkSchedulesAndSweep(ctx)
			w.writeHeartbeat(ctx)
		}
	}
}

func (w *Worker) processQueuedJobs(ctx context.Context) {
	// 1. Prioritize queued System Backups
	var bkpID string
	err := w.repo.DB().QueryRowContext(ctx, `
		SELECT id::text FROM system_backups WHERE status IN ('queued', 'pending') ORDER BY created_at ASC LIMIT 1
	`).Scan(&bkpID)
	if err == nil && bkpID != "" {
		slog.Info("backup-worker executing queued system backup", "backup_id", bkpID)
		if _, runErr := w.sysBackup.ExecuteBackup(ctx, bkpID); runErr != nil {
			slog.Warn("system backup execution returned error", "backup_id", bkpID, "error", runErr)
		}
		return
	}

	// 2. Process delegated System Backup integrity verification requests (from sf-api)
	var verifySysID string
	if err := w.repo.DB().QueryRowContext(ctx, `
		SELECT id::text FROM system_backups
		WHERE verify_requested_at IS NOT NULL AND deleted_at IS NULL AND status IN ('completed', 'corrupted', 'restored')
		ORDER BY verify_requested_at ASC LIMIT 1
	`).Scan(&verifySysID); err == nil && verifySysID != "" {
		slog.Info("backup-worker executing delegated system backup verification", "backup_id", verifySysID)
		if _, vErr := w.sysBackup.VerifyBackupIntegrity(ctx, verifySysID, "", "Backup Worker", "", ""); vErr != nil {
			slog.Warn("delegated system backup verification failed", "backup_id", verifySysID, "error", vErr)
		}
		return
	}

	// 3. Process queued Tenant Backups
	if w.tenantBackup != nil {
		var tbID string
		if err := w.repo.DB().QueryRowContext(ctx, `
			SELECT id::text FROM tenant_backups WHERE status = 'pending' AND deleted_at IS NULL ORDER BY created_at ASC LIMIT 1
		`).Scan(&tbID); err == nil && tbID != "" {
			slog.Info("backup-worker executing queued tenant backup", "backup_id", tbID)
			if _, runErr := w.tenantBackup.ExecuteTenantBackup(ctx, tbID); runErr != nil {
				slog.Warn("tenant backup execution returned error", "backup_id", tbID, "error", runErr)
			}
			return
		}

		// 3b. Process delegated Tenant Backup integrity verification requests
		var verifyTBID string
		if err := w.repo.DB().QueryRowContext(ctx, `
			SELECT id::text FROM tenant_backups
			WHERE verify_requested_at IS NOT NULL AND deleted_at IS NULL AND status IN ('completed', 'corrupted', 'restored')
			ORDER BY verify_requested_at ASC LIMIT 1
		`).Scan(&verifyTBID); err == nil && verifyTBID != "" {
			slog.Info("backup-worker executing delegated tenant backup verification", "backup_id", verifyTBID)
			if _, vErr := w.tenantBackup.VerifyTenantBackup(ctx, verifyTBID, "", "Backup Worker", "backup_worker", "", ""); vErr != nil {
				slog.Warn("delegated tenant backup verification failed", "backup_id", verifyTBID, "error", vErr)
			}
			return
		}

		// 3c. Process queued / partial-retry Tenant Backup deletions (delegated from sf-api or reconciling partial failure)
		var deleteTBID string
		if err := w.repo.DB().QueryRowContext(ctx, `
			SELECT id::text FROM tenant_backups
			WHERE status = 'deleting' AND deleted_at IS NULL
			ORDER BY updated_at ASC LIMIT 1
		`).Scan(&deleteTBID); err == nil && deleteTBID != "" {
			slog.Info("backup-worker executing queued tenant backup deletion", "backup_id", deleteTBID)
			if _, dErr := w.tenantBackup.ExecuteDeleteTenantBackup(ctx, deleteTBID, "", "Backup Worker", "backup_worker", "", ""); dErr != nil {
				slog.Warn("tenant backup deletion failed (will retry on next poll)", "backup_id", deleteTBID, "error", dErr)
			}
			return
		}
	}

	// 4. Process queued Tenant Restore journals
	if w.tenantRestore != nil {
		var journalID string
		if err := w.repo.DB().QueryRowContext(ctx, `
			SELECT id::text FROM tenant_restore_journals WHERE status = 'pending' ORDER BY created_at ASC LIMIT 1
		`).Scan(&journalID); err == nil && journalID != "" {
			slog.Info("backup-worker executing queued tenant restore", "journal_id", journalID)
			if _, runErr := w.tenantRestore.ExecuteTenantRestore(ctx, journalID); runErr != nil {
				slog.Warn("tenant restore execution returned error", "journal_id", journalID, "error", runErr)
			}
			return
		}
	}

	// 4b. Process queued Historical Explorer System Backup indexing requests (delegated from sf-api)
	if w.explorerSvc != nil {
		var sysSnapBackupID string
		if err := w.repo.DB().QueryRowContext(ctx, `
			SELECT backup_id::text FROM historical_explorer_snapshots
			WHERE status = 'queued' AND backup_type = 'system'
			ORDER BY updated_at ASC LIMIT 1
		`).Scan(&sysSnapBackupID); err == nil && sysSnapBackupID != "" {
			slog.Info("backup-worker indexing queued system backup for explorer", "backup_id", sysSnapBackupID)
			if _, runErr := w.explorerSvc.IndexSystemBackupForExplorer(ctx, sysSnapBackupID, "", "Backup Worker", "backup_worker", ""); runErr != nil {
				slog.Warn("queued system backup explorer indexing failed", "backup_id", sysSnapBackupID, "error", runErr)
			}
			return
		}

		// 4c. Process queued Tenant Backup archive requests (delegated from sf-api)
		var archTBID string
		if err := w.repo.DB().QueryRowContext(ctx, `
			SELECT id::text FROM tenant_backups
			WHERE archive_requested_at IS NOT NULL AND deleted_at IS NULL
			ORDER BY archive_requested_at ASC LIMIT 1
		`).Scan(&archTBID); err == nil && archTBID != "" {
			slog.Info("backup-worker archiving queued tenant backup", "backup_id", archTBID)
			if _, runErr := w.explorerSvc.ArchiveTenantBackup(ctx, archTBID, "", "Backup Worker", "backup_worker", "", ""); runErr != nil {
				slog.Warn("queued tenant backup archive failed", "backup_id", archTBID, "error", runErr)
				_, _ = w.repo.DB().ExecContext(ctx, `UPDATE tenant_backups SET archive_requested_at = NULL, updated_at = now() WHERE id = $1::uuid`, archTBID)
			}
			return
		}
	}

	// 5. Process queued Archive Jobs
	var jobID string
	err = w.repo.DB().QueryRowContext(ctx, `
		SELECT id::text FROM archive_jobs WHERE status = 'queued' ORDER BY created_at ASC LIMIT 1
	`).Scan(&jobID)
	if err == nil && jobID != "" {
		slog.Info("backup-worker executing queued archive job", "job_id", jobID)
		if _, runErr := w.archiveWorker.RunJob(ctx, jobID, "manual"); runErr != nil {
			slog.Warn("archive job execution returned error", "job_id", jobID, "error", runErr)
		}
	}
}

func (w *Worker) checkSchedulesAndSweep(ctx context.Context) {
	// Sweep expired import staging uploads & pending active deletes
	w.importSvc.SweepExpiredSessions(ctx)
	_ = w.archiveWorker.SweepPendingActiveDeletes(ctx)

	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		loc = time.FixedZone("WIB", 7*3600)
	}
	nowWIB := time.Now().In(loc)

	// 1. Check Retention Archive Schedule
	if rCfg, err := w.repo.GetRetentionConfig(ctx); err == nil && rCfg.SchedulerEnabled {
		if shouldRunSchedule(nowWIB, rCfg.ScheduleTimeWIB, rCfg.SchedulerIntervalHours, rCfg.LastScheduledRunAt) {
			slog.Info("backup-worker triggering scheduled retention archive")
			job, runErr := w.archiveWorker.RunJob(ctx, "", "scheduled")
			if runErr != nil {
				slog.Warn("scheduled archive run skipped/failed", "error", runErr)
			} else if job != nil && job.Status == "completed" {
				if touchErr := w.repo.TouchRetentionLastRun(ctx, time.Now().UTC()); touchErr != nil {
					slog.Error("record successful retention schedule run", "error", touchErr)
				}
			}
		}
	}

	// 2. Check System Backup Schedule
	if bCfg, err := w.repo.GetSystemBackupConfig(ctx); err == nil && bCfg.ScheduleEnabled {
		if shouldRunSchedule(nowWIB, bCfg.ScheduleTimeWIB, bCfg.ScheduleIntervalHours, bCfg.LastScheduledRunAt) {
			slog.Info("backup-worker triggering scheduled system backup")
			bkp, qErr := w.sysBackup.QueueBackup(ctx, "", "System Scheduler", "scheduled", "", "", "")
			if qErr != nil {
				slog.Warn("scheduled system backup blocked/failed", "error", qErr)
			} else if bkp != nil {
				completed, runErr := w.sysBackup.ExecuteBackup(ctx, bkp.ID)
				if runErr != nil {
					slog.Warn("scheduled system backup execution failed", "backup_id", bkp.ID, "error", runErr)
				} else if completed != nil && completed.Status == "completed" {
					if touchErr := w.repo.TouchBackupScheduleLastRun(ctx, time.Now().UTC()); touchErr != nil {
						slog.Error("record successful system backup schedule run", "error", touchErr)
					}
				}
			}
		}
	}

	// 3. Check Historical Backup Retention Schedule (daily 02:30 WIB, advisory-locked, non-destructive).
	if w.explorerSvc != nil && shouldRunSchedule(nowWIB, "02:30", 24, w.lastHistoricalRetentionRunAt) {
		if err := w.RunHistoricalRetentionSweep(ctx, time.Now().UTC()); err != nil {
			slog.Warn("scheduled historical backup retention sweep finished with errors", "error", err)
		} else {
			nowUTC := time.Now().UTC()
			w.lastHistoricalRetentionRunAt = &nowUTC
		}
	}
}

// RunHistoricalRetentionSweep executes a PostgreSQL advisory-locked, idempotent retention sweep
// for both Tenant Backups and System Backups strictly inside the Historical Backup Bucket.
// NEVER touches operational database tables, Active Bucket, pinned Explorer snapshots, or retention holds.
func (w *Worker) RunHistoricalRetentionSweep(ctx context.Context, nowUTC time.Time) error {
	if w.explorerSvc == nil {
		return nil
	}
	conn, err := w.repo.DB().Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	var locked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtext('sf_historical_retention_sweep'))`).Scan(&locked); err != nil {
		return err
	}
	if !locked {
		slog.Info("historical retention sweep already running on another worker, skipping")
		return nil
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(hashtext('sf_historical_retention_sweep'))`)
	}()

	// 1. Tenant Backup Retention per active RT (uses tenant_retention_configs or safe defaults: 60 days / 10 sets).
	rows, err := w.repo.DB().QueryContext(ctx, `
		SELECT r.id::text,
		       COALESCE(trc.retention_days, 60),
		       COALESCE(trc.max_backup_sets, 10)
		FROM rts r
		LEFT JOIN tenant_retention_configs trc ON trc.rt_id = r.id
		WHERE r.is_active = true
	`)
	if err == nil {
		type rtRet struct {
			id      string
			days    int
			maxSets int
		}
		var targets []rtRet
		for rows.Next() {
			var t rtRet
			if scanErr := rows.Scan(&t.id, &t.days, &t.maxSets); scanErr == nil {
				targets = append(targets, t)
			}
		}
		_ = rows.Close()

		for _, t := range targets {
			rep, rErr := w.explorerSvc.EnforceTenantBackupRetention(ctx, t.id, t.days, t.maxSets, nowUTC)
			if rErr != nil {
				slog.Warn("tenant historical retention sweep error", "rt_id", t.id, "error", rErr)
				continue
			}
			if len(rep.DeletedBackupIDs) > 0 || len(rep.FailedBackupIDs) > 0 {
				slog.Info("tenant historical retention sweep completed",
					"rt_id", t.id,
					"deleted", len(rep.DeletedBackupIDs),
					"skipped_pinned", len(rep.SkippedPinnedIDs),
					"skipped_hold", len(rep.SkippedHoldIDs),
					"failed", len(rep.FailedBackupIDs),
				)
			}
		}
	}

	// 2. System Backup Retention (uses system_backup_configs.max_backup_sets or safe default 10, 60 days).
	sysMaxSets := 10
	if bCfg, cfgErr := w.repo.GetSystemBackupConfig(ctx); cfgErr == nil && bCfg.MaxBackupSets != nil && *bCfg.MaxBackupSets > 0 {
		sysMaxSets = *bCfg.MaxBackupSets
	}
	sysRep, sysErr := w.explorerSvc.EnforceSystemBackupRetention(ctx, 60, sysMaxSets, nowUTC)
	if sysErr != nil {
		slog.Warn("system historical retention sweep error", "error", sysErr)
		return sysErr
	}
	if len(sysRep.DeletedBackupIDs) > 0 || len(sysRep.FailedBackupIDs) > 0 {
		slog.Info("system historical retention sweep completed",
			"deleted", len(sysRep.DeletedBackupIDs),
			"skipped_pinned", len(sysRep.SkippedPinnedIDs),
			"skipped_hold", len(sysRep.SkippedHoldIDs),
			"failed", len(sysRep.FailedBackupIDs),
		)
	}
	return nil
}

func shouldRunSchedule(nowWIB time.Time, hhmm string, intervalHours int, lastRun *time.Time) bool {
	if intervalHours <= 0 {
		intervalHours = 24
	}
	interval := time.Duration(intervalHours) * time.Hour
	if lastRun != nil {
		return !nowWIB.Before(lastRun.Add(interval))
	}
	parts := strings.Split(strings.TrimSpace(hhmm), ":")
	if len(parts) != 2 {
		return false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	if h < 0 || h > 23 || m < 0 || m > 59 {
		return false
	}
	scheduled := time.Date(nowWIB.Year(), nowWIB.Month(), nowWIB.Day(), h, m, 0, 0, nowWIB.Location())
	return !nowWIB.Before(scheduled)
}
