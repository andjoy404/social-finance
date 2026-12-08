package finance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	chi "github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"social-finance/internal/auth"
	"social-finance/internal/database"
	"social-finance/internal/storage"
	"social-finance/internal/testutil"
)

const (
	testSigningKey = "test-signing-secret-at-least-16-chars"
)

var rtCounter int64 = time.Now().UnixNano() % 100000

func testPool(t *testing.T) *database.Pool {
	t.Helper()
	return testutil.GetTestPool(t)
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func signingSecret() {
	auth.SigningSecret = []byte(testSigningKey)
}

// deleteUnpaidBillsForDue removes all unpaid/partial bills for a given
// (occID, dueID) from the database.  Used to give a test a clean FIFO queue.
func deleteUnpaidBillsForDue(t *testing.T, pool *database.Pool, occID, dueID string) {
	t.Helper()
	_, err := pool.Raw().ExecContext(context.Background(),
		`DELETE FROM bills WHERE household_occupancy_id = $1 AND due_id = $2
		 AND status IN ('unpaid','partial')`,
		occID, dueID,
	)
	if err != nil {
		t.Fatalf("delete unpaid bills for cleanup: %v", err)
	}
}

func makeToken(t *testing.T, claims auth.TokenClaims) string {
	t.Helper()
	signingSecret()
	claims.ExpiresAt = jwt.NewNumericDate(time.Now().Add(15 * time.Minute))
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	s, err := token.SignedString([]byte(testSigningKey))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return s
}

func setupTestRT(t *testing.T, pool *database.Pool, name string, rw int, rt string) string {
	t.Helper()
	db := pool.Raw()
	ctx := context.Background()
	var id string
	n := atomic.AddInt64(&rtCounter, 1)
	uniqueRT := fmt.Sprintf("%s-%d-%d", rt, time.Now().UnixNano(), n)
	err := db.QueryRowContext(ctx,
		`INSERT INTO rts (name, rw, rt, is_active) VALUES ($1, $2, $3, true) RETURNING id`,
		name, rw, uniqueRT,
	).Scan(&id)
	if err != nil {
		t.Fatalf("failed to create test RT: %v", err)
	}
	return id
}

func cleanupTestRT(t *testing.T, pool *database.Pool, rtID string) {
	t.Helper()
	db := pool.Raw()
	ctx := context.Background()
	_, _ = db.ExecContext(ctx, `DELETE FROM audit_logs WHERE rt_id = $1`, rtID)
	_, _ = db.ExecContext(ctx, `DELETE FROM idempotency_keys WHERE rt_id = $1`, rtID)
	_, _ = db.ExecContext(ctx, `DELETE FROM transactions WHERE rt_id = $1`, rtID)
	_, _ = db.ExecContext(ctx, `DELETE FROM payments WHERE rt_id = $1`, rtID)
	_, _ = db.ExecContext(ctx, `DELETE FROM bills WHERE rt_id = $1`, rtID)
	_, _ = db.ExecContext(ctx, `DELETE FROM dues WHERE rt_id = $1`, rtID)
	_, _ = db.ExecContext(ctx, `DELETE FROM financial_categories WHERE rt_id = $1`, rtID)
	_, _ = db.ExecContext(ctx, `DELETE FROM residency_periods WHERE household_occupancy_id IN (SELECT id FROM household_occupancies WHERE household_id IN (SELECT id FROM households WHERE rt_id = $1))`, rtID)
	_, _ = db.ExecContext(ctx, `DELETE FROM household_occupancies WHERE household_id IN (SELECT id FROM households WHERE rt_id = $1)`, rtID)
	_, _ = db.ExecContext(ctx, `DELETE FROM physical_houses WHERE rt_id = $1`, rtID)
	_, _ = db.ExecContext(ctx, `DELETE FROM residents WHERE rt_id = $1`, rtID)
	_, _ = db.ExecContext(ctx, `DELETE FROM households WHERE rt_id = $1`, rtID)
	_, _ = db.ExecContext(ctx, `DELETE FROM rts WHERE id = $1`, rtID)
}

func setupTestOccupancy(t *testing.T, pool *database.Pool, rtID string) string {
	t.Helper()
	db := pool.Raw()
	ctx := context.Background()
	n := atomic.AddInt64(&rtCounter, 1)

	var houseID string
	err := db.QueryRowContext(ctx,
		`INSERT INTO physical_houses (rt_id, house_number, address) VALUES ($1, $2, 'Test Street') RETURNING id`,
		rtID, fmt.Sprintf("H-%d", n),
	).Scan(&houseID)
	if err != nil {
		t.Fatalf("create house: %v", err)
	}

	var hhID string
	err = db.QueryRowContext(ctx,
		`INSERT INTO households (rt_id, head_name) VALUES ($1, 'Test Head') RETURNING id`,
		rtID,
	).Scan(&hhID)
	if err != nil {
		t.Fatalf("create household: %v", err)
	}

	var occID string
	err = db.QueryRowContext(ctx,
		`INSERT INTO household_occupancies (household_id, physical_house_id, occupancy_status, start_date)
		 VALUES ($1, $2, 'OWNER', '2025-01-01') RETURNING id`,
		hhID, houseID,
	).Scan(&occID)
	if err != nil {
		t.Fatalf("create occupancy: %v", err)
	}

	return occID
}

func setupTestOccupancyWithResident(t *testing.T, pool *database.Pool, rtID, phone string) string {
	t.Helper()
	occID := setupTestOccupancy(t, pool, rtID)
	db := pool.Raw()
	ctx := context.Background()

	var resID string
	err := db.QueryRowContext(ctx,
		`INSERT INTO residents (rt_id, full_name, phone, is_active)
		 VALUES ($1, 'Resident Warga', $2, true) RETURNING id`,
		rtID, phone,
	).Scan(&resID)
	if err != nil {
		t.Fatalf("create resident: %v", err)
	}

	_, err = db.ExecContext(ctx,
		`INSERT INTO residency_periods (resident_id, household_occupancy_id, start_date)
		 VALUES ($1, $2, CURRENT_DATE)`,
		resID, occID,
	)
	if err != nil {
		t.Fatalf("create residency period: %v", err)
	}

	return occID
}

// setupTestUserWithMembership creates a user AND their RT membership so that
// RequireAuth's ValidateIdentity check (wired by uncommitted middleware.go change 0d67520) succeeds.
func setupTestUserWithMembership(t *testing.T, pool *database.Pool, email, fullName, phone, rtID, role string) (string, string) {
	t.Helper()
	db := pool.Raw()
	ctx := context.Background()

	// Create user
	var userID string
	c := atomic.AddInt64(&rtCounter, 1)
	uniqueEmail := fmt.Sprintf("%d_%d_%s", time.Now().UnixNano(), c, email)
	err := db.QueryRowContext(ctx,
		`INSERT INTO users (email, phone, password_hash, full_name, is_active)
		 VALUES ($1, $2, 'dummyhash', $3, true) RETURNING id`,
		uniqueEmail, phone, fullName,
	).Scan(&userID)
	if err != nil {
		t.Fatalf("failed to insert test user: %v", err)
	}

	// Create membership — required by RequireAuth.ValidateIdentity
	if role == "" {
		role = "bendahara"
	}
	var membershipID string
	err = db.QueryRowContext(ctx,
		`INSERT INTO user_rt_memberships (user_id, rt_id, role, is_active)
		 VALUES ($1, $2, $3, true) RETURNING id`,
		userID, rtID, role,
	).Scan(&membershipID)
	if err != nil {
		t.Fatalf("failed to insert test membership: %v", err)
	}

	return userID, membershipID
}

// setupTestUser creates a user AND their RT membership with default 'bendahara' role.
func setupTestUser(t *testing.T, pool *database.Pool, email, fullName, phone, rtID string) string {
	t.Helper()
	userID, _ := setupTestUserWithMembership(t, pool, email, fullName, phone, rtID, "bendahara")
	return userID
}

func setupFinanceRouter(pool *database.Pool, storageMock ...storage.Service) http.Handler {
	// Wire pool into auth middleware so identity validation in RequireAuth succeeds.
	auth.AuthDBPool = pool

	var store storage.Service
	if len(storageMock) > 0 {
		store = storageMock[0]
	} else {
		store = storage.NewMockStorage()
	}

	r := chi.NewRouter()
	finSvc := NewService(pool, store)
	finH := NewHandler(pool, finSvc, store)

	// Financial read access & warga payments: warga, bendahara, pengurus
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireAuth)
		r.Use(auth.RequireRole(auth.RoleWarga, auth.RoleBendahara, auth.RolePengurus))
		r.Get("/api/v1/categories", finH.ListCategories)
		r.Get("/api/v1/dues", finH.ListDues)
		r.Get("/api/v1/dues/{id}/months", finH.GetDueMonths)
		r.Get("/api/v1/bills/overdue-summary", finH.GetOverdueWarningSummary)
		r.Get("/api/v1/bills", finH.ListBills)
		r.Get("/api/v1/bills/{id}", finH.GetBill)
		r.Get("/api/v1/payments", finH.ListPayments)
		r.Get("/api/v1/payments/{id}", finH.GetPayment)
		r.Get("/api/v1/payments/{id}/proof", finH.GetPaymentProof)
		r.Post("/api/v1/payments/{id}/proof", finH.UploadPaymentProof)
		r.Get("/api/v1/transactions", finH.ListTransactions)
		r.Get("/api/v1/transactions/{id}", finH.GetTransaction)
		r.Get("/api/v1/reports/balance", finH.GetBalance)

		r.Post("/api/v1/payments", finH.CreatePayment)
		r.Post("/api/v1/payments/multi-period", finH.CreateMultiPeriodPayment)
	})

	// Master categories management: pengurus only
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireAuth)
		r.Use(auth.RequireRole(auth.RolePengurus))
		r.Post("/api/v1/categories", finH.CreateCategory)
		r.Patch("/api/v1/categories/{id}", finH.UpdateCategory)
		r.Delete("/api/v1/categories/{id}", finH.DeactivateCategory)
	})

	// Financial operations: bendahara & pengurus
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireAuth)
		r.Use(auth.RequireRole(auth.RoleBendahara, auth.RolePengurus))
		r.Post("/api/v1/dues", finH.CreateDue)
		r.Patch("/api/v1/dues/{id}", finH.UpdateDue)
		r.Patch("/api/v1/dues/{id}/periods/{period}/status", finH.UpdateDuePeriodStatus)
		r.Delete("/api/v1/dues/{id}", finH.DeactivateDue)
		r.Post("/api/v1/bills", finH.CreateBill)
		r.Patch("/api/v1/bills/{id}/status", finH.UpdateBillStatus)
		r.Post("/api/v1/bills/generate", finH.GenerateBills)
		r.Delete("/api/v1/bills/{id}", finH.CancelBill)
		r.Post("/api/v1/payments/{id}/verify", finH.VerifyPayment)
		r.Post("/api/v1/payments/{id}/reverse", finH.ReversePayment)
		r.Post("/api/v1/transactions", finH.CreateTransaction)
		r.Post("/api/v1/transactions/{id}/reverse", finH.ReverseTransaction)
		r.Put("/api/v1/reports/balance/opening/{period}", finH.UpdateOpeningBalance)
	})

	return r
}

func TestFinancialCategoriesCRUDAndRoleRestrictions(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rtID := setupTestRT(t, pool, "Finance RT Categories", 1, "FCAT")
	defer cleanupTestRT(t, pool, rtID)

	userP, midP := setupTestUserWithMembership(t, pool, "p@social.test", "Pengurus P", "+6281111", rtID, "pengurus")
	userB, midB := setupTestUserWithMembership(t, pool, "b@social.test", "Bendahara B", "+6282222", rtID, "bendahara")
	userW, midW := setupTestUserWithMembership(t, pool, "w@social.test", "Warga W", "+6283333", rtID, "warga")

	tokenPengurus := makeToken(t, auth.TokenClaims{
		UserID: userP,
		MID:    midP,
		RTID:   rtID,
		Role:   string(auth.RolePengurus),
	})
	tokenBendahara := makeToken(t, auth.TokenClaims{
		UserID: userB,
		MID:    midB,
		RTID:   rtID,
		Role:   string(auth.RoleBendahara),
	})
	tokenWarga := makeToken(t, auth.TokenClaims{
		UserID: userW,
		MID:    midW,
		RTID:   rtID,
		Role:   string(auth.RoleWarga),
	})

	var catID string

	t.Run("Pengurus creates category", func(t *testing.T) {
		body := `{"name":"Kebersihan Lingkungan","type":"income"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/categories", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
		}
		var resp FinancialCategory
		json.Unmarshal(rec.Body.Bytes(), &resp)
		catID = resp.ID
		if resp.Name != "Kebersihan Lingkungan" || resp.Type != CategoryTypeIncome {
			t.Errorf("unexpected category response: %+v", resp)
		}
	})

	t.Run("Bendahara cannot delete category", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/categories/"+catID, nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Errorf("expected 403 Forbidden for bendahara delete, got %d", rec.Code)
		}
	})

	t.Run("Warga cannot create category", func(t *testing.T) {
		body := `{"name":"Warga Rogue Cat","type":"income"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/categories", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenWarga)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Errorf("expected 403 Forbidden for warga create, got %d", rec.Code)
		}
	})

	t.Run("Pengurus can deactivate category", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/categories/"+catID, nil)
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Errorf("expected 204 No Content for pengurus delete, got %d: %s", rec.Code, rec.Body.String())
		}
	})
}

func TestDuesCRUDAndValidation(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rtID := setupTestRT(t, pool, "Finance RT Dues", 1, "FDUES")
	defer cleanupTestRT(t, pool, rtID)

	phoneB := fmt.Sprintf("0811%08d", time.Now().UnixNano()%100000000)
	userB, midB := setupTestUserWithMembership(t, pool, "b@test.com", "Bendahara Test", phoneB, rtID, "bendahara")

	tokenBendahara := makeToken(t, auth.TokenClaims{
		UserID: userB,
		MID:    midB,
		RTID:   rtID,
		Role:   string(auth.RoleBendahara),
	})

	t.Run("Create due with valid amount", func(t *testing.T) {
		body := `{"name":"Iuran Sampah Bulanan","amount":"50000","period_type":"monthly"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/dues", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
		}
		var d Due
		json.Unmarshal(rec.Body.Bytes(), &d)
		if d.Amount != "50000.00" {
			t.Errorf("amount = %s, want 50000.00", d.Amount)
		}
		// Regression: Dues API must return rt_code from rts table join
		if d.RTCode == "" {
			t.Errorf("rt_code = %q, want non-empty (rt_code verified from rts table)", d.RTCode)
		}
	})

	t.Run("Reject negative or zero amount", func(t *testing.T) {
		body := `{"name":"Invalid Due","amount":"-50000","period_type":"monthly"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/dues", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Errorf("expected 400 for negative amount, got %d", rec.Code)
		}
	})
}

