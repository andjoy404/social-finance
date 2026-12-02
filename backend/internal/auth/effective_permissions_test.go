package auth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"social-finance/internal/auth"
	"social-finance/internal/database"
	"social-finance/internal/devseed"
	"social-finance/internal/testutil"
)

func setupEffectivePermissionTest(t *testing.T) (*auth.Handler, *database.Pool) {
	t.Helper()
	handler := setupTestDBWithSeed(t)
	pool := testutil.GetTestPool(t)
	if _, err := devseed.Run(context.Background(), pool, "test"); err != nil {
		t.Fatalf("ensure canonical permission seed: %v", err)
	}
	// Remove stale notification.manage grants for wakil_ketua and bendahara
	// that may exist in the test database from before migration 062 was corrected.
	// Fresh databases created with the corrected migration will not have these.
	_, err := pool.Raw().ExecContext(context.Background(), `
		DELETE FROM position_permissions
		WHERE permission_id = (SELECT id FROM permission_types WHERE code = 'notification.manage')
		  AND position IN ('wakil_ketua', 'bendahara')
	`)
	if err != nil {
		t.Fatalf("clean stale notification.manage grants: %v", err)
	}

	previousPool := auth.AuthDBPool
	auth.AuthDBPool = pool
	t.Cleanup(func() { auth.AuthDBPool = previousPool })
	return handler, pool
}

