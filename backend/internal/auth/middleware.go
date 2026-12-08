package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"social-finance/internal/database"
	httpx "social-finance/internal/http"
)

const authContextKey = "auth"

// AuthContextKey is the context key used by handlers to retrieve the principal.
var AuthContextKey = authContextKey

// RequireAuth is a Chi middleware that extracts and validates the Bearer token.
// On success, it attaches an AuthContext to the request context and continues.
// Returns 401 for missing, expired, or invalid tokens.
func RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := r.Header.Get("Authorization")
		if raw == "" {
			httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authorization header")
			return
		}

		parts := strings.SplitN(raw, " ", 2)
		if len(parts) != 2 || parts[0] != "Bearer" {
			httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "invalid authorization scheme")
			return
		}

		claims, err := ParseAndVerifyAccessToken(parts[1])
		if err != nil {
			switch err {
			case ErrExpiredToken:
				httpx.ErrorJSON(w, http.StatusUnauthorized, "token_expired", "access token expired")
			default:
				httpx.ErrorJSON(w, http.StatusUnauthorized, "invalid_token", "authentication failed")
			}
			return
		}

		// Validate the authenticated identity still exists and is active.
		// This closes the stale-jwt gap: JWT signature verification is
		// cryptographic only — it does not check whether the user or their
		// membership still exists in the database.
		validateCtx, validateCancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer validateCancel()

		// Fail-closed: if AuthDBPool is nil, block the request instead of
		// trusting the JWT blindly. In production AuthDBPool is always set
		// during startup before ListenAndServe() begins; in tests that do not
		// wire the pool, this guard prevents a nil-panic.
		if AuthDBPool == nil {
			httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "identity validation unavailable")
			return
		}

		tx, err := AuthDBPool.BeginTx(validateCtx)
		if err != nil {
			httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "could not begin transaction")
			return
		}
		if err := ValidateIdentity(validateCtx, tx, claims.UserID, claims.MID); err != nil {
			tx.Rollback()
			if err == ErrNotAuthorized {
				httpx.ErrorJSON(w, http.StatusUnauthorized, "identity_invalid", "user not found or inactive")
			} else {
				httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "identity validation failed")
			}
			return
		}
		tx.Rollback()

		// ── RW context ──────────────────────────────────────────────
		// Parse the RWContext JSON string from the token claims.
		// Empty string (or missing claim) → nil memberships (backward compatible).
		// Invalid JSON → treated as empty (do not crash; handler-level middleware
		// enforces 403 on RW endpoints for missing/empty RWContext).
		var rwContextFromToken []RWMembership
		if claims.RWContext != "" {
			if err := json.Unmarshal([]byte(claims.RWContext), &rwContextFromToken); err != nil {
				// Malformed RWContext — treat as empty, not a hard failure.
				rwContextFromToken = nil
			}
		}

		// ── Per-request RW membership validation ────────────────────
		// Re-validate every RW membership claimed in the JWT against the
		// database. This is the revocation-safe layer — if a user's RW
		// membership is deactivated or revoked, subsequent requests with
		// the same stale JWT will silently drop that membership from the
		// context. The user's existing RT access is unaffected.
		//
		// We re-run the same logic as loadRWMemberships so that both
		// explicit and inferred memberships are re-validated on every
		// request, with their Source field preserved.
		var validRWMemberships []RWMembership

		// 1. Validate explicit memberships from user_rw_memberships.
		if len(rwContextFromToken) > 0 {
			rwIDs := make(map[string]bool, len(rwContextFromToken))
			for _, m := range rwContextFromToken {
				rwIDs[m.RWID] = true
			}
			ids := make([]string, 0, len(rwIDs))
			for id := range rwIDs {
				ids = append(ids, id)
			}

			if len(ids) > 0 && AuthDBPool != nil {
				placeholders := make([]string, len(ids))
				args := make([]interface{}, len(ids))
				for i, id := range ids {
					placeholders[i] = fmt.Sprintf("$%d", i+2)
					args[i] = id
				}
				q := fmt.Sprintf(
					`SELECT rw_id, jabatan FROM user_rw_memberships
					 WHERE user_id = $1 AND rw_id IN (%s) AND is_active = true`,
					strings.Join(placeholders, ","),
				)
				args = append([]interface{}{claims.UserID}, args...)

				rows, err := AuthDBPool.Raw().QueryContext(validateCtx, q, args...)
				if err == nil {
					defer rows.Close()
					validSet := make(map[string]string, len(ids))
					for rows.Next() {
						var rwID, jabatan string
						if err := rows.Scan(&rwID, &jabatan); err == nil {
							validSet[rwID] = jabatan
						}
					}
					for _, tc := range rwContextFromToken {
						if j, ok := validSet[tc.RWID]; ok {
							// Preserve Source from the token: explicit remains explicit.
							validRWMemberships = append(validRWMemberships, RWMembership{
								RWID:    tc.RWID,
								Jabatan: j,
								Source:  tc.Source,
							})
						}
					}
				}
			}
		}

		// 2. Re-infer RW memberships from the user's active RT membership.
		//    This ensures RT officials get their inferred RW membership
		//    validated on every request (not just at login time).
		if AuthDBPool != nil {
			rtRows, err := AuthDBPool.Raw().QueryContext(validateCtx, `
				SELECT urm.role, urm.jabatan, r.rw_id
				FROM user_rt_memberships urm
				JOIN rts r ON r.id = urm.rt_id
				WHERE urm.user_id = $1
				  AND urm.is_active = true
				  AND urm.jabatan IS NOT NULL
				  AND urm.jabatan != ''
			`, claims.UserID)
			if err == nil {
				defer rtRows.Close()
				// Collect already-validated explicit memberships to avoid duplicates.
				existingRWIDs := make(map[string]struct{})
				for _, m := range validRWMemberships {
					existingRWIDs[m.RWID] = struct{}{}
				}

				for rtRows.Next() {
					var rtRole, rtJabatan, rtRWID string
					if err := rtRows.Scan(&rtRole, &rtJabatan, &rtRWID); err != nil {
						continue
					}
					// Only eligible RT positions can infer RW access.
					if !IsEligibleRTJabatan(rtRole, rtJabatan) {
						continue
					}
					// Skip if already have an explicit membership for this RW.
					if _, dup := existingRWIDs[rtRWID]; dup {
						continue
					}
					// Validate the RT's RW is active.
					var rwNumber int
					var rwName string
					var rwActive bool
					err = AuthDBPool.Raw().QueryRowContext(validateCtx,
						`SELECT rw_number, name, is_active FROM rws WHERE id = $1`,
						rtRWID,
					).Scan(&rwNumber, &rwName, &rwActive)
					if err != nil {
						if err == sql.ErrNoRows {
							continue
						}
						continue
					}
					if !rwActive {
						continue
					}
					existingRWIDs[rtRWID] = struct{}{}
					validRWMemberships = append(validRWMemberships, RWMembership{
						RWID:     rtRWID,
						RWNumber: rwNumber,
						RWName:   rwName,
						Jabatan:  rtJabatan,
						Source:   RWMembershipSourceRTInferred,
					})
				}
				// Log inference errors silently — RT inference failure does
				// not invalidate explicit memberships, but we still record it.
				_ = err
			}
		}

		effectiveRTID := claims.RTID
		if SystemRole(claims.SysRole) == SystemRoleSuperAdmin && effectiveRTID == "" {
			reqRT := strings.TrimSpace(r.Header.Get("X-RT-ID"))
			if reqRT == "" {
				reqRT = strings.TrimSpace(r.URL.Query().Get("rt_id"))
			}
			if reqRT != "" && AuthDBPool != nil {
				var validID string
				if err := AuthDBPool.Raw().QueryRowContext(validateCtx, "SELECT id FROM rts WHERE id = $1 AND is_active = true", reqRT).Scan(&validID); err == nil {
					effectiveRTID = validID
				}
			}
		}

		ctx := context.WithValue(r.Context(), AuthContextKey, &AuthContext{
			UserID:        claims.UserID,
			MembershipID:  claims.MID,
			RTID:          effectiveRTID,
			SystemRole:    SystemRole(claims.SysRole),
			TenantRole:    Role(claims.Role),
			Jabatan:       Jabatan(claims.Jabatan),
			RWMemberships: validRWMemberships,
		})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequireSystemRole returns a middleware that checks whether the authenticated