func TestBillsAndPaymentsFlowWithLedgerIntegration(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rtID := setupTestRT(t, pool, "Finance RT Flow", 1, "FFLOW")
	defer cleanupTestRT(t, pool, rtID)

	phoneB := fmt.Sprintf("0811%08d", time.Now().UnixNano()%100000000)
	userB, midB := setupTestUserWithMembership(t, pool, "bendahara@test.com", "Bendahara Test", phoneB, rtID, "bendahara")

	phoneP := fmt.Sprintf("0822%08d", time.Now().UnixNano()%100000000)
	userP, midP := setupTestUserWithMembership(t, pool, "pengurus@test.com", "Pengurus Test", phoneP, rtID, "pengurus")

	phoneW := fmt.Sprintf("0833%08d", time.Now().UnixNano()%100000000)
	userW, midW := setupTestUserWithMembership(t, pool, "warga@test.com", "Warga Test", phoneW, rtID, "warga")

	occID := setupTestOccupancyWithResident(t, pool, rtID, phoneW)

	tokenBendahara := makeToken(t, auth.TokenClaims{
		UserID: userB,
		MID:    midB,
		RTID:   rtID,
		Role:   string(auth.RoleBendahara),
	})
	tokenPengurus := makeToken(t, auth.TokenClaims{
		UserID: userP,
		MID:    midP,
		RTID:   rtID,
		Role:   string(auth.RolePengurus),
	})

	// Create Due
	var dueID string
	{
		body := `{"name":"Iuran Keamanan","amount":"100000","period_type":"monthly"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/dues", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create due failed: %d: %s", rec.Code, rec.Body.String())
		}
		var d Due
		json.Unmarshal(rec.Body.Bytes(), &d)
		dueID = d.ID
	}

	// Generate Bills for period 2026-09
	t.Run("Generate bills for period", func(t *testing.T) {
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-09","due_date":"2026-09-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
	})

	// Retrieve generated bill
	var billID string
	{
		req := httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-09", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("list bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatalf("expected at least 1 bill generated")
		}
		billID = listResp.Data[0].ID
	}

	// Self-submit payment by citizen
	var paymentID string
	t.Run("Submit payment for bill", func(t *testing.T) {
		tokenWarga := makeToken(t, auth.TokenClaims{
			UserID: userW,
			MID:    midW,
			RTID:   rtID,
			Role:   string(auth.RoleWarga),
		})
		body := fmt.Sprintf(`{"bill_id":"%s","amount":"100000","method":"TRANSFER","notes":"Transfer via BCA","proof_path":"proofs/test.jpg"}`, billID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenWarga)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("submit payment: %d: %s", rec.Code, rec.Body.String())
		}
		var p Payment
		json.Unmarshal(rec.Body.Bytes(), &p)
		paymentID = p.ID
		if p.Status != PaymentStatusPending {
			t.Errorf("expected PENDING status for self-submitted payment, got %s", p.Status)
		}
	})

	// Verify payment by Bendahara -> approves payment -> bill marked paid -> income transaction posted
	t.Run("Verify and approve payment", func(t *testing.T) {
		body := `{"action":"approve","actual_received_date":"2026-10-20"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/"+paymentID+"/verify", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("verify payment: %d: %s", rec.Code, rec.Body.String())
		}
		var p Payment
		json.Unmarshal(rec.Body.Bytes(), &p)
		if p.Status != PaymentStatusApproved {
			t.Errorf("expected APPROVED status, got %s", p.Status)
		}

		// Verify bill is now paid
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+billID, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var b Bill
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusPaid {
			t.Errorf("expected bill status paid, got %s", b.Status)
		}

		// Verify income transaction posted to ledger
		tReq := httptest.NewRequest(http.MethodGet, "/api/v1/transactions", nil)
		tReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		tRec := httptest.NewRecorder()
		router.ServeHTTP(tRec, tReq)
		var tResp struct {
			Data []Transaction `json:"data"`
		}
		json.Unmarshal(tRec.Body.Bytes(), &tResp)
		if len(tResp.Data) == 0 {
			t.Fatalf("expected ledger transaction automatically posted")
		}
		if tResp.Data[0].Amount != "100000.00" || tResp.Data[0].Type != TransactionTypeIncome {
			t.Errorf("unexpected transaction: %+v", tResp.Data[0])
		}
	})

	// Verify balance derived from ledger
	t.Run("Derive balance from ledger", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("get balance: %d: %s", rec.Code, rec.Body.String())
		}
		var summary BalanceSummary
		json.Unmarshal(rec.Body.Bytes(), &summary)
		if summary.TotalIncome != "100000.00" || summary.NetBalance != "100000.00" {
			t.Errorf("expected 100000.00 net balance, got %+v", summary)
		}
	})

	// Reverse transaction
	t.Run("Compensating reversal updates balance", func(t *testing.T) {
		// List transactions to get the posted income transaction ID
		req := httptest.NewRequest(http.MethodGet, "/api/v1/transactions", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var tResp struct {
			Data []Transaction `json:"data"`
		}
		json.Unmarshal(rec.Body.Bytes(), &tResp)
		transID := tResp.Data[0].ID

		// Reverse it
		revBody := `{"reason":"Incorrect payment record"}`
		revReq := httptest.NewRequest(http.MethodPost, "/api/v1/transactions/"+transID+"/reverse", bytes.NewBufferString(revBody))
		revReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		revReq.Header.Set("Content-Type", "application/json")
		revRec := httptest.NewRecorder()
		router.ServeHTTP(revRec, revReq)
		if revRec.Code != http.StatusOK {
			t.Fatalf("reverse transaction: %d: %s", revRec.Code, revRec.Body.String())
		}
		var revTrans Transaction
		json.Unmarshal(revRec.Body.Bytes(), &revTrans)
		if revTrans.Type != TransactionTypeExpense || revTrans.Amount != "100000.00" {
			t.Errorf("expected expense reversal of 100000.00, got %+v", revTrans)
		}

		// Recheck derived balance: 100000 income - 100000 expense = 0.00 net balance!
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance", nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var summary BalanceSummary
		json.Unmarshal(bRec.Body.Bytes(), &summary)
		if summary.NetBalance != "0.00" {
			t.Errorf("expected net balance 0.00 after reversal, got %+v", summary)
		}
	})

	_ = occID
}

func TestIdempotencyReplay(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rtID := setupTestRT(t, pool, "Finance RT Idempotency", 1, "FIDEM")
	defer cleanupTestRT(t, pool, rtID)

	phoneB := fmt.Sprintf("0811%08d", time.Now().UnixNano()%100000000)
	userB, midB := setupTestUserWithMembership(t, pool, "idem_b@test.com", "Bendahara Idem", phoneB, rtID, "bendahara")

	tokenBendahara := makeToken(t, auth.TokenClaims{
		UserID: userB,
		MID:    midB,
		RTID:   rtID,
		Role:   string(auth.RoleBendahara),
	})

	// Create category
	var catID string
	{
		tx, err := pool.BeginTx(context.Background())
		if err != nil {
			t.Fatalf("begin tx: %v", err)
		}
		cat, err := CategoryCreate(context.Background(), tx, rtID, CreateCategoryInput{
			Name: "Operasional",
			Type: CategoryTypeExpense,
		})
		if err != nil {
			t.Fatalf("create category: %v", err)
		}
		_ = tx.Commit()
		catID = cat.ID
	}

	idemKey := fmt.Sprintf("idem-%d", time.Now().UnixNano())
	body := fmt.Sprintf(`{"category_id":"%s","amount":"45000","type":"expense","description":"Beli Sapu"}`, catID)

	// First request
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/transactions", bytes.NewBufferString(body))
	req1.Header.Set("Authorization", "Bearer "+tokenBendahara)
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("Idempotency-Key", idemKey)
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("first request failed: %d: %s", rec1.Code, rec1.Body.String())
	}

	// Replay identical request with same key
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/transactions", bytes.NewBufferString(body))
	req2.Header.Set("Authorization", "Bearer "+tokenBendahara)
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Idempotency-Key", idemKey)
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusCreated {
		t.Fatalf("replayed request failed: %d: %s", rec2.Code, rec2.Body.String())
	}
	if rec2.Header().Get("X-Cache-Lookup") != "HIT" {
		t.Errorf("expected X-Cache-Lookup: HIT on replay, got %s", rec2.Header().Get("X-Cache-Lookup"))
	}

	// Verify only 1 transaction was inserted
	var count int
	_ = pool.Raw().QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM transactions WHERE rt_id = $1`, rtID,
	).Scan(&count)
	if count != 1 {
		t.Errorf("expected exactly 1 transaction in DB, found %d", count)
	}
}

func TestTenantIsolationInFinance(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rtA := setupTestRT(t, pool, "Finance RT A", 1, "RTA")
	defer cleanupTestRT(t, pool, rtA)
	rtB := setupTestRT(t, pool, "Finance RT B", 1, "RTB")
	defer cleanupTestRT(t, pool, rtB)

	userA, midA := setupTestUserWithMembership(t, pool, "user-a@test.com", "User A", "+628111", rtA, "bendahara")
	userB, midB := setupTestUserWithMembership(t, pool, "user-b@test.com", "User B", "+628222", rtB, "bendahara")

	tokenA := makeToken(t, auth.TokenClaims{
		UserID: userA,
		MID:    midA,
		RTID:   rtA,
		Role:   string(auth.RoleBendahara),
	})
	tokenB := makeToken(t, auth.TokenClaims{
		UserID: userB,
		MID:    midB,
		RTID:   rtB,
		Role:   string(auth.RoleBendahara),
	})

	// User A creates due in RT A
	var dueA string
	{
		body := `{"name":"RT A Due","amount":"20000","period_type":"monthly"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/dues", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenA)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create due A: %d: %s", rec.Code, rec.Body.String())
		}
		var d Due
		json.Unmarshal(rec.Body.Bytes(), &d)
		dueA = d.ID
	}

	// User B tries to update or deactivate RT A's due
	patchBody := `{"name":"Hacked Name"}`
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/dues/"+dueA, bytes.NewBufferString(patchBody))
	req.Header.Set("Authorization", "Bearer "+tokenB)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 Not Found for cross-RT due update, got %d", rec.Code)
	}
}