func TestMeReturnsEffectiveFinancePermissions(t *testing.T) {
	handler, pool := setupEffectivePermissionTest(t)

	tests := []struct {
		email       string
		wantRole    string
		wantJabatan string
		want        []string
	}{
		{
			email:       "ketua-001@local.com",
			wantRole:    "pengurus",
			wantJabatan: "ketua",
			want: []string{
				"finance.read", "finance.create", "finance.update", "finance.approve",
				"notification.manage", "notification.read",
				"activities.read", "activities.create", "activities.update", "activities.publish", "activities.cancel", "activities.delete",
				"announcements.read", "announcements.create", "announcements.update", "announcements.publish", "announcements.archive", "announcements.delete",
				"banner_templates.read", "banner_templates.manage",
				"organization.read", "organization.contact.read",
				"security.schedule.read", "security.schedule.write", "security.device.manage", "security.correction", "security.guest_book", "resident.profile_photo.manage",
				"patrol.read", "patrol.template.manage", "paket.read",
			},
		},
		{
			email:       "wakil-ketua-001@local.com",
			wantRole:    "pengurus",
			wantJabatan: "wakil_ketua",
			want: []string{
				"finance.read", "finance.create", "finance.update", "finance.approve",
				"notification.read",
				"activities.read", "announcements.read", "banner_templates.read", "organization.read",
			},
		},
		{
			email:       "sekretaris-001@local.com",
			wantRole:    "pengurus",
			wantJabatan: "sekretaris",
			want: []string{
				"finance.read", "notification.manage", "notification.read",
				"activities.read", "activities.create", "activities.update", "activities.publish", "activities.cancel", "activities.delete",
				"announcements.read", "announcements.create", "announcements.update", "announcements.publish", "announcements.archive", "announcements.delete",
				"banner_templates.read", "organization.read", "organization.contact.read",
				"patrol.read", "paket.read",
			},
		},
		{
			email:       "bendahara-001@local.com",
			wantRole:    "pengurus",
			wantJabatan: "bendahara",
			want: []string{
				"finance.read", "finance.create", "finance.update", "finance.approve",
				"notification.read",
				"activities.read", "announcements.read", "banner_templates.read", "organization.read",
				"patrol.read", "paket.read",
			},
		},
		{
			email:    "warga.rt01@local.com",
			wantRole: "warga",
			want: []string{
				"finance.read", "activities.read", "announcements.read", "banner_templates.read", "organization.read",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.email, func(t *testing.T) {
			loginBody, _ := json.Marshal(map[string]string{
				"email":    tc.email,
				"password": devseed.DefaultSeedPassword,
			})
			loginResponse := httptest.NewRecorder()
			handler.Login().ServeHTTP(loginResponse, httptest.NewRequest(
				http.MethodPost,
				"/api/v1/auth/login",
				bytes.NewReader(loginBody),
			))
			if loginResponse.Code != http.StatusOK {
				t.Fatalf("login status = %d, body = %s", loginResponse.Code, loginResponse.Body.String())
			}

			var tokens struct {
				AccessToken string `json:"access_token"`
			}
			if err := json.Unmarshal(loginResponse.Body.Bytes(), &tokens); err != nil {
				t.Fatalf("decode login: %v", err)
			}

			meResponse := httptest.NewRecorder()
			meRequest := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
			meRequest.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
			auth.RequireAuth(handler.Me()).ServeHTTP(meResponse, meRequest)
			if meResponse.Code != http.StatusOK {
				t.Fatalf("/auth/me status = %d, body = %s", meResponse.Code, meResponse.Body.String())
			}

			var profile struct {
				Email                string   `json:"email"`
				Role                 string   `json:"role"`
				Jabatan              *string  `json:"jabatan"`
				RTID                 string   `json:"rt_id"`
				EffectivePermissions []string `json:"effective_permissions"`
			}
			if err := json.Unmarshal(meResponse.Body.Bytes(), &profile); err != nil {
				t.Fatalf("decode /auth/me: %v", err)
			}
			if profile.Email != tc.email || profile.Role != tc.wantRole || profile.RTID == "" {
				t.Fatalf("legacy profile fields changed: %+v", profile)
			}
			if tc.wantJabatan != "" &&
				(profile.Jabatan == nil || *profile.Jabatan != tc.wantJabatan) {
				t.Fatalf("jabatan = %v, want %q", profile.Jabatan, tc.wantJabatan)
			}
			if !reflect.DeepEqual(profile.EffectivePermissions, tc.want) {
				t.Errorf("effective_permissions = %v, want %v", profile.EffectivePermissions, tc.want)
			}
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := pool.BeginTx(ctx)
	if err != nil {
		t.Fatalf("begin transaction for super admin resolver test: %v", err)
	}
	defer tx.Rollback()
	got, err := auth.NewPermissionResolver(nil).HasPermission(
		ctx,
		tx,
		&auth.AuthContext{SystemRole: auth.SystemRoleSuperAdmin},
		"finance.update",
	)
	if err != nil || !got {
		t.Fatalf("super admin existing resolver bypass: allowed=%t, err=%v", got, err)
	}
}

func TestFinanceManagementPermissionMiddlewareRejectsReadOnlyPosition(t *testing.T) {
	_, pool := setupEffectivePermissionTest(t)

	tests := []struct {
		email       string
		wantStatus  int
		wantJabatan string
	}{
		{email: "ketua-001@local.com", wantStatus: http.StatusNoContent, wantJabatan: "ketua"},
		{email: "sekretaris-001@local.com", wantStatus: http.StatusForbidden, wantJabatan: "sekretaris"},
	}
	for _, tc := range tests {
		t.Run(tc.email, func(t *testing.T) {
			var ac auth.AuthContext
			err := pool.Raw().QueryRowContext(
				context.Background(),
				`SELECT u.id, urm.id, urm.rt_id, urm.role, urm.jabatan
				 FROM users u
				 JOIN user_rt_memberships urm ON urm.user_id = u.id AND urm.is_active = true
				 WHERE u.email = $1 AND urm.jabatan = $2`,
				tc.email,
				tc.wantJabatan,
			).Scan(&ac.UserID, &ac.MembershipID, &ac.RTID, &ac.TenantRole, &ac.Jabatan)
			if err != nil {
				t.Fatalf("load permission fixture: %v", err)
			}

			handler := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}))
			handler = auth.RequireRole(auth.RoleBendahara, auth.RolePengurus)(handler)
			handler = auth.RequirePermission(pool, "finance.approve")(handler)
			handler = auth.RequirePermission(pool, "finance.update")(handler)
			handler = auth.RequirePermission(pool, "finance.create")(handler)

			request := httptest.NewRequest(http.MethodPost, "/api/v1/dues", nil)
			request = request.WithContext(context.WithValue(
				request.Context(),
				auth.AuthContextKey,
				&ac,
			))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", response.Code, tc.wantStatus, response.Body.String())
			}
		})
	}
}

