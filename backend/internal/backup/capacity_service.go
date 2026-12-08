package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"syscall"
	"time"
)

const bytesPerGB int64 = 1024 * 1024 * 1024

// DiskStatsFunc is injectable for deterministic unit tests.
type DiskStatsFunc func(path string) (totalBytes, freeBytes int64, err error)

type CapacityService struct {
	repo      *Repository
	diskPath  string
	diskStats DiskStatsFunc
}

func NewCapacityService(repo *Repository, diskPath string) *CapacityService {
	if diskPath == "" {
		diskPath = "/"
	}
	return &CapacityService{
		repo:      repo,
		diskPath:  diskPath,
		diskStats: defaultDiskStats,
	}
}

func defaultDiskStats(path string) (int64, int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	total := int64(st.Blocks) * int64(st.Bsize)
	free := int64(st.Bavail) * int64(st.Bsize)
	return total, free, nil
}

// Evaluate computes live capacity status from PostgreSQL config, catalog totals,
// and host disk free space. Never uses placeholder numbers.
func (s *CapacityService) Evaluate(ctx context.Context) (*CapacityStatus, error) {
	cfg, err := s.repo.GetSystemBackupConfig(ctx)
	if err != nil {
		return nil, err
	}
	genCount, impCount, usedBytes, err := s.repo.GetActiveBackupCountsAndBytes(ctx)
	if err != nil {
		return nil, err
	}

	totalDisk, freeDisk, diskErr := s.diskStats(s.diskPath)
	var diskUsedPct float64
	if diskErr == nil && totalDisk > 0 {
		diskUsedPct = math.Round((float64(totalDisk-freeDisk)/float64(totalDisk))*1000) / 10
	}

	setsCounted := genCount
	if cfg.CountImportedTowardSetLimit {
		setsCounted = genCount + impCount
	}

	st := &CapacityStatus{
		Status:                "ok",
		CanCreateBackup:       true,
		CanImportBackup:       true,
		GeneratedSetsUsed:     genCount,
		ImportedSetsCount:     impCount,
		SetsCountedTowardCap:  setsCounted,
		MaxBackupSets:         cfg.MaxBackupSets,
		BackupStorageUsedByte: usedBytes,
		HostDiskTotalBytes:    totalDisk,
		HostDiskFreeBytes:     freeDisk,
		HostDiskUsedPercent:   diskUsedPct,
		MinFreeDiskBytes:      int64(cfg.MinFreeDiskGB) * bytesPerGB,
		WarningThresholdPct:   cfg.WarningThresholdPercent,
		Reasons:               make([]string, 0),
	}

	if cfg.MaxBackupSets != nil && *cfg.MaxBackupSets > 0 {
		st.SetsPercent = math.Round((float64(setsCounted)/float64(*cfg.MaxBackupSets))*1000) / 10
		if setsCounted >= *cfg.MaxBackupSets {
			st.Status = "full"
			st.CanCreateBackup = false
			if cfg.CountImportedTowardSetLimit {
				st.CanImportBackup = false
			}
			st.Reasons = append(st.Reasons, fmt.Sprintf("Jumlah System Backup Sets mencapai batas (%d/%d). Unduh backup lama lalu hapus salinan server atau naikkan batas kapasitas.", setsCounted, *cfg.MaxBackupSets))
		} else if st.SetsPercent >= float64(cfg.WarningThresholdPercent) {
			if st.Status != "full" {
				st.Status = "warning"
			}
			st.Reasons = append(st.Reasons, fmt.Sprintf("Jumlah System Backup Sets mencapai %.1f%% (%d/%d).", st.SetsPercent, setsCounted, *cfg.MaxBackupSets))
		}
	}

	if cfg.MaxBackupStorageGB != nil && *cfg.MaxBackupStorageGB > 0 {
		maxBytes := int64(*cfg.MaxBackupStorageGB) * bytesPerGB
		st.MaxBackupStorageBytes = &maxBytes
		st.StoragePercent = math.Round((float64(usedBytes)/float64(maxBytes))*1000) / 10
		if usedBytes >= maxBytes {
			st.Status = "full"
			st.CanCreateBackup = false
			st.CanImportBackup = false
			st.Reasons = append(st.Reasons, fmt.Sprintf("Total penyimpanan System Backup mencapai batas (%.2f / %d GB).", float64(usedBytes)/float64(bytesPerGB), *cfg.MaxBackupStorageGB))
		} else if st.StoragePercent >= float64(cfg.WarningThresholdPercent) {
			if st.Status != "full" {
				st.Status = "warning"
			}
			st.Reasons = append(st.Reasons, fmt.Sprintf("Total penyimpanan System Backup mencapai %.1f%% (%.2f / %d GB).", st.StoragePercent, float64(usedBytes)/float64(bytesPerGB), *cfg.MaxBackupStorageGB))
		}
	}

	if diskErr != nil || totalDisk <= 0 || freeDisk < 0 || freeDisk > totalDisk {
		st.Status = "warning"
		st.CanCreateBackup = false
		st.CanImportBackup = false
		st.Reasons = append(st.Reasons, "Kapasitas disk server tidak dapat diverifikasi; pembuatan dan impor backup dinonaktifkan sementara.")
	} else {
		if freeDisk < st.MinFreeDiskBytes {
			st.Status = "full"
			st.CanCreateBackup = false
			st.CanImportBackup = false
			st.Reasons = append(st.Reasons, fmt.Sprintf("Sisa disk server di bawah batas aman (%.2f GB tersisa, minimum %d GB).", float64(freeDisk)/float64(bytesPerGB), cfg.MinFreeDiskGB))
		} else if diskUsedPct >= float64(cfg.WarningThresholdPercent) {
			if st.Status != "full" {
				st.Status = "warning"
			}
			st.Reasons = append(st.Reasons, fmt.Sprintf("Penggunaan disk server mencapai %.1f%% (%.2f GB tersisa).", diskUsedPct, float64(freeDisk)/float64(bytesPerGB)))
		}
	}

	return st, nil
}

