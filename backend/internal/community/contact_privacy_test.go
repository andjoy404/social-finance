package community

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"social-finance/internal/auth"
	"social-finance/internal/testutil"
)

func TestOrganizationStructure_ContactPrivacyExactKetuaOnly(t *testing.T) {
	acKetua := &auth.AuthContext{SystemRole: "user", Jabatan: "ketua", RTID: "rt-1"}
	acKetuaRT := &auth.AuthContext{SystemRole: "user", Jabatan: "ketua_rt", RTID: "rt-1"}
	acSekretaris := &auth.AuthContext{SystemRole: "user", Jabatan: "sekretaris", RTID: "rt-1"}
	acBendahara := &auth.AuthContext{SystemRole: "user", Jabatan: "bendahara", RTID: "rt-1"}
	acWarga := &auth.AuthContext{SystemRole: "user", Jabatan: "warga", RTID: "rt-1"}
	acSA := &auth.AuthContext{SystemRole: auth.SystemRoleSuperAdmin, Jabatan: "ketua", RTID: "rt-1"}

	h := &Handler{}
	if !h.hasContactPermission(context.Background(), acKetua) {
		t.Fatalf("exact ketua must have contact permission")
	}
	for name, ac := range map[string]*auth.AuthContext{
		"ketua_rt alias": acKetuaRT,
		"sekretaris":     acSekretaris,
		"bendahara":      acBendahara,
		"warga":          acWarga,
		"super_admin":    acSA,
	} {
		if h.hasContactPermission(context.Background(), ac) {
			t.Fatalf("%s must NOT have contact permission", name)
		}
	}
}

func TestHomeDashboard_ExposesSecurityOnDutyPhoneToAllRoles(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	var rtID string
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100000000)
	err := pool.Raw().QueryRowContext(
		ctx,
		`INSERT INTO rts (name, rt, rw, is_active) VALUES ($1, $2, $3, true) RETURNING id`,
		"RT OnDutyPhone "+suffix,
		suffix[len(suffix)-3:],
		9000+time.Now().UnixNano()%999,
	).Scan(&rtID)
	if err != nil {
		t.Fatalf("insert rt: %v", err)
	}

	phone := "081234567890"
	blankPhone := "   "
	repo := &Repository{pool: pool}
	svc := NewService(repo, nil)
	svc.WithOnDutyReader(func(ctx context.Context, gotRTID string) ([]SecurityOfficer, error) {
		return []SecurityOfficer{
			{UserID: "u-sec-1", FullName: "Pak Satpam 1", PhoneNumber: &phone},
			{UserID: "u-sec-2", FullName: "Pak Satpam 2", PhoneNumber: &blankPhone},
		}, nil
	})

	roles := []struct {
		name           string
		role           string
		jabatan        string
		canViewContact bool
	}{
		{"warga", "warga", "", false},
		{"bendahara", "pengurus", "bendahara", false},
		{"sekretaris", "pengurus", "sekretaris", false},
		{"keamanan", "pengurus", "keamanan", false},
		{"ketua", "pengurus", "ketua", true},
		{"super_admin", "super_admin", "", false},
	}

	for _, tc := range roles {
		t.Run(tc.name, func(t *testing.T) {
			data, err := svc.GetHomeDashboard(ctx, rtID, "User "+tc.name, tc.role, tc.jabatan, tc.canViewContact)
			if err != nil {
				t.Fatalf("unexpected error for %s: %v", tc.name, err)
			}
			if !data.SecurityOnDuty.IsAvailable || len(data.SecurityOnDuty.Officers) != 2 {
				t.Fatalf("expected 2 on-duty officers for %s, got %+v", tc.name, data.SecurityOnDuty)
			}
			got1 := data.SecurityOnDuty.Officers[0].PhoneNumber
			if got1 == nil || *got1 != phone {
				t.Fatalf("%s: expected on-duty phone %q, got %v", tc.name, phone, got1)
			}
			got2 := data.SecurityOnDuty.Officers[1].PhoneNumber
			if got2 != nil {
				t.Fatalf("%s: expected whitespace-only phone to normalize to nil, got %q", tc.name, *got2)
			}
		})
	}
}