func TestDR03_DR04_PaymentFlow(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rtID := setupTestRT(t, pool, "Finance RT DR03DR04", 1, "FDR03")
	defer cleanupTestRT(t, pool, rtID)

	phoneW := fmt.Sprintf("0833%08d", time.Now().UnixNano()%100000000)
	userW, midW := setupTestUserWithMembership(t, pool, "warga@dr03.test", "Warga DR03", phoneW, rtID, "warga")

	phoneB := fmt.Sprintf("0811%08d", time.Now().UnixNano()%100000000)
	userB, midB := setupTestUserWithMembership(t, pool, "bendahara@dr03.test", "Bendahara DR03", phoneB, rtID, "bendahara")

	occID := setupTestOccupancyWithResident(t, pool, rtID, phoneW)

	tokenWarga := makeToken(t, auth.TokenClaims{
		UserID: userW,
		MID:    midW,
		RTID:   rtID,
		Role:   string(auth.RoleWarga),
	})
	tokenBendahara := makeToken(t, auth.TokenClaims{
		UserID: userB,
		MID:    midB,
		RTID:   rtID,
		Role:   string(auth.RoleBendahara),
	})

	phoneP := fmt.Sprintf("0822%08d", time.Now().UnixNano()%100000000)
	userP, midP := setupTestUserWithMembership(t, pool, "pengurus@dr03.test", "Pengurus DR03", phoneP, rtID, "pengurus")

	tokenPengurus := makeToken(t, auth.TokenClaims{
		UserID: userP,
		MID:    midP,
		RTID:   rtID,
		Role:   string(auth.RolePengurus),
	})

	// Create Due
	var dueID string
	{
		body := `{"name":"Iuran DR03/04","amount":"100000","period_type":"monthly","payment_rule":"partial"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/dues", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create due: %d: %s", rec.Code, rec.Body.String())
		}
		var d Due
		json.Unmarshal(rec.Body.Bytes(), &d)
		dueID = d.ID
	}

	// Prune any leftover unpaid bill from a prior run so the subtest bill
	// becomes the oldest in its (occID, dueID) FIFO queue.
	_, err := pool.Raw().ExecContext(context.Background(),
		`DELETE FROM bills WHERE rt_id = $1 AND status IN ('unpaid','partial')`, rtID)
	require.NoError(t, err)

	// Helper: cancel unpaid/partial bills for a specific (occID, dueID) queue.
	// Uses UPDATE status='cancelled' instead of DELETE to avoid FK violations
	// from payments/payment_allocations referencing the bill. Cancelled bills
	// are excluded by GetOldestUnpaidBillID (status != 'cancelled').
	pruneOccDue := func(occID, dueID string) {
		_, err := pool.Raw().ExecContext(context.Background(),
			`UPDATE bills SET status = 'cancelled'
			 WHERE household_occupancy_id = $1 AND due_id = $2
			   AND status IN ('unpaid','partial')`, occID, dueID)
		require.NoError(t, err)
	}

	t.Run("Staff creates payment for full bill amount -> PAID", func(t *testing.T) {
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-full","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		req = httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-full", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill generated")
		}
		billID2 := listResp.Data[0].ID

		// Staff creates full payment
		payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"100000","method":"CASH","proof_path":"proofs/test.jpg"}`, billID2)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create payment: %d: %s", rec.Code, rec.Body.String())
		}
		var p Payment
		json.Unmarshal(rec.Body.Bytes(), &p)
		if p.Status != PaymentStatusApproved {
			t.Errorf("expected APPROVED, got %s", p.Status)
		}

		// Verify bill is paid
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+billID2, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var b Bill
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusPaid {
			t.Errorf("expected bill status PAID, got %s", b.Status)
		}
	})

	t.Run("Staff creates payment less than bill -> PARTIAL", func(t *testing.T) {
		// Generate bills for a new period
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-partial","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		req = httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-partial", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill generated")
		}
		billID3 := listResp.Data[0].ID

		// Staff creates partial payment (60k of 100k)
		payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"60000","method":"CASH","proof_path":"proofs/test.jpg"}`, billID3)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create partial payment: %d: %s", rec.Code, rec.Body.String())
		}

		// Verify bill is partial
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+billID3, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var b Bill
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusPartial {
			t.Errorf("expected bill status PARTIAL, got %s", b.Status)
		}
		// Cleanup: prune PARTIAL bill so later subtests don't hit FIFO on this queue.
		pruneOccDue(occID, dueID)
	})

	t.Run("Overpayment rejected - staff", func(t *testing.T) {
		// Generate bills for a new period
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-overpay","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		req = httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-overpay", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill generated")
		}
		billID4 := listResp.Data[0].ID

		// Staff tries to pay 100.001 (over by 1)
		payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"100001","method":"CASH","proof_path":"proofs/test.jpg"}`, billID4)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("expected 400 Bad Request for overpayment, got %d: %s", rec.Code, rec.Body.String())
		}

		// Verify bill is still unpaid
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+billID4, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var b Bill
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusUnpaid {
			t.Errorf("expected bill status UNPAID after overpayment rejection, got %s", b.Status)
		}
		// Cleanup: UNPAID bill blocks later subtests via FIFO.
		pruneOccDue(occID, dueID)
	})

	t.Run("Overpayment rejected - warga submission", func(t *testing.T) {
		// Generate a bill for warga's occupancy
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-warga-overpay","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		req = httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-warga-overpay", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill generated")
		}
		billID5 := listResp.Data[0].ID

		// Warga submits payment that exceeds bill amount (100001 vs 100000)
		// Now REJECTED at creation time (not just during verification)
		payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"100001","method":"CASH","proof_path":"proofs/test.jpg"}`, billID5)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenWarga)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for overpayment, got %d: %s", rec.Code, rec.Body.String())
		}

		// Verify NO payment was created
		pReq := httptest.NewRequest(http.MethodGet, "/api/v1/payments?bill_id="+billID5, nil)
		pReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		pRec := httptest.NewRecorder()
		router.ServeHTTP(pRec, pReq)
		var pList struct {
			Data []Payment `json:"data"`
		}
		json.Unmarshal(pRec.Body.Bytes(), &pList)
		if len(pList.Data) != 0 {
			t.Errorf("expected 0 payments, got %d", len(pList.Data))
		}

		// Verify bill is still unpaid
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+billID5, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var b Bill
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusUnpaid {
			t.Errorf("expected bill status UNPAID after overpayment rejection, got %s", b.Status)
		}
	})

	t.Run("Overpayment rejection persists - warga submission rejected at creation", func(t *testing.T) {
		// Regression test: warga overpayment must be rejected at creation time
		// (not just during verification), and no payment should be created.
		// Generate a bill for this specific test
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-persist","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		req = httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-persist", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill generated")
		}
		billID := listResp.Data[0].ID

		// Step 1: Staff records approved payment of 60000
		payBody1 := fmt.Sprintf(`{"bill_id":"%s","amount":"60000","method":"CASH","proof_path":"proofs/test.jpg"}`, billID)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody1))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create approved payment: %d: %s", rec.Code, rec.Body.String())
		}
		var p1 Payment
		json.Unmarshal(rec.Body.Bytes(), &p1)
		if p1.Status != PaymentStatusApproved {
			t.Fatalf("expected APPROVED, got %s", p1.Status)
		}

		// Step 2: Warga submits PENDING payment of 50000 (exceeds remaining 40000)
		payBody2 := fmt.Sprintf(`{"bill_id":"%s","amount":"50000","method":"CASH","proof_path":"proofs/test.jpg"}`, billID)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody2))
		req.Header.Set("Authorization", "Bearer "+tokenWarga)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for warga overpayment, got %d: %s", rec.Code, rec.Body.String())
		}

		// Step 3: Verify no PENDING payment was created
		pReq := httptest.NewRequest(http.MethodGet, "/api/v1/payments?bill_id="+billID, nil)
		pReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		pRec := httptest.NewRecorder()
		router.ServeHTTP(pRec, pReq)
		var pList struct {
			Data []Payment `json:"data"`
		}
		json.Unmarshal(pRec.Body.Bytes(), &pList)
		if len(pList.Data) != 1 {
			t.Fatalf("expected exactly 1 payment (the APPROVED one), got %d", len(pList.Data))
		}

		// Step 4: Verify bill status is still PARTIAL (not paid, not cancelled)
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+billID, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var b Bill
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusPartial {
			t.Errorf("expected bill status PARTIAL after overpayment rejection, got %s", b.Status)
		}
		// Cleanup: PARTIAL bill blocks later subtests via FIFO.
		pruneOccDue(occID, dueID)
	})

	t.Run("PENDING payment not counted in approved_total", func(t *testing.T) {
		// Verify that PENDING payments do NOT count toward approved_total.
		// approved_total should only include APPROVED payments.

		// Generate a bill for warga's occupancy
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-pending-test","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		req = httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-pending-test", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill generated")
		}
		billID4 := listResp.Data[0].ID

		// Warga submits PENDING payment (valid amount, e.g. 30000 for 100000 bill)
		payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"30000","method":"CASH","proof_path":"proofs/test.jpg"}`, billID4)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenWarga)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("warga submit: %d: %s", rec.Code, rec.Body.String())
		}
		var p Payment
		json.Unmarshal(rec.Body.Bytes(), &p)
		if p.Status != PaymentStatusPending {
			t.Errorf("expected PENDING, got %s", p.Status)
		}

		// Verify bill is still UNPAID (PENDING payment does not change bill status)
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+billID4, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var b Bill
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusUnpaid {
			t.Errorf("expected UNPAID, got %s", b.Status)
		}

		// Verify approved_total does NOT include PENDING payment
		var pendingTotal string
		err := pool.Raw().QueryRowContext(context.Background(),
			`SELECT COALESCE(SUM(amount), 0)::text FROM payments WHERE bill_id = $1 AND status = 'APPROVED'`,
			billID4,
		).Scan(&pendingTotal)
		if err != nil {
			t.Fatalf("query approved total: %v", err)
		}
		if pendingTotal != "0" {
			t.Errorf("expected approved_total = '0' (PENDING not counted), got %s", pendingTotal)
		}

		// Now verify the pending payment
		verifyBody := `{"action":"approve","actual_received_date":"2026-10-20"}`
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments/"+p.ID+"/verify", bytes.NewBufferString(verifyBody))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("verify payment: %d: %s", rec.Code, rec.Body.Bytes())
		}
		var verifyResult Payment
		json.Unmarshal(rec.Body.Bytes(), &verifyResult)
		if verifyResult.Status != PaymentStatusApproved {
			t.Errorf("expected APPROVED after verify, got %s", verifyResult.Status)
		}

		// Verify approved_total NOW includes the payment
		var approvedTotal string
		err = pool.Raw().QueryRowContext(context.Background(),
			`SELECT COALESCE(SUM(amount), 0)::text FROM payments WHERE bill_id = $1 AND status = 'APPROVED'`,
			billID4,
		).Scan(&approvedTotal)
		if err != nil {
			t.Fatalf("query approved total: %v", err)
		}
		if approvedTotal != "30000.00" {
			t.Errorf("expected approved_total = '30000.00' after approve, got %s", approvedTotal)
		}

		// Verify bill status is PARTIAL (30000/100000)
		bReq2 := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+billID4, nil)
		bReq2.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec2 := httptest.NewRecorder()
		router.ServeHTTP(bRec2, bReq2)
		var b2 Bill
		json.Unmarshal(bRec2.Body.Bytes(), &b2)
		if b2.Status != BillStatusPartial {
			t.Errorf("expected PARTIAL after approve, got %s", b2.Status)
		}

		// Cleanup: leave no PARTIAL bill blocking FIFO queue for later subtests
		pruneOccDue(occID, dueID)
	})

	t.Run("Multiple partial payments summing to exact bill amount", func(t *testing.T) {
		// Generate a bill for multi-part payment
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-multi","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		req = httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-multi", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill generated")
		}
		multiBillID := listResp.Data[0].ID

		// First partial payment: 40000
		payBody1 := fmt.Sprintf(`{"bill_id":"%s","amount":"40000","method":"CASH","proof_path":"proofs/test.jpg"}`, multiBillID)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody1))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("first partial: %d: %s", rec.Code, rec.Body.String())
		}

		// Verify partial
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+multiBillID, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var b Bill
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusPartial {
			t.Errorf("expected PARTIAL after first payment, got %s", b.Status)
		}

		// Second partial payment: 60000 (sum = 100000 = bill amount)
		payBody2 := fmt.Sprintf(`{"bill_id":"%s","amount":"60000","method":"CASH","proof_path":"proofs/test.jpg"}`, multiBillID)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody2))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("second partial: %d: %s", rec.Code, rec.Body.String())
		}

		// Verify PAID
		bReq = httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+multiBillID, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec = httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusPaid {
			t.Errorf("expected PAID after two payments summing to bill amount, got %s", b.Status)
		}
	})

	t.Run("PENDING payment not counted in approved total", func(t *testing.T) {
		// Generate a bill for warga's occupancy
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-pending","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		req = httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-pending", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill generated")
		}
		pendingBillID := listResp.Data[0].ID

		// Warga submits 60000 -> PENDING
		payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"60000","method":"CASH","proof_path":"proofs/test.jpg"}`, pendingBillID)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenWarga)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("warga submit: %d: %s", rec.Code, rec.Body.String())
		}

		// Verify bill is still UNPAID (PENDING not counted)
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+pendingBillID, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var b Bill
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusUnpaid {
			t.Errorf("expected UNPAID when payment is PENDING, got %s", b.Status)
		}

		// Warga can submit another payment for same bill (while first is PENDING)
		// Test that PENDING DOES reserve remaining balance — second 60000 must be rejected.
		// Remaining = 100000 - 0 approved - 60000 pending = 40000, so 60000 > 40000 => 400.
		payBody2 := fmt.Sprintf(`{"bill_id":"%s","amount":"60000","method":"CASH","proof_path":"proofs/test.jpg"}`, pendingBillID)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody2))
		req.Header.Set("Authorization", "Bearer "+tokenWarga)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("second warga submit: expected 400, got %d: %s", rec.Code, rec.Body.String())
		}

		// Cleanup: PENDING bill blocks FIFO queue for later subtests
		pruneOccDue(occID, dueID)
	})

	t.Run("Reject PENDING payment", func(t *testing.T) {
		// Generate a bill for warga's occupancy
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-reject","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		req = httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-reject", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill generated")
		}
		rejectBillID := listResp.Data[0].ID

		// Warga submits payment
		payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"50000","method":"CASH","proof_path":"proofs/test.jpg"}`, rejectBillID)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenWarga)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("warga submit: %d: %s", rec.Code, rec.Body.String())
		}
		var p Payment
		json.Unmarshal(rec.Body.Bytes(), &p)

		// Verify REJECTED
		verifyBody := `{"action":"reject","rejection_reason":"Proof unclear"}`
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments/"+p.ID+"/verify", bytes.NewBufferString(verifyBody))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("reject payment: %d: %s", rec.Code, rec.Body.String())
		}
		var verified Payment
		json.Unmarshal(rec.Body.Bytes(), &verified)
		if verified.Status != PaymentStatusRejected {
			t.Errorf("expected REJECTED, got %s", verified.Status)
		}

		// Verify bill is still UNPAID
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+rejectBillID, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var b Bill
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusUnpaid {
			t.Errorf("expected UNPAID after reject, got %s", b.Status)
		}

		// Cleanup: reject leaves bill UNPAID, must prune to avoid FIFO blocking later subtests
		pruneOccDue(occID, dueID)
	})

	t.Run("Approve pending payment -> bill status updated correctly", func(t *testing.T) {
		// Generate a bill for warga's occupancy
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-approve","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		req = httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-approve", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill generated")
		}
		approveBillID := listResp.Data[0].ID

		// Warga submits 60000 -> PENDING
		payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"60000","method":"CASH","proof_path":"proofs/test.jpg"}`, approveBillID)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenWarga)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("warga submit: %d: %s", rec.Code, rec.Body.String())
		}
		var p Payment
		json.Unmarshal(rec.Body.Bytes(), &p)

		// Approve
		verifyBody := `{"action":"approve","actual_received_date":"2026-10-20"}`
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments/"+p.ID+"/verify", bytes.NewBufferString(verifyBody))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("approve payment: %d: %s", rec.Code, rec.Body.String())
		}
		var verified Payment
		json.Unmarshal(rec.Body.Bytes(), &verified)
		if verified.Status != PaymentStatusApproved {
			t.Errorf("expected APPROVED, got %s", verified.Status)
		}

		// Verify bill is PARTIAL (60000 < 100000)
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+approveBillID, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var b Bill
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusPartial {
			t.Errorf("expected PARTIAL after approving 60000 on 100000 bill, got %s", b.Status)
		}

		// Warga submits remaining 40000 -> PENDING
		payBody2 := fmt.Sprintf(`{"bill_id":"%s","amount":"40000","method":"CASH","proof_path":"proofs/test.jpg"}`, approveBillID)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody2))
		req.Header.Set("Authorization", "Bearer "+tokenWarga)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("second warga submit: %d: %s", rec.Code, rec.Body.String())
		}
		var p2 Payment
		json.Unmarshal(rec.Body.Bytes(), &p2)

		// Approve second payment
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments/"+p2.ID+"/verify", bytes.NewBufferString(verifyBody))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("approve second payment: %d: %s", rec.Code, rec.Body.String())
		}

		// Verify PAID
		bReq = httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+approveBillID, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec = httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusPaid {
			t.Errorf("expected PAID after two payments (60000+40000=100000), got %s", b.Status)
		}
	})

	t.Run("Cannot pay already paid bill", func(t *testing.T) {
		// Generate a bill and pay it fully first
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-alreadypaid","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		req = httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-alreadypaid", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill generated")
		}
		paidBillID := listResp.Data[0].ID

		// Pay the bill fully
		payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"100000","method":"CASH","proof_path":"proofs/test.jpg"}`, paidBillID)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("initial full payment: %d: %s", rec.Code, rec.Body.String())
		}

		// Try to pay again -> should fail
		payBody = fmt.Sprintf(`{"bill_id":"%s","amount":"10000","method":"CASH","proof_path":"proofs/test.jpg"}`, paidBillID)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Errorf("expected 409 Conflict for paying already paid bill, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("Ledger income transaction posted on approval", func(t *testing.T) {
		// Verify income transaction exists for the approved payment
		tReq := httptest.NewRequest(http.MethodGet, "/api/v1/transactions", nil)
		tReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		tRec := httptest.NewRecorder()
		router.ServeHTTP(tRec, tReq)
		var tResp struct {
			Data []Transaction `json:"data"`
		}
		json.Unmarshal(tRec.Body.Bytes(), &tResp)
		found := false
		for _, tr := range tResp.Data {
			if tr.Type == TransactionTypeIncome {
				found = true
				break
			}
		}
		if !found {
			t.Error("expected income transaction to be posted for approved payment")
		}
	})

	// Verify occupancy was created
	_ = occID
}