func TestMeSystemSuperAdminUsesExistingPermissionBypass(t *testing.T) {
	handler, pool := setupEffectivePermissionTest(t)
	var userID string
	if err := pool.Raw().QueryRowContext(
		context.Background(),
		`INSERT INTO users (id, email, phone, password_hash, full_name, system_role, is_active)
		 VALUES (gen_random_uuid(), $1, NULL, 'dummy', 'Test Admin', 'super_admin', true)
		 RETURNING id`,
		fmt.Sprintf("effective-permission-system-admin-%d@local.com", time.Now().UnixNano()),
	).Scan(&userID); err != nil {
		t.Fatalf("insert system-only super admin fixture: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request = request.WithContext(context.WithValue(
		request.Context(),
		auth.AuthContextKey,
		&auth.AuthContext{
			UserID:     userID,
			SystemRole: auth.SystemRoleSuperAdmin,
		},
	))
	response := httptest.NewRecorder()
	handler.Me().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("/auth/me status = %d, body = %s", response.Code, response.Body.String())
	}

	var profile struct {
		EffectivePermissions []string `json:"effective_permissions"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &profile); err != nil {
		t.Fatalf("decode /auth/me response: %v", err)
	}
	want := []string{
		"finance.read", "finance.create", "finance.update", "finance.approve",
		"notification.manage", "notification.read",
		"activities.read", "activities.create", "activities.update", "activities.publish", "activities.cancel", "activities.delete",
		"announcements.read", "announcements.create", "announcements.update", "announcements.publish", "announcements.archive", "announcements.delete",
		"banner_templates.read", "banner_templates.manage",
		"organization.read", "organization.contact.read",
		"rw.monitoring.read", "rw.monitoring.notes.write", "rw.monitoring.export",
		"security.attendance", "security.schedule.read", "security.schedule.write", "security.device.manage", "security.correction", "security.guest_book", "resident.profile_photo.manage",
		"patrol.create", "patrol.read", "patrol.template.manage", "paket.create", "paket.read", "paket.status_change",
	}
	if !reflect.DeepEqual(profile.EffectivePermissions, want) {
		t.Fatalf("super admin effective_permissions = %v, want %v", profile.EffectivePermissions, want)
	}
}

func TestMeKetuaWithWargaRoleGetsEffectiveFinancePermissions(t *testing.T) {
	handler, pool := setupEffectivePermissionTest(t)
	var userID, rtID, membershipID string
	err := pool.Raw().QueryRowContext(
		context.Background(),
		`INSERT INTO users (id, email, password_hash, full_name, system_role, is_active)
		 VALUES (gen_random_uuid(), $1, 'dummy', 'Ketua Warga', NULL, true)
		 RETURNING id`,
		fmt.Sprintf("ketua-warga-%d@local.com", time.Now().UnixNano()),
	).Scan(&userID)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	err = pool.Raw().QueryRowContext(context.Background(), `SELECT id FROM rts LIMIT 1`).Scan(&rtID)
	if err != nil {
		t.Fatalf("get rt: %v", err)
	}
	err = pool.Raw().QueryRowContext(
		context.Background(),
		`INSERT INTO user_rt_memberships (id, user_id, rt_id, role, jabatan, is_active)
		 VALUES (gen_random_uuid(), $1, $2, 'warga', 'ketua', true)
		 RETURNING id`,
		userID, rtID,
	).Scan(&membershipID)
	if err != nil {
		t.Fatalf("insert membership: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request = request.WithContext(context.WithValue(
		request.Context(),
		auth.AuthContextKey,
		&auth.AuthContext{
			UserID:       userID,
			MembershipID: membershipID,
			RTID:         rtID,
			TenantRole:   auth.RoleWarga,
			Jabatan:      auth.JabatanKetua,
		},
	))
	response := httptest.NewRecorder()
	handler.Me().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("/auth/me status = %d, body = %s", response.Code, response.Body.String())
	}

	var profile struct {
		EffectivePermissions []string `json:"effective_permissions"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &profile); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	want := []string{
		"finance.read", "finance.create", "finance.update", "finance.approve",
		"notification.manage", "notification.read",
		"activities.read", "activities.create", "activities.update", "activities.publish", "activities.cancel", "activities.delete",
		"announcements.read", "announcements.create", "announcements.update", "announcements.publish", "announcements.archive", "announcements.delete",
		"banner_templates.read", "banner_templates.manage",
		"organization.read", "organization.contact.read",
		"security.schedule.read", "security.schedule.write", "security.device.manage", "security.correction", "security.guest_book", "resident.profile_photo.manage",
		"patrol.read", "patrol.template.manage", "paket.read",
	}
	if !reflect.DeepEqual(profile.EffectivePermissions, want) {
		t.Fatalf("effective_permissions = %v, want %v", profile.EffectivePermissions, want)
	}
}