// user's system role is in the allowed set. This is for system-level endpoints
// (e.g. RT management) that only SUPER_ADMIN should access.
//
// A user with SystemRole == super_admin but NO active membership is permitted,
// because system administration does not require tenant membership.
//
// Usage:
//
//	r.Group(func(r chi.Router) {
//	    r.Use(RequireSystemRole(auth.SystemRoleSuperAdmin))
//	    r.Get("/api/v1/rt/:id/users", listUsers)
//	})
func RequireSystemRole(allowed ...SystemRole) func(http.Handler) http.Handler {
	allowedMap := make(map[SystemRole]bool, len(allowed))
	for _, r := range allowed {
		allowedMap[r] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ac, ok := r.Context().Value(AuthContextKey).(*AuthContext)
			if !ok || ac == nil {
				httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
				return
			}
			if !allowedMap[ac.SystemRole] {
				httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "insufficient permissions")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireRole returns a middleware that checks whether the authenticated user's
// tenant role is in the allowed set for their active membership. Returns 403 if
// not authorised.
//
// This middleware enforces strict scope separation:
//   - A system SUPER_ADMIN is allowed to pass through regardless of tenant role,
//     because SUPER_ADMIN has unrestricted application authorization during
//     development phase.
//   - A SUPER_ADMIN with a valid membership is evaluated by their tenant role
//     within that RT.
//
// Usage:
//
//	r.Group(func(r chi.Router) {
//	    r.Use(RequireRole(RoleBendahara, RolePengurus))
//	    r.Get("/transactions", listTransactions)
//	})
func RequireRole(allowed ...Role) func(http.Handler) http.Handler {
	allowedMap := make(map[Role]bool, len(allowed))
	for _, r := range allowed {
		allowedMap[r] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ac, ok := r.Context().Value(AuthContextKey).(*AuthContext)
			if !ok || ac == nil {
				httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
				return
			}
			// System-level SUPER_ADMIN bypass — unrestricted access during development.
			if ac.SystemRole == SystemRoleSuperAdmin {
				next.ServeHTTP(w, r)
				return
			}
			// Require a valid tenant context (membership). System-only super_admin
			// has no tenant scope and must be denied tenant access.
			if ac.MembershipID == "" || ac.RTID == "" || ac.TenantRole == "" {
				httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "insufficient permissions")
				return
			}
			if !allowedMap[ac.TenantRole] {
				httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "insufficient permissions")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequirePermission returns a middleware that enforces position-based permissions
// for jabatan-based users. Super admin always passes.
//
// Users WITH a jabatan are evaluated against position_permissions via the
// database pool, scoped to the authenticated user's RTID from JWT claims.
// Users WITHOUT a jabatan pass through without DB query — their access is
// enforced solely by RequireRole middleware, which is stacked after
// RequirePermission on each route.
//
// Usage:
//
//	r.Group(func(r chi.Router) {
//	    r.Use(auth.RequireAuth)
//	    r.Use(auth.RequirePermission(pool, "warga.create"))
//	    r.Post("/api/v1/residents", createResident)
//	})
func RequirePermission(pool *database.Pool, permission string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ac, ok := r.Context().Value(AuthContextKey).(*AuthContext)
			if !ok || ac == nil {
				httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
				return
			}

			// Super admin always passes.
			if ac.SystemRole == SystemRoleSuperAdmin {
				next.ServeHTTP(w, r)
				return
			}

			// Role-based users (no jabatan) pass through RequirePermission;
			// their access is enforced by RequireRole middleware stacked on the route.
			// Jabatan-based users are evaluated against position_permissions.
			if ac.Jabatan == "" {
				next.ServeHTTP(w, r)
				return
			}

			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()

			tx, err := pool.BeginTx(ctx)
			if err != nil {
				httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "could not begin transaction")
				return
			}
			defer tx.Rollback()

			pr := NewPermissionResolver(pool)
			has, err := pr.HasPermission(ctx, tx, ac, permission)
			if err != nil {
				httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "failed to check permission")
				return
			}

			if !has {
				httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "insufficient permissions")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// RequireStrictPermission enforces position-based permissions WITHOUT allowing
// role-only users (ac.Jabatan == "") to pass through.
// Only system-level super_admin or users whose live DB jabatan holds the
// exact permission code in position_permissions are permitted.
func RequireStrictPermission(pool *database.Pool, permission string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ac, ok := r.Context().Value(AuthContextKey).(*AuthContext)
			if !ok || ac == nil {
				httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
				return
			}

			if ac.SystemRole == SystemRoleSuperAdmin {
				next.ServeHTTP(w, r)
				return
			}

			// Fail closed for role-only users without an active jabatan.
			if ac.Jabatan == "" || ac.MembershipID == "" || ac.RTID == "" {
				httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "insufficient permissions")
				return
			}

			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()

			tx, err := pool.BeginTx(ctx)
			if err != nil {
				httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "could not begin transaction")
				return
			}
			defer tx.Rollback()

			pr := NewPermissionResolver(pool)
			has, err := pr.HasPermission(ctx, tx, ac, permission)
			if err != nil {
				httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "failed to check permission")
				return
			}

			if !has {
				httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "insufficient permissions")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// RequirePermissionOrJabatan returns a middleware that enforces position-based permissions