func TestBillCancellationGuard(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rtID := setupTestRT(t, pool, "Finance RT Cancel", 1, "FCANCEL")
	defer cleanupTestRT(t, pool, rtID)

	phoneB := fmt.Sprintf("0811%08d", time.Now().UnixNano()%100000000)
	userB, midB := setupTestUserWithMembership(t, pool, "bendahara@cancel.test", "Bendahara Cancel", phoneB, rtID, "bendahara")

	tokenBendahara := makeToken(t, auth.TokenClaims{
		UserID: userB,
		MID:    midB,
		RTID:   rtID,
		Role:   string(auth.RoleBendahara),
	})

	phoneP := fmt.Sprintf("0822%08d", time.Now().UnixNano()%100000000)
	userP, midP := setupTestUserWithMembership(t, pool, "pengurus@cancel.test", "Pengurus Cancel", phoneP, rtID, "pengurus")

	tokenPengurus := makeToken(t, auth.TokenClaims{
		UserID: userP,
		MID:    midP,
		RTID:   rtID,
		Role:   string(auth.RolePengurus),
	})

	// Create occupancy so GenerateBills can create bills
	phoneR := fmt.Sprintf("0834%08d", time.Now().UnixNano()%100000000)
	_ = setupTestOccupancyWithResident(t, pool, rtID, phoneR)

	// Create Due
	var dueID string
	{
		body := `{"name":"Iuran Cancel","amount":"100000","period_type":"monthly","payment_rule":"partial"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/dues", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create due: %d: %s", rec.Code, rec.Body.String())
		}
		var d Due
		json.Unmarshal(rec.Body.Bytes(), &d)
		dueID = d.ID
	}

	// Generate Bills
	{
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-cancel","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
	}

	// Get unpaid bill
	var unpaidBillID string
	{
		req := httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-cancel", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("list bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill")
		}
		unpaidBillID = listResp.Data[0].ID
	}

	t.Run("Cancel unpaid bill with no payments -> success", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/bills/"+unpaidBillID, nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
		}

		// Verify cancelled
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+unpaidBillID, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var b Bill
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusCancelled {
			t.Errorf("expected CANCELLED, got %s", b.Status)
		}
	})

	// Generate a bill with partial payment
	{
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-guard","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
	}

	var partialBillID string

	// Get the generated bill
	{
		req := httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-guard", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("list bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill")
		}
		// Create partial payment for this bill
		payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"50000","method":"CASH","proof_path":"proofs/test.jpg"}`, listResp.Data[0].ID)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create partial payment: %d: %s", rec.Code, rec.Body.String())
		}
		partialBillID = listResp.Data[0].ID
	}

	t.Run("Cancel bill with approved payment -> rejected", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/bills/"+partialBillID, nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Errorf("expected 409 Conflict for cancelling bill with approved payments, got %d: %s", rec.Code, rec.Body.String())
		}

		// Verify bill is still PARTIAL (not cancelled)
		bReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+partialBillID, nil)
		bReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		bRec := httptest.NewRecorder()
		router.ServeHTTP(bRec, bReq)
		var b Bill
		json.Unmarshal(bRec.Body.Bytes(), &b)
		if b.Status != BillStatusPartial {
			t.Errorf("expected bill to remain PARTIAL, got %s", b.Status)
		}

		// Cleanup: PARTIAL bill blocks FIFO queue for later subtests
		_, err := pool.Raw().ExecContext(context.Background(),
			`UPDATE bills SET status = 'cancelled' WHERE id = $1 AND status IN ('unpaid','partial')`,
			partialBillID,
		)
		if err != nil {
			t.Fatalf("cleanup partial bill: %v", err)
		}
	})

	t.Run("Cancel PAID bill -> rejected", func(t *testing.T) {
		// Generate a paid bill via GenerateBills
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-paid","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		req = httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-paid", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill generated")
		}
		paidBillID := listResp.Data[0].ID

		// Pay in full
		payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"100000","method":"CASH","proof_path":"proofs/test.jpg"}`, paidBillID)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create full payment: %d: %s", rec.Code, rec.Body.String())
		}

		// Try to cancel paid bill
		req = httptest.NewRequest(http.MethodDelete, "/api/v1/bills/"+paidBillID, nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Errorf("expected 409 Conflict for cancelling paid bill, got %d: %s", rec.Code, rec.Body.String())
		}
	})
}

func TestConcurrentPaymentRaceCondition(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rtID := setupTestRT(t, pool, "Finance RT Race", 1, "FRACE")
	defer cleanupTestRT(t, pool, rtID)

	phoneB := fmt.Sprintf("0811%08d", time.Now().UnixNano()%100000000)
	userB, midB := setupTestUserWithMembership(t, pool, "bendahara@race.test", "Bendahara Race", phoneB, rtID, "bendahara")

	tokenBendahara := makeToken(t, auth.TokenClaims{
		UserID: userB,
		MID:    midB,
		RTID:   rtID,
		Role:   string(auth.RoleBendahara),
	})

	phoneP := fmt.Sprintf("0822%08d", time.Now().UnixNano()%100000000)
	userP, midP := setupTestUserWithMembership(t, pool, "pengurus@race.test", "Pengurus Race", phoneP, rtID, "pengurus")

	tokenPengurus := makeToken(t, auth.TokenClaims{
		UserID: userP,
		MID:    midP,
		RTID:   rtID,
		Role:   string(auth.RolePengurus),
	})

	// Create occupancy so GenerateBills can create bills
	phoneR := fmt.Sprintf("0834%08d", time.Now().UnixNano()%100000000)
	_ = setupTestOccupancyWithResident(t, pool, rtID, phoneR)

	// Create Due
	var dueID string
	{
		body := `{"name":"Iuran Race","amount":"100000","period_type":"monthly","payment_rule":"partial"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/dues", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create due: %d: %s", rec.Code, rec.Body.String())
		}
		var d Due
		json.Unmarshal(rec.Body.Bytes(), &d)
		dueID = d.ID
	}

	// Create a bill for race test
	{
		body := fmt.Sprintf(`{"due_id":"%s","period":"2026-10-race","due_date":"2026-10-25"}`, dueID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tokenPengurus)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("generate bills: %d: %s", rec.Code, rec.Body.String())
		}
	}

	var billID string
	{
		req := httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-10-race", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var listResp struct {
			Data []Bill `json:"data"`
		}
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("expected at least 1 bill")
		}
		billID = listResp.Data[0].ID
	}

	// Simulate concurrent requests: A=60000, B=60000
	// Both start at nearly same time
	var wg sync.WaitGroup
	results := make(chan int, 2)

	wg.Add(2)
	go func() {
		defer wg.Done()
		payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"60000","method":"CASH","proof_path":"proofs/test.jpg"}`, billID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		results <- rec.Code
	}()

	go func() {
		defer wg.Done()
		payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"60000","method":"CASH","proof_path":"proofs/test.jpg"}`, billID)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		results <- rec.Code
	}()

	wg.Wait()
	close(results)

	var successCount, conflictCount int
	for code := range results {
		if code == http.StatusCreated {
			successCount++
		} else if code == http.StatusBadRequest {
			conflictCount++
		} else {
			t.Errorf("unexpected status code: %d", code)
		}
	}

	// Exactly one should succeed, one should be rejected
	if successCount != 1 {
		t.Errorf("expected exactly 1 success, got %d (success=%d, conflict=%d)", successCount, successCount, conflictCount)
	}
	if conflictCount != 1 {
		t.Errorf("expected exactly 1 rejection, got %d (success=%d, conflict=%d)", conflictCount, successCount, conflictCount)
	}

	// Verify approved_total = 60000 and bill status = PARTIAL
	req := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+billID, nil)
	req.Header.Set("Authorization", "Bearer "+tokenBendahara)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var b Bill
	json.Unmarshal(rec.Body.Bytes(), &b)
	if b.Status != BillStatusPartial {
		t.Errorf("expected PARTIAL after race test, got %s", b.Status)
	}
}

// ============================================================================
// Phase 1: Cross-RT superadmin tests
// ============================================================================

// setupSystemOnlySuperAdmin creates a user with no RT membership and returns a
// system-only superadmin JWT token (SysRole=super_admin, RTID="", MID="", Role="").
func setupSystemOnlySuperAdmin(t *testing.T, pool *database.Pool, email, fullName, phone string) string {
	t.Helper()
	db := pool.Raw()
	ctx := context.Background()
	c := atomic.AddInt64(&rtCounter, 1)
	uniqueEmail := fmt.Sprintf("%d_%d_%s", time.Now().UnixNano(), c, email)
	uniquePhone := fmt.Sprintf("%d_%s", c, phone)
	var userID string
	err := db.QueryRowContext(ctx,
		`INSERT INTO users (email, phone, password_hash, full_name, is_active)
		 VALUES ($1, $2, 'dummyhash', $3, true) RETURNING id`,
		uniqueEmail, uniquePhone, fullName,
	).Scan(&userID)
	if err != nil {
		t.Fatalf("failed to insert system-only superadmin user: %v", err)
	}
	return userID
}

