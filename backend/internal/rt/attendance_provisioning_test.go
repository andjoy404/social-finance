package rt

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"social-finance/internal/testutil"
)

func TestCreateRT_AutomaticallyProvisionsAttendanceMethodConfig(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()

	u1, u2 := uuid.New(), uuid.New()
	rw1 := 200000 + int(u1[0])*1000 + int(u1[1])*10 + int(u1[2]%10)
	rw2 := 600000 + int(u2[0])*1000 + int(u2[1])*10 + int(u2[2]%10)

	// 1. Create RT A via rt.Create and verify attendance_method_configs row is atomically provisioned.
	tx1, err := pool.BeginTx(ctx)
	if err != nil {
		t.Fatalf("begin tx1: %v", err)
	}
	strPtr := func(s string) *string { return &s }
	rtA, err := Create(ctx, tx1, CreateRTInput{
		Name:     "RT Provision A " + u1.String()[:6],
		RW:       rw1,
		RT:       u1.String()[:6],
		Address:  strPtr("Jl. Uji A"),
		HeadName: strPtr("Ketua A"),
	})
	if err != nil {
		_ = tx1.Rollback()
		t.Fatalf("Create RT A: %v", err)
	}
	if err := tx1.Commit(); err != nil {
		t.Fatalf("commit tx1: %v", err)
	}

	var activeMethod string
	var maxAcc int
	if err := pool.Raw().QueryRowContext(ctx, `
		SELECT active_method, max_gps_accuracy_meters
		FROM attendance_method_configs
		WHERE rt_id = $1
	`, rtA.ID).Scan(&activeMethod, &maxAcc); err != nil {
		t.Fatalf("expected auto-provisioned attendance_method_configs for RT A: %v", err)
	}
	if activeMethod != "qr_code" || maxAcc != 10 {
		t.Fatalf("unexpected default config for RT A: method=%s maxAcc=%d", activeMethod, maxAcc)
	}

	// 2. Repeated provisioning is idempotent and creates zero duplicates.
	if _, err := pool.Raw().ExecContext(ctx, `
		INSERT INTO attendance_method_configs (rt_id, active_method, max_gps_accuracy_meters)
		VALUES ($1, 'qr_code', 10)
		ON CONFLICT (rt_id) DO NOTHING
	`, rtA.ID); err != nil {
		t.Fatalf("repeated provisioning failed: %v", err)
	}
	var cnt int
	if err := pool.Raw().QueryRowContext(ctx, `SELECT COUNT(*) FROM attendance_method_configs WHERE rt_id = $1`, rtA.ID).Scan(&cnt); err != nil {
		t.Fatalf("count configs: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("expected exactly 1 config row for RT A, got %d", cnt)
	}

	// 3. Creating RT B does not affect RT A's config.
	if _, err := pool.Raw().ExecContext(ctx, `
		UPDATE attendance_method_configs SET max_gps_accuracy_meters = 25 WHERE rt_id = $1
	`, rtA.ID); err != nil {
		t.Fatalf("update RT A config: %v", err)
	}
	tx2, err := pool.BeginTx(ctx)
	if err != nil {
		t.Fatalf("begin tx2: %v", err)
	}
	rtB, err := Create(ctx, tx2, CreateRTInput{
		Name:     "RT Provision B " + u2.String()[:6],
		RW:       rw2,
		RT:       u2.String()[:6],
		Address:  strPtr("Jl. Uji B"),
		HeadName: strPtr("Ketua B"),
	})
	if err != nil {
		_ = tx2.Rollback()
		t.Fatalf("Create RT B: %v", err)
	}
	if err := tx2.Commit(); err != nil {
		t.Fatalf("commit tx2: %v", err)
	}

	var rtAAcc, rtBAcc int
	_ = pool.Raw().QueryRowContext(ctx, `SELECT max_gps_accuracy_meters FROM attendance_method_configs WHERE rt_id = $1`, rtA.ID).Scan(&rtAAcc)
	_ = pool.Raw().QueryRowContext(ctx, `SELECT max_gps_accuracy_meters FROM attendance_method_configs WHERE rt_id = $1`, rtB.ID).Scan(&rtBAcc)
	if rtAAcc != 25 || rtBAcc != 10 {
		t.Fatalf("expected RT A unaffected (25) and RT B default (10), got RT A=%d RT B=%d", rtAAcc, rtBAcc)
	}

	// 4. Transaction rollback leaves neither half-created RT nor orphan attendance_method_configs row.
	u3 := uuid.New()
	rw3 := 700000 + int(u3[0])*1000 + int(u3[1])*10 + int(u3[2]%10)
	tx3, err := pool.BeginTx(ctx)
	if err != nil {
		t.Fatalf("begin tx3: %v", err)
	}
	rtC, err := Create(ctx, tx3, CreateRTInput{
		Name:     "RT Rollback C " + u3.String()[:6],
		RW:       rw3,
		RT:       u3.String()[:6],
		Address:  strPtr("Jl. Uji C"),
		HeadName: strPtr("Ketua C"),
	})
	if err != nil {
		_ = tx3.Rollback()
		t.Fatalf("Create RT C before rollback: %v", err)
	}
	if err := tx3.Rollback(); err != nil {
		t.Fatalf("rollback tx3: %v", err)
	}

	var rtCCount, cfgCCount int
	_ = pool.Raw().QueryRowContext(ctx, `SELECT COUNT(*) FROM rts WHERE id = $1`, rtC.ID).Scan(&rtCCount)
	_ = pool.Raw().QueryRowContext(ctx, `SELECT COUNT(*) FROM attendance_method_configs WHERE rt_id = $1`, rtC.ID).Scan(&cfgCCount)
	if rtCCount != 0 || cfgCCount != 0 {
		t.Fatalf("expected zero RT and zero config after rollback, got rt=%d cfg=%d", rtCCount, cfgCCount)
	}
}
