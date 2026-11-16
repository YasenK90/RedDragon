package server

// RBAC integration test (RedDragon Phase 2G): bootstrap migrates the legacy
// password into the builtin admin; the legacy ARTEX login keeps working with
// admin-equivalent access; a named viewer account can read findings but is
// blocked from LLM writes; host-exec surfaces stay admin-only; token_version
// bump kills outstanding tokens.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/Autumn-27/artex/db"
	"golang.org/x/crypto/bcrypt"
)

func TestRBACFlow(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer m.Close()
	td := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	s := New(ctx, m, td, td, td)
	defer stopTestServer(t, s, cancel)
	h := s.Handler()

	// Seed the legacy admin password (as /api/auth/init would).
	hash, err := bcrypt.GenerateFromPassword([]byte("legacy-admin-password"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.pg.SetSetting(authPassKey, string(hash)); err != nil {
		t.Fatalf("set legacy hash: %v", err)
	}
	s.bootstrapRBAC() // migrate the legacy hash into the builtin admin

	call := func(method, path, token string, body any) (int, map[string]any) {
		var rd *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		} else {
			rd = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rd)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// 1) legacy login (username ARTEX) still works and has admin access.
	code, out := call("POST", "/api/auth/login", "", map[string]any{"username": "ARTEX", "password": "legacy-admin-password"})
	if code != 200 || out["token"] == "" {
		t.Fatalf("legacy login failed: %d %v", code, out)
	}
	legacyTok := out["token"].(string)
	code, out = call("GET", "/api/rbac/me", legacyTok, nil)
	if code != 200 || out["permissions"] == nil {
		t.Fatalf("legacy /rbac/me: %d %v", code, out)
	}


	// 2) the builtin admin account (username admin) logs in with the same password.
	code, out = call("POST", "/api/auth/login", "", map[string]any{"username": "admin", "password": "legacy-admin-password"})
	if code != 200 {
		t.Fatalf("admin login failed: %d %v", code, out)
	}
	adminTok := out["token"].(string)
	// admin can manage users
	code, out = call("GET", "/api/rbac/users", adminTok, nil)
	if code != 200 {
		t.Fatalf("admin /rbac/users: %d %v", code, out)
	}

	// 3) create a viewer user.
	viewerHash, _ := bcrypt.GenerateFromPassword([]byte("viewer-password-123"), bcrypt.DefaultCost)
	u, err := m.pg.CreateRBACUser("viewer", "Viewer", string(viewerHash), true, []string{db.RBACRoleViewer})
	if err != nil {
		t.Fatalf("CreateRBACUser: %v", err)
	}

	// 4) viewer login → token carries uid.
	code, out = call("POST", "/api/auth/login", "", map[string]any{"username": "viewer", "password": "viewer-password-123"})
	if code != 200 {
		t.Fatalf("viewer login failed: %d %v", code, out)
	}
	viewerTok := out["token"].(string)
	uid, _ := rbacClaims(viewerTok, s.jwtKey)
	if uid != u.ID {
		t.Fatalf("viewer token uid = %q, want %q", uid, u.ID)
	}

	// 5) viewer can read findings (finding:read) but not write LLM config (llm:write).
	req := httptest.NewRequest("GET", "/api/exploration/findings", nil)
	req.Header.Set("Authorization", "Bearer "+viewerTok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == 403 {
		t.Fatalf("viewer finding:read denied: %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest("POST", "/api/llm/profiles", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+viewerTok)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("viewer llm:write must be 403, got %d %s", rec.Code, rec.Body.String())
	}

	// 6) host-exec surface (custom tool write) is admin-only even for operator-like roles.
	opHash, _ := bcrypt.GenerateFromPassword([]byte("operator-pass-123"), bcrypt.DefaultCost)
	if _, err := m.pg.CreateRBACUser("opuser", "Op", string(opHash), true, []string{db.RBACRoleOperator}); err != nil {
		t.Fatalf("CreateRBACUser operator: %v", err)
	}
	code, out = call("POST", "/api/auth/login", "", map[string]any{"username": "opuser", "password": "operator-pass-123"})
	if code != 200 {
		t.Fatalf("operator login failed: %d %v", code, out)
	}
	opTok := out["token"].(string)
	req = httptest.NewRequest("POST", "/api/customtools", bytes.NewReader([]byte(`{"key":"t","name":"t","kind":"command"}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+opTok)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("operator custom-tool create must be admin-gated 403, got %d %s", rec.Code, rec.Body.String())
	}

	// 7) password reset bumps token_version: the viewer's old token dies.
	if err := m.pg.UpdateRBACUserPassword(u.ID, string(viewerHash)); err != nil {
		t.Fatalf("UpdateRBACUserPassword: %v", err)
	}
	req = httptest.NewRequest("GET", "/api/rbac/me", nil)
	req.Header.Set("Authorization", "Bearer "+viewerTok)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("viewer token must be invalid after password reset, got %d", rec.Code)
	}

	// 8) audit trail captured the logins.
	logs, _, err := m.pg.ListAuditLogs("auth", "", "", "", 50, 0)
	if err != nil || len(logs) == 0 {
		t.Fatalf("audit logs missing: %v %d", err, len(logs))
	}
}