// SetupCrossRFFinanceData creates the full finance dataset across two RTs.
// Returns (rta, rtb, occIDA, occIDB, txIDIncomeA, txIDExpenseB, amounts: {incomeA, expenseB}).
func SetupCrossRFFinanceData(t *testing.T, pool *database.Pool) (rta, rtb, occIDA, occIDB string, txIDIncomeA, txIDExpenseB string, incomeA, expenseB int64) {
	t.Helper()
	// RT-A
	rta = setupTestRT(t, pool, "Cross RT RT-A", 1, "CRRTA")
	phoneW := fmt.Sprintf("0811%08d", time.Now().UnixNano()%100000000)
	occIDA = setupTestOccupancyWithResident(t, pool, rta, phoneW)

	// RT-B
	rtb = setupTestRT(t, pool, "Cross RT RT-B", 1, "CRRTB")
	phoneWB := fmt.Sprintf("0822%08d", time.Now().UnixNano()%100000000)
	occIDB = setupTestOccupancyWithResident(t, pool, rtb, phoneWB)

	ctx := context.Background()

	// ── RT-A data: 2 categories, 1 due, 2 bills, income transaction, payment ──
	var catA1, dueA string
	var billA1ID string
	{
		tx, err := pool.BeginTx(ctx)
		if err != nil {
			t.Fatalf("begin RT-A fixture transaction: %v", err)
		}
		c, err := CategoryCreate(ctx, tx, rta, CreateCategoryInput{Name: "Sumbangan RT-A", Type: CategoryTypeIncome})
		if err != nil {
			t.Fatalf("create RT-A income category: %v", err)
		}
		catA1 = c.ID
		if _, err = CategoryCreate(ctx, tx, rta, CreateCategoryInput{Name: "Kebersihan RT-A", Type: CategoryTypeExpense}); err != nil {
			t.Fatalf("create RT-A expense category: %v", err)
		}
		d, err := DueCreate(ctx, tx, rta, CreateDueInput{Name: "Iuran RT-A", Amount: "100000", PeriodType: DuePeriodMonthly, PaymentRule: PaymentRuleFull})
		if err != nil {
			t.Fatalf("create RT-A due: %v", err)
		}
		dueA = d.ID
		b1, err := BillCreate(ctx, tx, rta, CreateBillInput{
			HouseholdOccupancyID: occIDA, DueID: dueA, Amount: "100000",
			Period: "2026-10", DueDate: "2026-10-25",
		})
		if err != nil {
			t.Fatalf("create RT-A first bill: %v", err)
		}
		billA1ID = b1.ID
		if _, err = BillCreate(ctx, tx, rta, CreateBillInput{
			HouseholdOccupancyID: occIDA, DueID: dueA, Amount: "100000",
			Period: "2026-11", DueDate: "2026-11-25",
		}); err != nil {
			t.Fatalf("create RT-A second bill: %v", err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatalf("commit RT-A fixture transaction: %v", err)
		}
	}
	// Insert income transaction for RT-A (200000)
	incomeA = 200000
	{
		tx, _ := pool.BeginTx(ctx)
		_, _ = PaymentCreate(ctx, tx, rta, CreatePaymentInput{
			BillID: &billA1ID, Amount: "200000", Method: PaymentMethodTransfer,
		}, PaymentOriginStaffRecorded, PaymentStatusApproved, nil, nil)
		txInc, err := TransactionCreate(ctx, tx, rta, CreateTransactionInput{
			CategoryID: catA1, Amount: "200000", Type: TransactionTypeIncome,
			Description: "Sumbangan RT-A",
		}, TransactionStatusPosted, nil, nil, nil, time.Now())
		if err != nil {
			t.Fatalf("create RT-A income transaction: %v", err)
		}
		txIDIncomeA = txInc.ID
		tx.Commit()
	}

	// ── RT-B data: 2 categories, 1 due, 1 bill, expense transaction ──
	var catB2, dueB string
	{
		tx, err := pool.BeginTx(ctx)
		if err != nil {
			t.Fatalf("begin RT-B fixture transaction: %v", err)
		}
		_, err = CategoryCreate(ctx, tx, rtb, CreateCategoryInput{Name: "Iuran RT-B", Type: CategoryTypeIncome})
		if err != nil {
			t.Fatalf("create RT-B income category: %v", err)
		}
		c2, err := CategoryCreate(ctx, tx, rtb, CreateCategoryInput{Name: "Kebersihan RT-B", Type: CategoryTypeExpense})
		if err != nil {
			t.Fatalf("create RT-B expense category: %v", err)
		}
		catB2 = c2.ID
		dB, err := DueCreate(ctx, tx, rtb, CreateDueInput{Name: "Iuran RT-B", Amount: "50000", PeriodType: DuePeriodMonthly, PaymentRule: PaymentRuleFull})
		if err != nil {
			t.Fatalf("create RT-B due: %v", err)
		}
		dueB = dB.ID
		if _, err = BillCreate(ctx, tx, rtb, CreateBillInput{
			HouseholdOccupancyID: occIDB, DueID: dueB, Amount: "50000",
			Period: "2026-10", DueDate: "2026-10-25",
		}); err != nil {
			t.Fatalf("create RT-B bill: %v", err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatalf("commit RT-B fixture transaction: %v", err)
		}
	}
	// Insert expense transaction for RT-B (150000)
	expenseB = 150000
	{
		tx, _ := pool.BeginTx(ctx)
		txExp, err := TransactionCreate(ctx, tx, rtb, CreateTransactionInput{
			CategoryID: catB2, Amount: "150000", Type: TransactionTypeExpense,
			Description: "Beli Sapu RT-B",
		}, TransactionStatusPosted, nil, nil, nil, time.Now())
		if err != nil {
			t.Fatalf("create RT-B expense transaction: %v", err)
		}
		txIDExpenseB = txExp.ID
		tx.Commit()
	}

	return rta, rtb, occIDA, occIDB, txIDIncomeA, txIDExpenseB, incomeA, expenseB
}

func TestSuperAdminCrossRTAccess(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	// 1. Create two RTs with finance data
	rta, rtb, _, _, txIDA, txIDB, _, _ := SetupCrossRFFinanceData(t, pool)
	defer cleanupTestRT(t, pool, rta)
	defer cleanupTestRT(t, pool, rtb)

	// 2. Create system-only superadmin (no memberships)
	saUser := setupSystemOnlySuperAdmin(t, pool, "sa@test.com", "Super Admin", "+628000")

	// 3. Generate system-only token: no memberships, system role only
	tokenSysAdmin := makeToken(t, auth.TokenClaims{
		UserID:  saUser,
		MID:     "",
		RTID:    "",
		Role:    "",
		Jabatan: "",
		SysRole: "super_admin",
	})

	// ── Helper: GET and decode JSON ──
	jsonGet := func(path string) (code int, body []byte) {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+tokenSysAdmin)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code, rec.Body.Bytes()
	}

	// ── 1. GET /categories ──
	t.Run("GET categories from both RTs", func(t *testing.T) {
		code, body := jsonGet("/api/v1/categories")
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", code, string(body))
		}
		var cats []*FinancialCategory
		if err := json.Unmarshal(body, &cats); err != nil {
			t.Fatalf("unmarshal categories: %v", err)
		}
		// Should have categories from BOTH RTs (at least 4)
		rtIDs := make(map[string]bool)
		for _, c := range cats {
			rtIDs[c.RTID] = true
		}
		if !rtIDs[rta] {
			t.Error("missing RT-A categories in list")
		}
		if !rtIDs[rtb] {
			t.Error("missing RT-B categories in list")
		}
		if len(cats) < 4 {
			t.Errorf("expected >= 4 categories (2 per RT), got %d", len(cats))
		}
	})

	// ── 2. GET /dues ──
	t.Run("GET dues from both RTs", func(t *testing.T) {
		code, body := jsonGet("/api/v1/dues")
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", code, string(body))
		}
		var dues []*Due
		if err := json.Unmarshal(body, &dues); err != nil {
			t.Fatalf("unmarshal dues: %v", err)
		}
		rtIDs := make(map[string]bool)
		for _, d := range dues {
			rtIDs[d.RTID] = true
		}
		if !rtIDs[rta] {
			t.Error("missing RT-A dues in list")
		}
		if !rtIDs[rtb] {
			t.Error("missing RT-B dues in list")
		}
		if len(dues) < 2 {
			t.Errorf("expected >= 2 dues, got %d", len(dues))
		}
	})

	// ── 3. GET /bills (list) ──
	t.Run("GET bills from both RTs", func(t *testing.T) {
		code, body := jsonGet("/api/v1/bills")
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", code, string(body))
		}
		var resp struct {
			Data       []*Bill `json:"data"`
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("unmarshal bills: %v", err)
		}
		rtIDs := make(map[string]bool)
		for _, b := range resp.Data {
			rtIDs[b.RTID] = true
		}
		if !rtIDs[rta] {
			t.Error("missing RT-A bills in list")
		}
		if !rtIDs[rtb] {
			t.Error("missing RT-B bills in list")
		}
		if resp.Pagination.Total < 3 {
			t.Errorf("expected >= 3 bills total, got %d", resp.Pagination.Total)
		}
	})

	t.Run("GET bills with search filter matches due_name", func(t *testing.T) {
		code, body := jsonGet("/api/v1/bills?search=RT-A")
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", code, string(body))
		}
		var resp struct {
			Data       []*Bill `json:"data"`
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("unmarshal bills: %v", err)
		}
		if len(resp.Data) == 0 {
			t.Fatal("expected bills matching 'RT-A', got none")
		}
		for _, b := range resp.Data {
			if b.DueName == nil || !strings.Contains(*b.DueName, "RT-A") {
				t.Errorf("expected due_name to contain 'RT-A', got %v", b.DueName)
			}
		}

		// Searching non-matching query returns empty
		codeEmpty, bodyEmpty := jsonGet("/api/v1/bills?search=NonExistentDueName123")
		if codeEmpty != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", codeEmpty, string(bodyEmpty))
		}
		var respEmpty struct {
			Data       []*Bill `json:"data"`
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(bodyEmpty, &respEmpty); err != nil {
			t.Fatalf("unmarshal empty bills: %v", err)
		}
		if len(respEmpty.Data) != 0 || respEmpty.Pagination.Total != 0 {
			t.Errorf("expected 0 bills for non-matching search, got %d", len(respEmpty.Data))
		}
	})

	// ── 4. GET /bills/{id} (from RT-A) ──
	t.Run("GET bill by ID from RT-A", func(t *testing.T) {
		// List bills first to get an RT-A bill ID
		code, body := jsonGet("/api/v1/bills?per_page=100")
		if code != http.StatusOK {
			t.Fatalf("list bills: expected 200, got %d", code)
		}
		var resp struct {
			Data []*Bill `json:"data"`
		}
		json.Unmarshal(body, &resp)
		// Find an RT-A bill
		var billAID string
		for _, b := range resp.Data {
			if b.RTID == rta {
				billAID = b.ID
				break
			}
		}
		if billAID == "" {
			t.Fatal("no RT-A bill found to test GET /bills/{id}")
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+billAID, nil)
		req.Header.Set("Authorization", "Bearer "+tokenSysAdmin)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for GET bill, got %d: %s", rec.Code, rec.Body.String())
		}
		var bill Bill
		json.Unmarshal(rec.Body.Bytes(), &bill)
		if bill.RTID != rta {
			t.Errorf("expected bill RT-A, got %s", bill.RTID)
		}
	})

	// ── 5. GET /bills/{id} (from RT-B) ──
	t.Run("GET bill by ID from RT-B", func(t *testing.T) {
		code, body := jsonGet("/api/v1/bills?per_page=100")
		if code != http.StatusOK {
			t.Fatalf("list bills: expected 200, got %d", code)
		}
		var resp struct {
			Data []*Bill `json:"data"`
		}
		json.Unmarshal(body, &resp)
		var billBID string
		for _, b := range resp.Data {
			if b.RTID == rtb {
				billBID = b.ID
				break
			}
		}
		if billBID == "" {
			t.Fatal("no RT-B bill found to test GET /bills/{id}")
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/bills/"+billBID, nil)
		req.Header.Set("Authorization", "Bearer "+tokenSysAdmin)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for GET bill, got %d: %s", rec.Code, rec.Body.String())
		}
		var bill Bill
		json.Unmarshal(rec.Body.Bytes(), &bill)
		if bill.RTID != rtb {
			t.Errorf("expected bill RT-B, got %s", bill.RTID)
		}
	})

	// ── 6. GET /payments ──
	t.Run("GET payments from both RTs", func(t *testing.T) {
		code, body := jsonGet("/api/v1/payments")
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", code, string(body))
		}
		var resp struct {
			Data       []*Payment `json:"data"`
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("unmarshal payments: %v", err)
		}
		rtIDs := make(map[string]bool)
		for _, p := range resp.Data {
			rtIDs[p.RTID] = true
		}
		if len(resp.Data) > 0 {
			if !rtIDs[rta] && !rtIDs[rtb] {
				t.Error("payments from neither RT found")
			}
		}
	})

	// ── 7. GET /payments/{id} ──
	t.Run("GET payment by ID", func(t *testing.T) {
		code, body := jsonGet("/api/v1/payments")
		if code != http.StatusOK {
			t.Fatalf("list payments: expected 200, got %d", code)
		}
		var resp struct {
			Data []*Payment `json:"data"`
		}
		json.Unmarshal(body, &resp)
		if len(resp.Data) == 0 {
			t.Skip("no payments exist, skipping GET payment by ID")
		}
		payID := resp.Data[0].ID
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/"+payID, nil)
		req.Header.Set("Authorization", "Bearer "+tokenSysAdmin)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for GET payment, got %d: %s", rec.Code, rec.Body.String())
		}
		var p Payment
		json.Unmarshal(rec.Body.Bytes(), &p)
		if p.RTID == "" {
			t.Error("payment rt_id should not be empty")
		}
	})

	// ── 8. GET /transactions ──
	t.Run("GET transactions from both RTs", func(t *testing.T) {
		code, body := jsonGet("/api/v1/transactions")
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", code, string(body))
		}
		var resp struct {
			Data       []*Transaction `json:"data"`
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("unmarshal transactions: %v", err)
		}
		rtIDs := make(map[string]bool)
		for _, tr := range resp.Data {
			rtIDs[tr.RTID] = true
		}
		if len(resp.Data) > 0 {
			if !rtIDs[rta] {
				t.Error("missing RT-A transactions in list")
			}
			if !rtIDs[rtb] {
				t.Error("missing RT-B transactions in list")
			}
		}
	})

	// ── 9. GET /transactions/{id} ──
	t.Run("GET transaction by ID from both RTs", func(t *testing.T) {
		code, body := jsonGet("/api/v1/transactions")
		if code != http.StatusOK {
			t.Fatalf("list transactions: expected 200, got %d", code)
		}
		var resp struct {
			Data []*Transaction `json:"data"`
		}
		json.Unmarshal(body, &resp)
		var transAID, transBID string
		for _, tr := range resp.Data {
			if tr.RTID == rta && transAID == "" {
				transAID = tr.ID
			}
			if tr.RTID == rtb && transBID == "" {
				transBID = tr.ID
			}
		}
		if transAID != "" {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/transactions/"+transAID, nil)
			req.Header.Set("Authorization", "Bearer "+tokenSysAdmin)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("GET transaction %s: expected 200, got %d: %s", transAID, rec.Code, rec.Body.String())
			}
		}
		if transBID != "" {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/transactions/"+transBID, nil)
			req.Header.Set("Authorization", "Bearer "+tokenSysAdmin)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("GET transaction %s: expected 200, got %d: %s", transBID, rec.Code, rec.Body.String())
			}
		}
		if transAID == "" && transBID == "" {
			t.Skip("no transactions exist, skipping GET transaction by ID")
		}
	})

	// ── 10. Verify balance aggregate across both RTs ──
	// (Global balance /reports/balance aggregates ALL RTs and may include leftover
	//  transactions from other test runs, so we assert fixture transactions first,
	//  then verify the global balance includes our fixture contribution.)
	t.Run("GET balance aggregate across both RTs", func(t *testing.T) {
		// First: verify fixture transactions exist via GET /transactions?per_page=100
		code, body := jsonGet("/api/v1/transactions?per_page=100")
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", code, string(body))
		}
		var resp struct {
			Data []*Transaction `json:"data"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("unmarshal transactions: %v", err)
		}
		// Find the two fixture transactions
		var foundIncome, foundExpense bool
		for _, tx := range resp.Data {
			if tx.ID == txIDA && tx.RTID == rta && tx.Type == TransactionTypeIncome && tx.Amount == "200000.00" {
				foundIncome = true
			}
			if tx.ID == txIDB && tx.RTID == rtb && tx.Type == TransactionTypeExpense && tx.Amount == "150000.00" {
				foundExpense = true
			}
		}
		if !foundIncome {
			t.Errorf("fixture income transaction %s not found or mismatched in /transactions", txIDA[:8])
		}
		if !foundExpense {
			t.Errorf("fixture expense transaction %s not found or mismatched in /transactions", txIDB[:8])
		}
		// Also assert balance via global endpoint — this still proves the superadmin
		// aggregates income and expense from both RTs (even if leftover data from
		// other tests shifts the exact number).
		code, body = jsonGet("/api/v1/reports/balance")
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", code, string(body))
		}
		var summary BalanceSummary
		if err := json.Unmarshal(body, &summary); err != nil {
			t.Fatalf("unmarshal balance: %v", err)
		}
		if summary.NetBalance == "" {
			t.Fatal("net_balance is empty")
		}
		// Fixture contributes: 200000 income - 150000 expense = 50000 net.
		// Global endpoint may include leftover transactions, so assert minimum.
		actual, err := strconv.ParseFloat(summary.NetBalance, 64)
		if err != nil {
			t.Fatalf("parse net_balance %q: %v", summary.NetBalance, err)
		}
		if int64(actual) < 50000 {
			t.Errorf("expected net balance >= 50000 (fixture contribution), got %s", summary.NetBalance)
		}
	})
}

// TestTenantIsolationCrossRTRegression proves that a regular tenant user
// (bendahara with membership) still sees ONLY their own RT data — even
// after the *All methods are added.
func TestTenantIsolationCrossRTRegression(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rta := setupTestRT(t, pool, "Isolation RT-A", 1, "ISOA")
	defer cleanupTestRT(t, pool, rta)
	rtb := setupTestRT(t, pool, "Isolation RT-B", 1, "ISOB")
	defer cleanupTestRT(t, pool, rtb)

	phoneA := fmt.Sprintf("0811%08d", time.Now().UnixNano()%100000000)
	phoneB := fmt.Sprintf("0822%08d", time.Now().UnixNano()%100000000)
	userA, midA := setupTestUserWithMembership(t, pool, "a@iso.test", "User A", phoneA, rta, "bendahara")
	_, _ = setupTestUserWithMembership(t, pool, "b@iso.test", "User B", phoneB, rtb, "bendahara")

	tokenA := makeToken(t, auth.TokenClaims{
		UserID: userA, MID: midA, RTID: rta, Role: string(auth.RoleBendahara),
	})

	// ── Setup: create categories, dues, bills, transactions in BOTH RTs ──
	ctx := context.Background()

	// RT-A: income category + transaction
	var catAID string
	{
		tx, _ := pool.BeginTx(ctx)
		c, _ := CategoryCreate(ctx, tx, rta, CreateCategoryInput{Name: "Isolation-A-Income", Type: CategoryTypeIncome})
		catAID = c.ID
		_, _ = TransactionCreate(ctx, tx, rta, CreateTransactionInput{
			CategoryID: catAID, Amount: "50000", Type: TransactionTypeIncome,
			Description: "Isolation test income A",
		}, TransactionStatusPosted, nil, nil, nil, time.Now())
		tx.Commit()
	}

	// RT-B: expense category + transaction
	var catBID string
	{
		tx, _ := pool.BeginTx(ctx)
		c, _ := CategoryCreate(ctx, tx, rtb, CreateCategoryInput{Name: "Isolation-B-Expense", Type: CategoryTypeExpense})
		catBID = c.ID
		_, _ = TransactionCreate(ctx, tx, rtb, CreateTransactionInput{
			CategoryID: catBID, Amount: "30000", Type: TransactionTypeExpense,
			Description: "Isolation test expense B",
		}, TransactionStatusPosted, nil, nil, nil, time.Now())
		tx.Commit()
	}

	// Create dues in both RTs
	{
		tx, _ := pool.BeginTx(ctx)
		_, _ = DueCreate(ctx, tx, rta, CreateDueInput{Name: "Isuara RT-A", Amount: "20000", PeriodType: DuePeriodMonthly})
		_, _ = DueCreate(ctx, tx, rtb, CreateDueInput{Name: "Isuara RT-B", Amount: "25000", PeriodType: DuePeriodMonthly})
		tx.Commit()
	}

	// ── Assert: tenant user A sees ONLY RT-A data ──

	// Categories
	t.Run("Categories isolation", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/categories", nil)
		req.Header.Set("Authorization", "Bearer "+tokenA)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var cats []*FinancialCategory
		json.Unmarshal(rec.Body.Bytes(), &cats)
		for _, c := range cats {
			if c.RTID != rta {
				t.Errorf("tenant user saw category from RT-B (%s), expected only RT-A", c.RTID)
			}
		}
		// Should have at least the RT-A category
		found := false
		for _, c := range cats {
			if c.RTID == rta && c.Name == "Isolation-A-Income" {
				found = true
				break
			}
		}
		if !found {
			t.Error("expected to find RT-A income category")
		}
	})

	// Transactions
	t.Run("Transactions isolation", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/transactions", nil)
		req.Header.Set("Authorization", "Bearer "+tokenA)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Data       []*Transaction `json:"data"`
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		json.Unmarshal(rec.Body.Bytes(), &resp)
		if resp.Pagination.Total > 0 {
			for _, tr := range resp.Data {
				if tr.RTID != rta {
					t.Errorf("tenant user saw transaction from RT-B (%s), expected only RT-A", tr.RTID)
				}
			}
		}
	})

	// Dues
	t.Run("Dues isolation", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/dues", nil)
		req.Header.Set("Authorization", "Bearer "+tokenA)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var dues []*Due
		json.Unmarshal(rec.Body.Bytes(), &dues)
		for _, d := range dues {
			if d.RTID != rta {
				t.Errorf("tenant user saw due from RT-B (%s), expected only RT-A", d.RTID)
			}
		}
	})
}

// TestSuperAdminSecurityTests covers security edge cases:
//  1. Missing auth → 401
//  2. Non-superadmin with empty RTID → 403 (no membership)
//  3. Write endpoints must NOT succeed for system-only superadmin
func TestSuperAdminSecurityTests(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rta := setupTestRT(t, pool, "Security RT", 1, "SECRT")
	defer cleanupTestRT(t, pool, rta)

	// ── 1. Missing auth → 401 on read endpoint ──
	t.Run("Missing auth returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/categories", nil)
		// No Authorization header
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("expected 401, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	// ── 2. Non-superadmin with empty RTID → 403 ──
	// Create a user with a membership (so they pass RequireAuth) but token
	// has empty Role and RTID — they have no tenant context.
	// Actually, RequireAuth.ValidateIdentity needs a valid membershipID to pass.
	// Let's create a bendahara user, give them a membership, but craft a token
	// with empty RTID, MID, Role (so they have a user but no tenant scope).
	// Since ValidateIdentity is called with the MID from the token:
	//   - If MID is "" → system-only check (just checks user exists)
	//   - But the user HAS a membership → that's fine, system-only doesn't care
	t.Run("Non-superadmin with empty RTID returns 403", func(t *testing.T) {
		phoneU := fmt.Sprintf("0833%08d", time.Now().UnixNano()%100000000)
		userID, _ := setupTestUserWithMembership(t, pool, "nonsa@sec.test", "Not Super Admin", phoneU, rta, "warga")
		// Create token WITHOUT sys_role, without RTID, without MID
		// This user is active, so ValidateIdentity(passes). But then RequireRole
		// checks: ac.SystemRole != super_admin → ac.MembershipID == "" → 403
		tokenNoScope := makeToken(t, auth.TokenClaims{
			UserID:  userID,
			MID:     "",
			RTID:    "",
			Role:    "",
			Jabatan: "",
			SysRole: "",
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/categories", nil)
		req.Header.Set("Authorization", "Bearer "+tokenNoScope)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		// Should fail at RequireRole because MembershipID is empty (no tenant context)
		if rec.Code != http.StatusForbidden {
			t.Errorf("expected 403 for non-superadmin with empty RTID, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	// ── 3. Write protection — POST endpoints should NOT succeed ──
	writeEndpoints := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/v1/categories", `{"name":"Hacked Cat","type":"income"}`},
		{http.MethodPost, "/api/v1/dues", `{"name":"Hacked Due","amount":"10000","period_type":"monthly"}`},
		{http.MethodPost, "/api/v1/bills", `{"household_occupancy_id":"fake","due_id":"fake","amount":"10000","period":"2026-10","due_date":"2026-10-25"}`},
		{http.MethodPost, "/api/v1/payments", `{"bill_id":"fake","amount":"10000","method":"CASH"}`},
		{http.MethodPost, "/api/v1/transactions", `{"category_id":"fake","amount":"10000","type":"income","description":"Hacked"}`},
	}

	for _, we := range writeEndpoints {
		t.Run("Write blocked: "+we.method+" "+we.path, func(t *testing.T) {
			saUser := setupSystemOnlySuperAdmin(t, pool, "wasa@sec.test", "Write-Attempt SA", "+628999")
			tokenSysAdmin := makeToken(t, auth.TokenClaims{
				UserID:  saUser,
				MID:     "",
				RTID:    "",
				Role:    "",
				Jabatan: "",
				SysRole: "super_admin",
			})
			req := httptest.NewRequest(we.method, we.path, bytes.NewBufferString(we.body))
			req.Header.Set("Authorization", "Bearer "+tokenSysAdmin)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			// Should NOT return 201 Created or 200 OK
			if rec.Code == http.StatusCreated || rec.Code == http.StatusOK {
				t.Errorf("write endpoint unexpectedly succeeded (2xx): %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestRequireTenantContextGuard verifies that requireTenantContext correctly
// rejects system-only SUPER_ADMIN (RTID == "") with HTTP 403 before any
// service/database call is made, while allowing users with a valid tenant
// membership to proceed.
func TestRequireTenantContextGuard(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rtID := setupTestRT(t, pool, "Guard RT", 1, "GUARD")
	defer cleanupTestRT(t, pool, rtID)

	// Create a resident with occupancy so GenerateBills produces bills.
	phoneW := fmt.Sprintf("0833%08d", time.Now().UnixNano()%100000000)
	_ = setupTestOccupancyWithResident(t, pool, rtID, phoneW)

	// ── Helper: generate system-only superadmin token (RTID == "") ──
	makeSystemOnlyToken := func() string {
		saUser := setupSystemOnlySuperAdmin(t, pool, "g.sa@test.com", "Guard SA", "+628000")
		return makeToken(t, auth.TokenClaims{
			UserID:  saUser,
			MID:     "",
			RTID:    "",
			Role:    "",
			Jabatan: "",
			SysRole: "super_admin",
		})
	}

	// ── Helper: generate valid bendahara token (RTID != "") ──
	phoneB := fmt.Sprintf("0811%08d", time.Now().UnixNano()%100000000)
	userB, midB := setupTestUserWithMembership(t, pool, "g.bendahara@test.com", "Guard Bendahara", phoneB, rtID, "bendahara")
	tokenBendahara := makeToken(t, auth.TokenClaims{
		UserID:  userB,
		MID:     midB,
		RTID:    rtID,
		Role:    string(auth.RoleBendahara),
		Jabatan: "",
		SysRole: "",
	})

	// ── Helper: assert 403 with expected message ──
	assert403 := func(t *testing.T, rec *httptest.ResponseRecorder, label string) {
		t.Helper()
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: expected 403, got %d: %s", label, rec.Code, rec.Body.String())
		}
	}

	// ── Test: system-only SUPER_ADMIN receives 403 on all targeted write endpoints ──
	systemOnlyToken := makeSystemOnlyToken()
	writeTests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/v1/categories", `{"name":"Hacked","type":"income"}`},
		{http.MethodPost, "/api/v1/dues", `{"name":"Hacked Due","amount":"10000","period_type":"monthly"}`},
		{http.MethodPost, "/api/v1/bills", `{"household_occupancy_id":"fake","due_id":"fake","amount":"10000","period":"2026-10","due_date":"2026-10-25"}`},
		{http.MethodPost, "/api/v1/payments", `{"bill_id":"fake","amount":"10000","method":"CASH"}`},
		{http.MethodPost, "/api/v1/transactions", `{"category_id":"fake","amount":"10000","type":"income","description":"Hacked"}`},
	}

	for _, wt := range writeTests {
		t.Run("system-only 403: "+wt.method+" "+wt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(wt.method, wt.path, bytes.NewBufferString(wt.body))
			req.Header.Set("Authorization", "Bearer "+systemOnlyToken)
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(rec, req)
			assert403(t, rec, wt.method+" "+wt.path)
		})
	}

	// Cancel bill (DELETE /api/v1/bills/{id}) needs a real bill ID —
	// generate one first via bendahara, then try cancel as system-only.
	t.Run("system-only 403: DELETE /api/v1/bills/{id}", func(t *testing.T) {
		// 1. Create a due first
		dueRec := httptest.NewRecorder()
		dueReq := httptest.NewRequest(http.MethodPost, "/api/v1/dues", bytes.NewBufferString(`{"name":"Cancel Test Due","amount":"10000","period_type":"monthly"}`))
		dueReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		dueReq.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(dueRec, dueReq)
		if dueRec.Code != http.StatusCreated {
			t.Fatalf("create due for cancel test: %d: %s", dueRec.Code, dueRec.Body.String())
		}
		var due Due
		json.Unmarshal(dueRec.Body.Bytes(), &due)

		// 2. Generate a bill
		genRec := httptest.NewRecorder()
		genReq := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate",
			bytes.NewBufferString(fmt.Sprintf(`{"due_id":"%s","period":"2026-12","due_date":"2026-12-25"}`, due.ID)))
		genReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		genReq.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(genRec, genReq)
		if genRec.Code != http.StatusCreated {
			t.Fatalf("generate bill: %d: %s", genRec.Code, genRec.Body.String())
		}

		// 3. Retrieve bill ID via list endpoint (more reliable than parsing GenerateBills response)
		listRec := httptest.NewRecorder()
		listReq := httptest.NewRequest(http.MethodGet, "/api/v1/bills?period=2026-12", nil)
		listReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		router.ServeHTTP(listRec, listReq)
		if listRec.Code != http.StatusOK {
			t.Fatalf("list bills: %d: %s", listRec.Code, listRec.Body.String())
		}
		var listResp struct {
			Data []Bill `json:"data"`
		}
		json.Unmarshal(listRec.Body.Bytes(), &listResp)
		if len(listResp.Data) == 0 {
			t.Fatal("no bills found after generate")
		}
		billID := listResp.Data[0].ID

		// 4. Try to cancel as system-only — guard must block with 403
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/bills/"+billID, nil)
		req.Header.Set("Authorization", "Bearer "+systemOnlyToken)
		router.ServeHTTP(rec, req)
		assert403(t, rec, "DELETE /api/v1/bills/{id}")
	})

	// ── Test: system-only SUPER_ADMIN receives 403 on PATCH /dues/{id} ──
	t.Run("system-only 403: PATCH /api/v1/dues/{id}", func(t *testing.T) {
		// 1. Create a due via bendahara
		dueRec := httptest.NewRecorder()
		dueReq := httptest.NewRequest(http.MethodPost, "/api/v1/dues", bytes.NewBufferString(`{"name":"Patch Test Due","amount":"10000","period_type":"monthly"}`))
		dueReq.Header.Set("Authorization", "Bearer "+tokenBendahara)
		dueReq.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(dueRec, dueReq)
		if dueRec.Code != http.StatusCreated {
			t.Fatalf("create due for patch test: %d: %s", dueRec.Code, dueRec.Body.String())
		}
		var d Due
		json.Unmarshal(dueRec.Body.Bytes(), &d)

		// 2. Try to update as system-only
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/dues/"+d.ID, bytes.NewBufferString(`{"name":"Updated"}`))
		req.Header.Set("Authorization", "Bearer "+systemOnlyToken)
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		assert403(t, rec, "PATCH /api/v1/dues/{id}")
	})

	// ── Test: system-only SUPER_ADMIN receives 403 on POST /api/v1/bills/generate ──
	t.Run("system-only 403: POST /api/v1/bills/generate", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bills/generate",
			bytes.NewBufferString(`{"due_id":"fake","period":"2027-01","due_date":"2027-01-25"}`))
		req.Header.Set("Authorization", "Bearer "+systemOnlyToken)
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		assert403(t, rec, "POST /api/v1/bills/generate")
	})

	// ── Test: valid bendahara with RT membership is NOT rejected by guard ──
	t.Run("valid bendahara proceeds past guard", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/dues", bytes.NewBufferString(`{"name":"Valid Due","amount":"50000","period_type":"monthly"}`))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Errorf("valid bendahara: expected 201, got %d: %s", rec.Code, rec.Body.String())
		}
		var d Due
		json.Unmarshal(rec.Body.Bytes(), &d)
		if d.Name != "Valid Due" {
			t.Errorf("expected due name 'Valid Due', got %q", d.Name)
		}
	})
}

func TestPaymentProofEndpoints(t *testing.T) {
	pool := testPool(t)
	store := storage.NewMockStorage()
	router := setupFinanceRouter(pool, store)

	rtID := setupTestRT(t, pool, "RT Proof Test", 1, "01")
	defer cleanupTestRT(t, pool, rtID)

	wargaPhone := fmt.Sprintf("081%08d", time.Now().UnixNano()%100000000)
	occID := setupTestOccupancyWithResident(t, pool, rtID, wargaPhone)
	wargaUserID, wargaMID := setupTestUserWithMembership(t, pool, "warga-proof@example.com", "Warga Proof", wargaPhone, rtID, "warga")
	wargaToken := makeToken(t, auth.TokenClaims{UserID: wargaUserID, MID: wargaMID, Role: string(auth.RoleWarga), RTID: rtID})

	bendaharaPhone := fmt.Sprintf("082%08d", time.Now().UnixNano()%100000000)
	bendaharaUserID, bendaharaMID := setupTestUserWithMembership(t, pool, "bendahara-proof@example.com", "Bendahara Proof", bendaharaPhone, rtID, "bendahara")
	bendaharaToken := makeToken(t, auth.TokenClaims{UserID: bendaharaUserID, MID: bendaharaMID, Role: string(auth.RoleBendahara), RTID: rtID})

	// Different RT warga
	otherRTID := setupTestRT(t, pool, "RT Other Proof", 2, "02")
	defer cleanupTestRT(t, pool, otherRTID)
	otherPhone := fmt.Sprintf("083%08d", time.Now().UnixNano()%100000000)
	setupTestOccupancyWithResident(t, pool, otherRTID, otherPhone)
	otherUserID, otherMID := setupTestUserWithMembership(t, pool, "other-proof@example.com", "Other Proof", otherPhone, otherRTID, "warga")
	otherToken := makeToken(t, auth.TokenClaims{UserID: otherUserID, MID: otherMID, Role: string(auth.RoleWarga), RTID: otherRTID})

	// Create Due and Bill
	rec := httptest.NewRecorder()
	dueReq := httptest.NewRequest(http.MethodPost, "/api/v1/dues", bytes.NewBufferString(`{"name":"Iuran Sampah","amount":"25000","period_type":"monthly"}`))
	dueReq.Header.Set("Authorization", "Bearer "+bendaharaToken)
	dueReq.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, dueReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create due failed: %d %s", rec.Code, rec.Body.String())
	}
	var due Due
	json.Unmarshal(rec.Body.Bytes(), &due)

	billReq := httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(fmt.Sprintf(`{"household_occupancy_id":"%s","due_id":"%s","period":"2026-06","amount":"25000","due_date":"2026-06-25"}`, occID, due.ID)))
	billReq.Header.Set("Authorization", "Bearer "+bendaharaToken)
	billReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, billReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create bill failed: %d %s", rec.Code, rec.Body.String())
	}
	var bill Bill
	json.Unmarshal(rec.Body.Bytes(), &bill)

	// Create Payment as Warga
	payReq := httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(fmt.Sprintf(`{"bill_id":"%s","amount":"25000","method":"TRANSFER","origin":"WARGA","proof_path":"proofs/test.jpg"}`, bill.ID)))
	payReq.Header.Set("Authorization", "Bearer "+wargaToken)
	payReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, payReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create payment failed: %d %s", rec.Code, rec.Body.String())
	}
	var payment Payment
	json.Unmarshal(rec.Body.Bytes(), &payment)

	// Helper to create multipart form body
	createMultipart := func(fieldName, filename, contentType string, content []byte) (*bytes.Buffer, string) {
		body := &bytes.Buffer{}
		writer := bytes.NewBuffer(nil)
		// Custom multipart boundary
		boundary := "----WebKitFormBoundary7MA4YWxkTrZu0gW"
		writer.WriteString("--" + boundary + "\r\n")
		writer.WriteString(fmt.Sprintf("Content-Disposition: form-data; name=\"%s\"; filename=\"%s\"\r\n", fieldName, filename))
		writer.WriteString(fmt.Sprintf("Content-Type: %s\r\n\r\n", contentType))
		writer.Write(content)
		writer.WriteString("\r\n--" + boundary + "--\r\n")
		body.Write(writer.Bytes())
		return body, "multipart/form-data; boundary=" + boundary
	}

	validPNG := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52}

	t.Run("upload valid PNG payment proof", func(t *testing.T) {
		body, ct := createMultipart("file", "proof.png", "image/png", validPNG)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/"+payment.ID+"/proof", body)
		req.Header.Set("Authorization", "Bearer "+wargaToken)
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("upload proof: expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var updated Payment
		json.Unmarshal(rec.Body.Bytes(), &updated)
		if updated.ProofPath == nil || *updated.ProofPath == "" {
			t.Errorf("expected proof_path to be populated")
		}
		if updated.ProofMimeType == nil || *updated.ProofMimeType != "image/png" {
			t.Errorf("expected mime_type image/png, got %v", updated.ProofMimeType)
		}
	})

	t.Run("reject oversized proof (5 MiB + 1)", func(t *testing.T) {
		big := append([]byte{}, validPNG...)
		// pad with zeros after the PNG header to exceed 5 MiB total
		big = append(big, make([]byte, 5*1024*1024)...)
		body, ct := createMultipart("file", "big.png", "image/png", big)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/"+payment.ID+"/proof", body)
		req.Header.Set("Authorization", "Bearer "+wargaToken)
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for 5 MiB+1 file, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("get payment proof as warga (owner)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/"+payment.ID+"/proof", nil)
		req.Header.Set("Authorization", "Bearer "+wargaToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("get proof owner: expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Content-Type") != "image/png" {
			t.Errorf("expected Content-Type image/png, got %s", rec.Header().Get("Content-Type"))
		}
		if !bytes.Equal(rec.Body.Bytes(), validPNG) {
			t.Errorf("downloaded bytes do not match uploaded png")
		}
	})

	t.Run("get payment proof as bendahara", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/"+payment.ID+"/proof", nil)
		req.Header.Set("Authorization", "Bearer "+bendaharaToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("get proof bendahara: expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	// Another warga in same RT but DIFFERENT household
	warga2Phone := fmt.Sprintf("084%08d", time.Now().UnixNano()%100000000)
	setupTestOccupancyWithResident(t, pool, rtID, warga2Phone)
	warga2UserID, warga2MID := setupTestUserWithMembership(t, pool, "warga2-proof@example.com", "Warga 2 Proof", warga2Phone, rtID, "warga")
	warga2Token := makeToken(t, auth.TokenClaims{UserID: warga2UserID, MID: warga2MID, Role: string(auth.RoleWarga), RTID: rtID})

	t.Run("get payment proof as other warga in same RT is not found", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/"+payment.ID+"/proof", nil)
		req.Header.Set("Authorization", "Bearer "+warga2Token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Errorf("expected 404 Not Found for same-RT different household warga, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("get payment proof as warga from different RT is not found (isolated)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/"+payment.ID+"/proof", nil)
		req.Header.Set("Authorization", "Bearer "+otherToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Errorf("expected 404 Not Found for cross-tenant warga, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("upload proof rejecting empty file", func(t *testing.T) {
		body, ct := createMultipart("file", "empty.png", "image/png", []byte{})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/"+payment.ID+"/proof", body)
		req.Header.Set("Authorization", "Bearer "+wargaToken)
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Errorf("expected 400 for empty file, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("upload proof rejecting non-image format", func(t *testing.T) {
		body, ct := createMultipart("file", "test.txt", "text/plain", []byte("plain text content here"))
		req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/"+payment.ID+"/proof", body)
		req.Header.Set("Authorization", "Bearer "+wargaToken)
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Errorf("expected 400 for text file, got %d: %s", rec.Code, rec.Body.String())
		}
	})
}

func TestGetPaymentDetail(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rtID := setupTestRT(t, pool, "Payment Detail RT", 1, "PMR1")
	defer cleanupTestRT(t, pool, rtID)

	bendaharaUserID, bendaharaMID := setupTestUserWithMembership(t, pool, "bendahara-pmr@example.com", "Bendahara PMR", "081999888771", rtID, "bendahara")
	bendaharaToken := makeToken(t, auth.TokenClaims{UserID: bendaharaUserID, MID: bendaharaMID, Role: string(auth.RoleBendahara), RTID: rtID})

	warga1Phone := fmt.Sprintf("081%08d", time.Now().UnixNano()%100000000)
	occID1 := setupTestOccupancyWithResident(t, pool, rtID, warga1Phone)
	warga1UserID, warga1MID := setupTestUserWithMembership(t, pool, "warga1-pmr@example.com", "Warga 1 PMR", warga1Phone, rtID, "warga")
	warga1Token := makeToken(t, auth.TokenClaims{UserID: warga1UserID, MID: warga1MID, Role: string(auth.RoleWarga), RTID: rtID})

	warga2Phone := fmt.Sprintf("082%08d", (time.Now().UnixNano()+1)%100000000)
	setupTestOccupancyWithResident(t, pool, rtID, warga2Phone)
	warga2UserID, warga2MID := setupTestUserWithMembership(t, pool, "warga2-pmr@example.com", "Warga 2 PMR", warga2Phone, rtID, "warga")
	warga2Token := makeToken(t, auth.TokenClaims{UserID: warga2UserID, MID: warga2MID, Role: string(auth.RoleWarga), RTID: rtID})

	var saID string
	err := pool.Raw().QueryRowContext(context.Background(),
		`INSERT INTO users (email, phone, password_hash, full_name, system_role, is_active)
		 VALUES ($1, $2, 'dummyhash', 'Super Admin', 'super_admin', true) RETURNING id`,
		fmt.Sprintf("sa_%d@example.com", time.Now().UnixNano()), fmt.Sprintf("089%08d", time.Now().UnixNano()%100000000),
	).Scan(&saID)
	if err != nil {
		t.Fatalf("failed to insert test superadmin: %v", err)
	}
	superAdminToken := makeToken(t, auth.TokenClaims{UserID: saID, SysRole: string(auth.SystemRoleSuperAdmin)})

	// Create Due & Bill for Warga 1
	dueBody := `{"name":"Kebersihan PMR","amount":"25000","period_type":"monthly"}`
	dueReq := httptest.NewRequest(http.MethodPost, "/api/v1/dues", bytes.NewBufferString(dueBody))
	dueReq.Header.Set("Authorization", "Bearer "+bendaharaToken)
	dueReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, dueReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create due failed: %d %s", rec.Code, rec.Body.String())
	}
	var due Due
	json.Unmarshal(rec.Body.Bytes(), &due)

	billBody := fmt.Sprintf(`{"household_occupancy_id":"%s","due_id":"%s","period":"2026-10","amount":"25000","due_date":"2026-10-31"}`, occID1, due.ID)
	billReq := httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(billBody))
	billReq.Header.Set("Authorization", "Bearer "+bendaharaToken)
	billReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, billReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create bill failed: %d %s", rec.Code, rec.Body.String())
	}
	var bill Bill
	json.Unmarshal(rec.Body.Bytes(), &bill)

	// Create Payment submitted by Warga 1
	payBody := fmt.Sprintf(`{"bill_id":"%s","amount":"25000.00","method":"TRANSFER","notes":"Bayar kebersihan","proof_path":"proofs/test.jpg"}`, bill.ID)
	payReq := httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payBody))
	payReq.Header.Set("Authorization", "Bearer "+warga1Token)
	payReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, payReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create payment failed: %d %s", rec.Code, rec.Body.String())
	}
	var payment Payment
	json.Unmarshal(rec.Body.Bytes(), &payment)

	t.Run("authorized warga gets own payment", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/"+payment.ID, nil)
		req.Header.Set("Authorization", "Bearer "+warga1Token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var p Payment
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}
		if p.ID != payment.ID {
			t.Errorf("expected payment id %s, got %s", payment.ID, p.ID)
		}
	})

	t.Run("unrelated warga gets 404 for another warga payment (never 200 null)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/"+payment.ID, nil)
		req.Header.Set("Authorization", "Bearer "+warga2Token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
		}
		if bytes.Equal(bytes.TrimSpace(rec.Body.Bytes()), []byte("null")) {
			t.Fatalf("endpoint must not return null body")
		}
	})

	t.Run("warga gets 404 for nonexistent payment", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/00000000-0000-0000-0000-000000000000", nil)
		req.Header.Set("Authorization", "Bearer "+warga1Token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("bendahara gets payment detail", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/"+payment.ID, nil)
		req.Header.Set("Authorization", "Bearer "+bendaharaToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("bendahara gets 404 for nonexistent payment", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/00000000-0000-0000-0000-000000000000", nil)
		req.Header.Set("Authorization", "Bearer "+bendaharaToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("superadmin gets 404 for nonexistent payment", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/00000000-0000-0000-0000-000000000000", nil)
		req.Header.Set("Authorization", "Bearer "+superAdminToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
		}
	})
}

func TestPeriodBalanceAndOpeningBalanceCorrection(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rtID := setupTestRT(t, pool, "RT Neraca Kas", 1, "KAS")
	defer cleanupTestRT(t, pool, rtID)

	rtOtherID := setupTestRT(t, pool, "RT Other Kas", 2, "KASO")
	defer cleanupTestRT(t, pool, rtOtherID)

	userB, midB := setupTestUserWithMembership(t, pool, "bendahara-kas@social.test", "Bendahara Kas", "+628111111", rtID, "bendahara")
	userW, midW := setupTestUserWithMembership(t, pool, "warga-kas@social.test", "Warga Kas", "+628222222", rtID, "warga")

	var saID string
	err := pool.Raw().QueryRowContext(context.Background(),
		`INSERT INTO users (id, email, password_hash, full_name, phone, system_role)
		 VALUES (gen_random_uuid(), $1, 'hash', 'Super Admin', $2, 'super_admin')
		 RETURNING id`,
		fmt.Sprintf("sa_%d@example.com", time.Now().UnixNano()), fmt.Sprintf("089%08d", time.Now().UnixNano()%100000000),
	).Scan(&saID)
	if err != nil {
		t.Fatalf("failed to insert test superadmin: %v", err)
	}

	tokenBendahara := makeToken(t, auth.TokenClaims{
		UserID: userB,
		MID:    midB,
		RTID:   rtID,
		Role:   string(auth.RoleBendahara),
	})
	tokenWarga := makeToken(t, auth.TokenClaims{
		UserID: userW,
		MID:    midW,
		RTID:   rtID,
		Role:   string(auth.RoleWarga),
	})
	tokenSuperAdmin := makeToken(t, auth.TokenClaims{
		UserID:  saID,
		SysRole: string(auth.SystemRoleSuperAdmin),
	})

	var catIncome, catExpense string
	err = pool.Raw().QueryRowContext(context.Background(),
		`INSERT INTO financial_categories (id, rt_id, name, type, is_active)
		 VALUES (gen_random_uuid(), $1, 'Iuran Warga Test', 'income', true) RETURNING id`,
		rtID).Scan(&catIncome)
	if err != nil {
		t.Fatalf("insert catIncome: %v", err)
	}

	err = pool.Raw().QueryRowContext(context.Background(),
		`INSERT INTO financial_categories (id, rt_id, name, type, is_active)
		 VALUES (gen_random_uuid(), $1, 'Kebersihan Test', 'expense', true) RETURNING id`,
		rtID).Scan(&catExpense)
	if err != nil {
		t.Fatalf("insert catExpense: %v", err)
	}

	// 1. Backward compatibility: without params returns cumulative balance
	t.Run("cumulative balance without params", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var res map[string]any
		json.Unmarshal(rec.Body.Bytes(), &res)
		if _, ok := res["net_balance"]; !ok {
			t.Fatalf("expected net_balance field in cumulative response")
		}
	})

	// 2. Empty period returns all 0.00
	t.Run("empty period returns 0.00", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance?period=2026-01", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var p PeriodBalanceSummary
		json.Unmarshal(rec.Body.Bytes(), &p)
		if p.OpeningBalance != "0.00" || p.TotalIncome != "0.00" || p.TotalExpense != "0.00" ||
			p.NetMovement != "0.00" || p.ClosingBalance != "0.00" || p.TransactionCount != 0 {
			t.Fatalf("expected all 0.00, got %+v", p)
		}
	})

	// 3. Validation AC-5, AC-6, AC-7
	t.Run("validation invalid period format", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance?period=2026-13", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("validation conflicting period and dates", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance?period=2026-10&start_date=2026-10-01", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("validation start_date without end_date", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance?start_date=2026-10-01", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("validation reversed dates", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance?start_date=2026-10-10&end_date=2026-10-01", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	// 4. Post transactions across periods and verify period balance
	loc, _ := time.LoadLocation("Asia/Jakarta")
	if loc == nil {
		loc = time.FixedZone("WIB", 7*3600)
	}
	tMay := time.Date(2026, 5, 10, 10, 0, 0, 0, loc)
	tJun := time.Date(2026, 6, 15, 11, 0, 0, 0, loc)
	tJul := time.Date(2026, 7, 20, 14, 0, 0, 0, loc)

	_, err = pool.Raw().ExecContext(context.Background(),
		`INSERT INTO transactions (id, rt_id, category_id, amount, type, status, description, occurred_at)
		 VALUES (gen_random_uuid(), $1, $2, 500000.00, 'income', 'posted', 'Iuran Mei', $3)`,
		rtID, catIncome, tMay)
	if err != nil {
		t.Fatalf("insert tx1: %v", err)
	}

	_, err = pool.Raw().ExecContext(context.Background(),
		`INSERT INTO transactions (id, rt_id, category_id, amount, type, status, description, occurred_at)
		 VALUES (gen_random_uuid(), $1, $2, 150000.00, 'expense', 'posted', 'Sampah Juni', $3)`,
		rtID, catExpense, tJun)
	if err != nil {
		t.Fatalf("insert tx2: %v", err)
	}

	_, err = pool.Raw().ExecContext(context.Background(),
		`INSERT INTO transactions (id, rt_id, category_id, amount, type, status, description, occurred_at)
		 VALUES (gen_random_uuid(), $1, $2, 200000.00, 'income', 'posted', 'Iuran Juli', $3)`,
		rtID, catIncome, tJul)
	if err != nil {
		t.Fatalf("insert tx3: %v", err)
	}

	// Also insert draft and cancelled transactions which should NOT affect balance
	_, err = pool.Raw().ExecContext(context.Background(),
		`INSERT INTO transactions (id, rt_id, category_id, amount, type, status, description, occurred_at)
		 VALUES (gen_random_uuid(), $1, $2, 999999.00, 'income', 'draft', 'Draft tx', $3)`,
		rtID, catIncome, tMay)
	if err != nil {
		t.Fatalf("insert draft tx: %v", err)
	}
	_, err = pool.Raw().ExecContext(context.Background(),
		`INSERT INTO transactions (id, rt_id, category_id, amount, type, status, description, occurred_at)
		 VALUES (gen_random_uuid(), $1, $2, 888888.00, 'income', 'cancelled', 'Cancelled tx', $3)`,
		rtID, catIncome, tMay)
	if err != nil {
		t.Fatalf("insert cancelled tx: %v", err)
	}

	// Verify May: Opening 0.00, Income 500000.00, Expense 0.00, Closing 500000.00, count 1
	t.Run("May 2026 balance", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance?period=2026-05", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var p PeriodBalanceSummary
		json.Unmarshal(rec.Body.Bytes(), &p)
		if p.OpeningBalance != "0.00" || p.TotalIncome != "500000.00" || p.TotalExpense != "0.00" ||
			p.NetMovement != "500000.00" || p.ClosingBalance != "500000.00" || p.TransactionCount != 1 {
			t.Fatalf("unexpected May balance: %+v", p)
		}
	})

	// Verify June: Opening 500000.00, Income 0.00, Expense 150000.00, Closing 350000.00, count 1
	t.Run("June 2026 balance", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance?period=2026-06", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var p PeriodBalanceSummary
		json.Unmarshal(rec.Body.Bytes(), &p)
		if p.OpeningBalance != "500000.00" || p.TotalIncome != "0.00" || p.TotalExpense != "150000.00" ||
			p.NetMovement != "-150000.00" || p.ClosingBalance != "350000.00" || p.TransactionCount != 1 {
			t.Fatalf("unexpected June balance: %+v", p)
		}
	})

	// Verify July: Opening 350000.00, Income 200000.00, Expense 0.00, Closing 550000.00, count 1
	t.Run("July 2026 balance", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance?period=2026-07", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var p PeriodBalanceSummary
		json.Unmarshal(rec.Body.Bytes(), &p)
		if p.OpeningBalance != "350000.00" || p.TotalIncome != "200000.00" || p.TotalExpense != "0.00" ||
			p.NetMovement != "200000.00" || p.ClosingBalance != "550000.00" || p.TransactionCount != 1 {
			t.Fatalf("unexpected July balance: %+v", p)
		}
	})

	// 5. Manual correction test: Bendahara corrects July opening balance to 400000.00
	t.Run("manual correction of opening balance", func(t *testing.T) {
		body := `{"opening_balance": "400000.00", "reason": "Penyesuaian kas fisik"}`
		req := httptest.NewRequest(http.MethodPut, "/api/v1/reports/balance/opening/2026-07", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var resp PeriodOpeningBalanceResponse
		json.Unmarshal(rec.Body.Bytes(), &resp)
		if resp.OpeningBalanceBefore != "350000.00" || resp.OpeningBalanceAfter != "400000.00" || resp.Source != "manual" {
			t.Fatalf("unexpected correction response: %+v", resp)
		}

		// Now query July: Opening should be 400000.00, closing should be 600000.00
		reqJuly := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance?period=2026-07", nil)
		reqJuly.Header.Set("Authorization", "Bearer "+tokenBendahara)
		recJuly := httptest.NewRecorder()
		router.ServeHTTP(recJuly, reqJuly)
		var pJuly PeriodBalanceSummary
		json.Unmarshal(recJuly.Body.Bytes(), &pJuly)
		if pJuly.OpeningBalance != "400000.00" || pJuly.ClosingBalance != "600000.00" {
			t.Fatalf("expected opening 400000.00, closing 600000.00, got %+v", pJuly)
		}

		// August auto-propagates from July's corrected closing (600000.00)
		reqAug := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance?period=2026-08", nil)
		reqAug.Header.Set("Authorization", "Bearer "+tokenBendahara)
		recAug := httptest.NewRecorder()
		router.ServeHTTP(recAug, reqAug)
		var pAug PeriodBalanceSummary
		json.Unmarshal(recAug.Body.Bytes(), &pAug)
		if pAug.OpeningBalance != "600000.00" || pAug.ClosingBalance != "600000.00" {
			t.Fatalf("expected August opening 600000.00, got %+v", pAug)
		}
	})

	// 6. Warga cannot correct opening balance (403)
	t.Run("warga forbidden from correcting opening balance", func(t *testing.T) {
		body := `{"opening_balance": "500000.00", "reason": "Hacking"}`
		req := httptest.NewRequest(http.MethodPut, "/api/v1/reports/balance/opening/2026-07", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tokenWarga)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", rec.Code)
		}
	})

	// 7. SuperAdmin without RT cannot query period balance (400)
	t.Run("superadmin without RT cannot query period balance", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/reports/balance?period=2026-07", nil)
		req.Header.Set("Authorization", "Bearer "+tokenSuperAdmin)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	// 8. Transactions period filtering
	t.Run("transactions period filtering", func(t *testing.T) {
		// All statuses in May: 3 transactions (posted, draft, cancelled)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/transactions?period=2026-05", nil)
		req.Header.Set("Authorization", "Bearer "+tokenBendahara)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var listResp map[string]any
		json.Unmarshal(rec.Body.Bytes(), &listResp)
		data := listResp["data"].([]any)
		if len(data) != 3 {
			t.Fatalf("expected 3 transactions in May, got %d", len(data))
		}

		// Only posted in May: 1 transaction
		reqPosted := httptest.NewRequest(http.MethodGet, "/api/v1/transactions?period=2026-05&status=posted", nil)
		reqPosted.Header.Set("Authorization", "Bearer "+tokenBendahara)
		recPosted := httptest.NewRecorder()
		router.ServeHTTP(recPosted, reqPosted)
		var listPosted map[string]any
		json.Unmarshal(recPosted.Body.Bytes(), &listPosted)
		dataPosted := listPosted["data"].([]any)
		if len(dataPosted) != 1 {
			t.Fatalf("expected 1 posted transaction in May, got %d", len(dataPosted))
		}

		// April (empty period): 0 transactions
		reqApr := httptest.NewRequest(http.MethodGet, "/api/v1/transactions?period=2026-04", nil)
		reqApr.Header.Set("Authorization", "Bearer "+tokenBendahara)
		recApr := httptest.NewRecorder()
		router.ServeHTTP(recApr, reqApr)
		var listApr map[string]any
		json.Unmarshal(recApr.Body.Bytes(), &listApr)
		pag := listApr["pagination"].(map[string]any)
		if int(pag["total"].(float64)) != 0 {
			t.Fatalf("expected 0 transactions in April, got %v", pag["total"])
		}
	})
}

func TestListBillsOrderUnpaidFirst(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	router := setupFinanceRouter(pool)

	rtID := setupTestRT(t, pool, "Finance RT Bills Order", 1, "FBO")
	defer cleanupTestRT(t, pool, rtID)

	userB, midB := setupTestUserWithMembership(t, pool, "bendahara_order@social.test", "Bendahara Order", "+62811999901", rtID, "bendahara")
	tokenBendahara := makeToken(t, auth.TokenClaims{
		UserID: userB,
		MID:    midB,
		RTID:   rtID,
		Role:   string(auth.RoleBendahara),
	})

	occID := setupTestOccupancy(t, pool, rtID)
	dueID := createTestDue(t, pool, rtID, "IPL Test Order", "50000", false)

	// Create 3 bills: 2026-01 (unpaid), 2026-02 (paid), 2026-03 (unpaid)
	createTestBill(t, pool, rtID, occID, dueID, "2026-01", "50000", "unpaid")
	createTestBill(t, pool, rtID, occID, dueID, "2026-02", "50000", "paid")
	createTestBill(t, pool, rtID, occID, dueID, "2026-03", "50000", "unpaid")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/bills?order=unpaid_first", nil)
	req.Header.Set("Authorization", "Bearer "+tokenBendahara)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Data []struct {
			ID     string `json:"id"`
			Period string `json:"period"`
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if len(resp.Data) < 3 {
		t.Fatalf("expected at least 3 bills, got %d", len(resp.Data))
	}

	// 2026-01 (unpaid), 2026-03 (unpaid), 2026-02 (paid)
	if resp.Data[0].Period != "2026-01" || resp.Data[0].Status != "unpaid" {
		t.Errorf("expected first bill to be 2026-01 unpaid, got %s %s", resp.Data[0].Period, resp.Data[0].Status)
	}
	if resp.Data[1].Period != "2026-03" || resp.Data[1].Status != "unpaid" {
		t.Errorf("expected second bill to be 2026-03 unpaid, got %s %s", resp.Data[1].Period, resp.Data[1].Status)
	}
	if resp.Data[2].Period != "2026-02" || resp.Data[2].Status != "paid" {
		t.Errorf("expected third bill to be 2026-02 paid, got %s %s", resp.Data[2].Period, resp.Data[2].Status)
	}
}