func TestSosialAndOperasionalFinanceReadRegression(t *testing.T) {
	handler, pool := setupEffectivePermissionTest(t)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Verify SyncBaselinePositionPermissions is additive and idempotent.
	if err := auth.SyncBaselinePositionPermissions(ctx, pool); err != nil {
		t.Fatalf("SyncBaselinePositionPermissions first run: %v", err)
	}
	if err := auth.SyncBaselinePositionPermissions(ctx, pool); err != nil {
		t.Fatalf("SyncBaselinePositionPermissions second run (idempotent): %v", err)
	}

	var rtID string
	if err := pool.Raw().QueryRowContext(ctx, `SELECT id FROM rts WHERE is_active = true LIMIT 1`).Scan(&rtID); err != nil {
		t.Fatalf("get active rt: %v", err)
	}

	passHash, err := auth.Hash("TestPass123!")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	hasPerm := func(perms []string, target string) bool {
		for _, p := range perms {
			if p == target {
				return true
			}
		}
		return false
	}

	for _, tc := range []struct {
		name           string
		jabatan        string
		wantFinance    bool
		forbidWrite    bool
	}{
		{name: "sosial", jabatan: "sosial", wantFinance: true, forbidWrite: true},
		{name: "operasional", jabatan: "operasional", wantFinance: true, forbidWrite: true},
		{name: "keamanan_no_privilege_expansion", jabatan: "keamanan", wantFinance: false, forbidWrite: true},
		{name: "kebersihan_no_privilege_expansion", jabatan: "kebersihan", wantFinance: false, forbidWrite: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			email := fmt.Sprintf("perm-regression-%s-%d@local.test", tc.jabatan, time.Now().UnixNano())
			var userID string
			if err := pool.Raw().QueryRowContext(ctx, `
				INSERT INTO users (id, email, full_name, password_hash, is_active)
				VALUES (gen_random_uuid(), $1, $2, $3, true)
				RETURNING id
			`, email, "Regression "+tc.jabatan, passHash).Scan(&userID); err != nil {
				t.Fatalf("insert user: %v", err)
			}
			t.Cleanup(func() {
				_, _ = pool.Raw().ExecContext(context.Background(), `DELETE FROM refresh_tokens WHERE user_id = $1`, userID)
				_, _ = pool.Raw().ExecContext(context.Background(), `DELETE FROM user_rt_memberships WHERE user_id = $1`, userID)
				_, _ = pool.Raw().ExecContext(context.Background(), `DELETE FROM users WHERE id = $1`, userID)
			})

			if _, err := pool.Raw().ExecContext(ctx, `
				INSERT INTO user_rt_memberships (id, user_id, rt_id, role, jabatan, is_active)
				VALUES (gen_random_uuid(), $1, $2, 'warga', $3, true)
			`, userID, rtID, tc.jabatan); err != nil {
				t.Fatalf("insert membership: %v", err)
			}

			// 1. Login response must include consistent effective_permissions.
			loginBody, _ := json.Marshal(map[string]string{
				"email":    email,
				"password": "TestPass123!",
			})
			loginRec := httptest.NewRecorder()
			handler.Login().ServeHTTP(loginRec, httptest.NewRequest(
				http.MethodPost,
				"/api/v1/auth/login",
				bytes.NewReader(loginBody),
			))
			if loginRec.Code != http.StatusOK {
				t.Fatalf("login status = %d, body = %s", loginRec.Code, loginRec.Body.String())
			}

			var loginResp struct {
				AccessToken string `json:"access_token"`
				User        struct {
					EffectivePermissions []string `json:"effective_permissions"`
				} `json:"user"`
			}
			if err := json.Unmarshal(loginRec.Body.Bytes(), &loginResp); err != nil {
				t.Fatalf("decode login: %v", err)
			}

			// 2. /auth/me response must match login effective_permissions.
			meRec := httptest.NewRecorder()
			meReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
			meReq.Header.Set("Authorization", "Bearer "+loginResp.AccessToken)
			auth.RequireAuth(handler.Me()).ServeHTTP(meRec, meReq)
			if meRec.Code != http.StatusOK {
				t.Fatalf("/auth/me status = %d, body = %s", meRec.Code, meRec.Body.String())
			}

			var meResp struct {
				EffectivePermissions []string `json:"effective_permissions"`
			}
			if err := json.Unmarshal(meRec.Body.Bytes(), &meResp); err != nil {
				t.Fatalf("decode /auth/me: %v", err)
			}

			if !reflect.DeepEqual(loginResp.User.EffectivePermissions, meResp.EffectivePermissions) {
				t.Errorf("login effective_permissions %v != /auth/me effective_permissions %v",
					loginResp.User.EffectivePermissions, meResp.EffectivePermissions)
			}

			if got := hasPerm(meResp.EffectivePermissions, "finance.read"); got != tc.wantFinance {
				t.Errorf("%s finance.read = %v, want %v (perms=%v)",
					tc.jabatan, got, tc.wantFinance, meResp.EffectivePermissions)
			}

			if tc.forbidWrite {
				for _, forbidden := range []string{"finance.create", "finance.update", "finance.approve"} {
					if hasPerm(meResp.EffectivePermissions, forbidden) {
						t.Errorf("%s must NOT have %s (perms=%v)",
							tc.jabatan, forbidden, meResp.EffectivePermissions)
					}
				}
			}
		})
	}
}