// NotifySuperAdminsIfThresholdCrossed writes deduplicated alerts to notification_logs
// (rt_id = NULL, rw_id = NULL) for all active super_admin users when capacity is warning or full.
func (s *CapacityService) NotifySuperAdminsIfThresholdCrossed(ctx context.Context, st *CapacityStatus) {
	if st == nil || st.Status == "ok" {
		return
	}
	eventType := "system_backup_capacity_warning"
	title := "Peringatan Kapasitas System Backup"
	if st.Status == "full" {
		eventType = "system_backup_capacity_full"
		title = "Kapasitas System Backup Penuh — Backup Baru Ditahan"
	}
	body := "Kapasitas System Backup mendekati batas. Silakan unduh backup lama ke komputer lokal lalu kelola ruang server."
	if len(st.Reasons) > 0 {
		body = st.Reasons[0]
	}

	rows, err := s.repo.DB().QueryContext(ctx, `
		SELECT id::text FROM users WHERE system_role = 'super_admin' AND is_active = true
	`)
	if err != nil {
		return
	}
	defer rows.Close()

	dateKey := time.Now().UTC().Format("2006-01-02")
	payload, _ := json.Marshal(map[string]any{
		"status":                    st.Status,
		"generated_sets_used":       st.GeneratedSetsUsed,
		"imported_sets_count":       st.ImportedSetsCount,
		"sets_percent":              st.SetsPercent,
		"storage_percent":           st.StoragePercent,
		"backup_storage_used_bytes": st.BackupStorageUsedByte,
		"host_disk_free_bytes":      st.HostDiskFreeBytes,
	})

	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			continue
		}
		dedupKey := fmt.Sprintf("backup_cap:%s:%s:%s", st.Status, dateKey, uid)
		_, _ = s.repo.DB().ExecContext(ctx, `
			INSERT INTO notification_logs (rt_id, rw_id, user_id, event_type, dedup_key, title, body, payload, status)
			VALUES (NULL, NULL, $1::uuid, $2, $3, $4, $5, $6, 'SENT')
			ON CONFLICT (dedup_key) DO NOTHING
		`, uid, eventType, dedupKey, title, body, payload)
	}
}