func TestOrganizationStructure_ExposesOnlyKeamananPhoneToAllRoles(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	var rtID string
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100000000)
	err := pool.Raw().QueryRowContext(
		ctx,
		`INSERT INTO rts (name, rt, rw, is_active) VALUES ($1, $2, $3, true) RETURNING id`,
		"RT OrgPhone "+suffix,
		suffix[len(suffix)-3:],
		8000+time.Now().UnixNano()%999,
	).Scan(&rtID)
	if err != nil {
		t.Fatalf("insert rt: %v", err)
	}

	insertMember := func(email, fullName, userPhone, residentPhone, jabatan string) {
		t.Helper()
		var userID string
		var uPhoneArg any
		if userPhone != "" {
			uPhoneArg = userPhone
		}
		err := pool.Raw().QueryRowContext(
			ctx,
			`INSERT INTO users (email, password_hash, full_name, phone, is_active)
			 VALUES ($1, 'hash', $2, $3, true) RETURNING id`,
			email, fullName, uPhoneArg,
		).Scan(&userID)
		if err != nil {
			t.Fatalf("insert user %s: %v", jabatan, err)
		}
		_, err = pool.Raw().ExecContext(
			ctx,
			`INSERT INTO user_rt_memberships (user_id, rt_id, role, jabatan, is_active)
			 VALUES ($1, $2, 'pengurus', $3, true)`,
			userID, rtID, jabatan,
		)
		if err != nil {
			t.Fatalf("insert membership %s: %v", jabatan, err)
		}
		if residentPhone != "" {
			_, err = pool.Raw().ExecContext(
				ctx,
				`INSERT INTO residents (rt_id, user_id, full_name, phone, email, is_active)
				 VALUES ($1, $2, $3, $4, $5, true)`,
				rtID, userID, fullName, residentPhone, email,
			)
			if err != nil {
				t.Fatalf("insert resident %s: %v", jabatan, err)
			}
		}
	}

	insertMember("ketua-"+suffix+"@test.local", "Pak Ketua", "081111111111", "", "ketua")
	insertMember("sek-"+suffix+"@test.local", "Bu Sekretaris", "082222222222", "", "sekretaris")
	insertMember("bend-"+suffix+"@test.local", "Pak Bendahara", "083333333333", "", "bendahara")
	insertMember("keb-"+suffix+"@test.local", "Pak Kebersihan", "084444444444", "", "kebersihan")
	insertMember("ops-"+suffix+"@test.local", "Pak Operasional", "085555555555", "", "operasional")
	insertMember("sec1-"+suffix+"@test.local", "Pak Keamanan UserPhone", "086666666666", "", "keamanan")
	insertMember("sec2-"+suffix+"@test.local", "Pak Keamanan ResPhone", "", "087777777777", "keamanan")
	insertMember("sec3-"+suffix+"@test.local", "Pak Keamanan NoPhone", "", "", "keamanan")

	repo := &Repository{pool: pool}

	for _, canViewContact := range []bool{false, true} {
		label := "non_ketua"
		if canViewContact {
			label = "ketua"
		}
		t.Run(label, func(t *testing.T) {
			org, err := repo.GetOrganizationStructure(ctx, nil, rtID, canViewContact)
			if err != nil {
				t.Fatalf("GetOrganizationStructure(%v) failed: %v", canViewContact, err)
			}
			nodeByPos := make(map[string]OrgNode, len(org.Nodes))
			for _, n := range org.Nodes {
				nodeByPos[n.Position] = n
			}

			// Non-Keamanan nodes MUST NOT expose phone numbers
			for _, nonSecPos := range []string{"ketua", "sekretaris", "bendahara", "kebersihan", "operasional"} {
				node, ok := nodeByPos[nonSecPos]
				if !ok || len(node.Members) == 0 {
					t.Fatalf("expected member in node %s", nonSecPos)
				}
				for _, m := range node.Members {
					if m.Phone != nil {
						t.Fatalf("privacy leak: node %s exposed phone %q for %s", nonSecPos, *m.Phone, label)
					}
				}
			}

			// Keamanan node MUST expose phone for officers with phone (from user or resident), nil if empty
			secNode, ok := nodeByPos["keamanan"]
			if !ok || len(secNode.Members) != 3 {
				t.Fatalf("expected 3 keamanan members, got %+v", secNode.Members)
			}
			phoneByName := map[string]*string{}
			for _, m := range secNode.Members {
				phoneByName[m.FullName] = m.Phone
			}
			if p := phoneByName["Pak Keamanan UserPhone"]; p == nil || *p != "086666666666" {
				t.Fatalf("expected user phone for Pak Keamanan UserPhone, got %v", p)
			}
			if p := phoneByName["Pak Keamanan ResPhone"]; p == nil || *p != "087777777777" {
				t.Fatalf("expected resident fallback phone for Pak Keamanan ResPhone, got %v", p)
			}
			if p := phoneByName["Pak Keamanan NoPhone"]; p != nil {
				t.Fatalf("expected nil phone for Pak Keamanan NoPhone, got %q", *p)
			}
		})
	}
}

func TestCommunityHandlers_RejectUnauthenticatedRequests(t *testing.T) {
	h := &Handler{}

	for _, tc := range []struct {
		name    string
		path    string
		handler http.HandlerFunc
	}{
		{"home_dashboard", "/api/v1/home/dashboard", h.GetHomeDashboard},
		{"organization_structure", "/api/v1/organization-structure", h.GetOrganizationStructure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			tc.handler(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s: expected 401 Unauthorized without auth context, got %d", tc.name, rec.Code)
			}
		})
	}
}