// for jabatan-based users, but allows users with specific jabatans to pass through.
// Super admin always passes. Role-based users (no jabatan) pass through to be evaluated by RequireRole.
func RequirePermissionOrJabatan(pool *database.Pool, permission string, allowedJabatans ...Jabatan) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ac, ok := r.Context().Value(AuthContextKey).(*AuthContext)
			if !ok || ac == nil {
				httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
				return
			}

			// Super admin always passes.
			if ac.SystemRole == SystemRoleSuperAdmin {
				next.ServeHTTP(w, r)
				return
			}

			// Role-based users (no jabatan) pass through RequirePermission;
			// their access is enforced by RequireRole middleware stacked on the route.
			if ac.Jabatan == "" {
				next.ServeHTTP(w, r)
				return
			}

			// Explicitly allowed jabatans pass through directly.
			for _, aj := range allowedJabatans {
				if ac.Jabatan == aj {
					next.ServeHTTP(w, r)
					return
				}
			}

			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()

			tx, err := pool.BeginTx(ctx)
			if err != nil {
				httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "could not begin transaction")
				return
			}
			defer tx.Rollback()

			pr := NewPermissionResolver(pool)
			has, err := pr.HasPermission(ctx, tx, ac, permission)
			if err != nil {
				httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "failed to check permission")
				return
			}

			if !has {
				httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "insufficient permissions")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// GetAuthContext returns the AuthContext from the request, or nil.
func GetAuthContext(r *http.Request) *AuthContext {
	ac, _ := r.Context().Value(AuthContextKey).(*AuthContext)
	return ac
}

// BlockJabatan returns a middleware that rejects requests from users whose
// jabatan is in the blocked set. Returns 403 Forbidden for blocked jabatans.
//
// This is used for routes where certain positions must be explicitly excluded
// even if they have the underlying permission. For example, sekretaris is
// blocked from Iuran (dues/bills/payments) management endpoints despite having
// finance.read permission for Kas access.
//
// System-level SUPER_ADMIN always passes through regardless of jabatan.
// Users WITHOUT a jabatan pass through — their access is enforced by
// RequireRole middleware stacked on the route.
//
// Usage:
//
//	r.Group(func(r chi.Router) {
//	    r.Use(auth.RequireAuth)
//	    r.Use(auth.BlockJabatan(auth.JabatanSekretaris))
//	    r.Get("/api/v1/dues", listDues)
//	})
func BlockJabatan(blocked ...Jabatan) func(http.Handler) http.Handler {
	blockedMap := make(map[Jabatan]bool, len(blocked))
	for _, j := range blocked {
		blockedMap[j] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ac, ok := r.Context().Value(AuthContextKey).(*AuthContext)
			if !ok || ac == nil {
				httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
				return
			}
			// System-level SUPER_ADMIN bypass — unrestricted access.
			if ac.SystemRole == SystemRoleSuperAdmin {
				next.ServeHTTP(w, r)
				return
			}
			// Users without a jabatan pass through — their role is enforced by RequireRole middleware.
			if ac.Jabatan == "" {
				next.ServeHTTP(w, r)
				return
			}
			if blockedMap[ac.Jabatan] {
				httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "insufficient permissions")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireJabatan returns a middleware that checks whether the authenticated user's
// jabatan is in the allowed set for their active membership. Returns 403 if not
// authorised.
//
// This middleware is for jabatan-based access control (e.g. Ketua RT accessing
// import/export endpoints) that RequireRole cannot handle, because jabatan is
// stored in the JWT jabatan claim while RequireRole only checks the role claim.
//
// System-level SUPER_ADMIN always passes through regardless of jabatan.
// Users WITHOUT a jabatan pass through without DB query — their access is
// enforced solely by RequireRole middleware, which is stacked after RequireJabatan.
//
// Usage:
//
//	r.Group(func(r chi.Router) {
//	    r.Use(auth.RequireAuth)
//	    r.Use(auth.RequireJabatan(pool, auth.JabatanKetua))
//	    r.Post("/api/v1/warga/import/preview/xlsx", handlePreview)
//	})
func RequireJabatan(allowed ...Jabatan) func(http.Handler) http.Handler {
	allowedMap := make(map[Jabatan]bool, len(allowed))
	for _, j := range allowed {
		allowedMap[j] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ac, ok := r.Context().Value(AuthContextKey).(*AuthContext)
			if !ok || ac == nil {
				httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
				return
			}
			// System-level SUPER_ADMIN bypass — unrestricted access.
			if ac.SystemRole == SystemRoleSuperAdmin {
				next.ServeHTTP(w, r)
				return
			}
			// Users without a jabatan pass through — their role is enforced by RequireRole middleware.
			if ac.Jabatan == "" {
				next.ServeHTTP(w, r)
				return
			}
			if !allowedMap[ac.Jabatan] {
				httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "insufficient permissions")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireAccess returns a middleware that checks whether the authenticated user
// has the required role OR jabatan for their active membership. Returns 403
// if neither matches.
//
// This is used for routes that accept both role-based (e.g. Pengurus, Bendahara)
// and jabatan-based (e.g. Ketua RT with role="warga") access control.
//
// Usage:
//
//	r.Use(auth.RequireAccess(
//	    []auth.Role{auth.RolePengurus, auth.RoleBendahara},
//	    []auth.Jabatan{auth.JabatanKetua, auth.JabatanBendahara},
//	))
func RequireAccess(roles []Role, jabatans []Jabatan) func(http.Handler) http.Handler {
	roleMap := make(map[Role]bool, len(roles))
	for _, r := range roles {
		roleMap[r] = true
	}
	jabatMap := make(map[Jabatan]bool, len(jabatans))
	for _, j := range jabatans {
		jabatMap[j] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ac, ok := r.Context().Value(AuthContextKey).(*AuthContext)
			if !ok || ac == nil {
				httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
				return
			}
			// System-level SUPER_ADMIN bypass — unrestricted access.
			if ac.SystemRole == SystemRoleSuperAdmin {
				next.ServeHTTP(w, r)
				return
			}
			// Role-based check
			if roleMap[ac.TenantRole] {
				next.ServeHTTP(w, r)
				return
			}
			// Jabatan-based check
			if jabatMap[ac.Jabatan] {
				next.ServeHTTP(w, r)
				return
			}
			// Neither role nor jabatan matches — forbidden.
			httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "insufficient permissions")
		})
	}
}

// RequireNotificationAdmin allows only users with the notification.manage
// permission to access notification management. SUPER_ADMIN always passes.
// Jabatan-based users are evaluated against the position_permissions table.
// Users without a jabatan are denied — notification management is not a
// role-based (role-only) permission.
//
// This replaces the previous hardcoded jabatan "ketua" check so that any
// jabatan granted notification.manage via position_permissions gains access
// without code changes.
func HasNotificationManage(ctx context.Context, pool *database.Pool, ac *AuthContext) (bool, error) {
	if ac == nil {
		return false, nil
	}
	if ac.SystemRole == SystemRoleSuperAdmin {
		return true, nil
	}
	if ac.Jabatan == "" || ac.MembershipID == "" || ac.RTID == "" || pool == nil {
		return false, nil
	}

	tx, err := pool.BeginTx(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	jabatan, err := validateMembershipJabatan(ctx, tx, ac.UserID, ac.RTID, ac.Jabatan)
	if err != nil {
		return false, err
	}
	if jabatan == "" {
		return false, nil
	}
	return hasPermissionForPosition(ctx, tx, jabatan, "notification.manage")
}

func RequireNotificationAdmin(pool *database.Pool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ac, ok := r.Context().Value(AuthContextKey).(*AuthContext)
			if !ok || ac == nil {
				httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			has, err := HasNotificationManage(ctx, pool, ac)
			if err != nil {
				httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "failed to check permission")
				return
			}
			if !has {
				httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "insufficient permissions")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireAllowedRT returns a middleware that enforces RT existence and scope access.
// It eliminates hardcoded RT-code whitelists; the single source of truth for
// RT scope is SCOPED_RT_IDS (config-driven, auto-derived by the fresh-install
// bootstrap) and active membership for ordinary tenants.
//
// RT validation rules:
//   - Tenant access is granted solely by membership (JWT carries an RT that is
//     an actually active RT). Non-members cannot reach any tenant data.
//   - SuperAdmin requires their pinned RT (or the configured X-RT-ID) to be active AND
//     to be in cfg.RTIDs (from SCOPED_RT_IDS). An empty cfg.RTIDs fails closed.
type rtStatusScanner interface {
	Scan(dest ...any) error
}

func scanRTStatus(row rtStatusScanner) (string, bool, error) {
	var rtCode string
	var isActive bool
	if err := row.Scan(&rtCode, &isActive); err != nil {
		return "", false, err
	}
	return rtCode, isActive, nil
}

func writeRTStatusError(w http.ResponseWriter, err error, requestID string) {
	writeRTStatusErrorWithLogger(w, err, requestID, func(args ...any) {
		slog.Error("RT validation query failed", args...)
	})
}

func writeRTStatusErrorWithLogger(w http.ResponseWriter, err error, requestID string, logError func(...any)) {
	if errors.Is(err, sql.ErrNoRows) {
		httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "rt not found or invalid")
		return
	}
	httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "RT validation unavailable")
	func() {
		defer func() { _ = recover() }() // Logging must not affect the HTTP response.
		logError("error", err, "request_id", requestID)
	}()
}

func RequireAllowedRT(pool *database.Pool, cfg ScopingConfig) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ac, ok := r.Context().Value(AuthContextKey).(*AuthContext)
			if !ok || ac == nil {
				httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
				return
			}

			// Every tenant-scoped request MUST have a valid RTID pinned in the JWT.
			// No bypass for any role — including Super Admin.
			rtIDToValidate := ac.RTID
			if rtIDToValidate == "" {
				httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "tenant context required")
				return
			}

			effectivePool := pool
			if effectivePool == nil {
				effectivePool = AuthDBPool
			}
			if effectivePool == nil {
				httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "database pool unavailable")
				return
			}

			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()

			_, isActive, err := scanRTStatus(effectivePool.Raw().QueryRowContext(ctx,
				`SELECT rt, is_active FROM rts WHERE id = $1 LIMIT 1`,
				rtIDToValidate,
			))
			if err != nil {
				writeRTStatusError(w, err, httpx.GetRequestID(r.Context()))
				return
			}
			if !isActive {
				httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "rt is not active")
				return
			}

			// SuperAdmin is authorized by system role, but pinned beyond its JWT
			// scope: the requested RT must be in SCOPED_RT_IDS. Empty scope fails
			// closed. Tenant members are pinned by construction to their own RT.
			if ac.SystemRole == SystemRoleSuperAdmin {
				scoped := false
				for _, id := range cfg.RTIDs {
					if id == rtIDToValidate {
						scoped = true
						break
					}
				}
				if !scoped {
					httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "rt is not in the configured scope")
					return
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

// RequireAllowedRTForWarga returns a middleware for Warga and household management routes.
// SuperAdmin has platform-wide authority over Warga across all RT and RW scopes,
// without requiring an RT membership or SCOPED_RT_IDS pinning, even during initial provisioning.
// If SuperAdmin explicitly provides a target RT, it is verified to be active (any active RT across all RW/RT).
// For all tenant roles (non-SuperAdmin), it strictly delegates to RequireAllowedRT.
func RequireAllowedRTForWarga(pool *database.Pool, cfg ScopingConfig) func(http.Handler) http.Handler {
	allowedRT := RequireAllowedRT(pool, cfg)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ac, ok := r.Context().Value(AuthContextKey).(*AuthContext)
			if !ok || ac == nil {
				httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
				return
			}

			// SuperAdmin cross-RT access to Warga within their configured administrative scope
			// (SCOPED_RT_IDS or active RTs under SCOPED_RW_IDS). Fail-closed for any RT outside scope.
			if ac.SystemRole == SystemRoleSuperAdmin {
				targetRT := strings.TrimSpace(r.URL.Query().Get("rt_id"))
				if targetRT == "" {
					targetRT = strings.TrimSpace(r.Header.Get("X-RT-ID"))
				}
				if targetRT == "" {
					targetRT = strings.TrimSpace(ac.RTID)
				}
				if targetRT != "" {
					effectivePool := pool
					if effectivePool == nil {
						effectivePool = AuthDBPool
					}
					if effectivePool != nil {
						ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
						defer cancel()
						allowed, err := cfg.IsRTInAdminScope(ctx, effectivePool, targetRT)
						if err != nil {
							httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "failed to validate rt scope")
							return
						}
						if !allowed {
							httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", "rt is not in the configured scope")
							return
						}
					}
				}
				next.ServeHTTP(w, r)
				return
			}

			allowedRT(next).ServeHTTP(w, r)
		})
	}
}
