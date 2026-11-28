package server

// Server-side RBAC enforcement (RedDragon Phase 2G, ported from AntiFox under
// AGPL-3.0 and adapted to ARTEX's route table). Design:
//   - legacy tokens (username "ARTEX", settings password) are admin-shaped and
//     never blocked — existing single-admin deployments behave identically;
//   - admin role bypasses every check;
//   - UNMAPPED routes pass (fail-open valve): an unmapped route must never lock
//     an operator out of a working system; the map below covers the main route
//     families and new routes default to open until mapped;
//   - enforcement can be toggled with the `rbac.enforce` setting (default on);
//   - host-execution surfaces (custom tool exec, MCP writes) are extra-gated to
//     the admin role — they are RCE-equivalent.

import (
	"net/http"
	"strings"

	"github.com/Autumn-27/artex/db"
)

const settingRBACEnforce = "rbac.enforce"

// permissionForRequest maps a method+path to its module:action permission.
// "" = unmapped (fail-open). Patterns use literal prefixes + {…} placeholders.
func permissionForRequest(method, path string) string {
	p := strings.TrimPrefix(path, "/api")
	m := method

	// exact / high-affinity matches first
	switch {
	case p == "/rbac/me":
		return "auth:self"
	case p == "/audit" || p == "/audit/logs" || strings.HasPrefix(p, "/logs"):
		return "log:read"
	}

	// task family: read vs write vs delete
	if strings.HasPrefix(p, "/tasks") {
		if m == http.MethodDelete {
			return "task:delete"
		}
		if m == http.MethodGet {
			return "task:read"
		}
		return "task:write"
	}

	// findings family
	if strings.HasPrefix(p, "/exploration/findings") {
		if m == http.MethodDelete {
			return "finding:delete"
		}
		if m == http.MethodGet {
			return "finding:read"
		}
		return "finding:write"
	}
	// other exploration reads (graph, activities, frontier, tokens)
	if strings.HasPrefix(p, "/exploration/") && m == http.MethodGet {
		return "task:read"
	}

	if strings.HasPrefix(p, "/traffic") {
		return "traffic:read"
	}

	// assets + companies
	if strings.HasPrefix(p, "/assets") || strings.HasPrefix(p, "/companies") || strings.HasPrefix(p, "/company") {
		switch m {
		case http.MethodGet:
			return "asset:read"
		case http.MethodDelete:
			return "asset:delete"
		default:
			return "asset:write"
		}
	}

	// LLM profiles / pool / models / records
	if strings.HasPrefix(p, "/llm") {
		if m == http.MethodGet {
			return "llm:read"
		}
		return "llm:write"
	}

	if strings.HasPrefix(p, "/agents") {
		if m == http.MethodGet {
			return "agent:read"
		}
		return "agent:write"
	}

	if strings.HasPrefix(p, "/mcp") {
		if m == http.MethodGet {
			return "mcp:read"
		}
		return "mcp:write" // includes the admin-gated stdio/exec surfaces (see hostExecRequest)
	}

	if strings.HasPrefix(p, "/skills") {
		switch m {
		case http.MethodGet:
			return "skill:read"
		case http.MethodDelete:
			return "skill:delete"
		default:
			return "skill:write"
		}
	}

	if strings.HasPrefix(p, "/customtools") || strings.HasPrefix(p, "/tools") || strings.HasPrefix(p, "/tool-catalog") {
		if m == http.MethodGet {
			return "tool:read"
		}
		return "tool:write"
	}

	if strings.HasPrefix(p, "/intercept") {
		if m == http.MethodGet {
			return "intercept:read"
		}
		return "intercept:write"
	}

	if strings.HasPrefix(p, "/settings") {
		if m == http.MethodGet {
			return "config:read"
		}
		return "config:write"
	}

	if strings.HasPrefix(p, "/knowledge") {
		switch m {
		case http.MethodGet:
			return "knowledge:read"
		case http.MethodDelete:
			return "knowledge:delete"
		default:
			return "knowledge:write"
		}
	}

	if strings.HasPrefix(p, "/report") || strings.HasPrefix(p, "/reports") || strings.HasPrefix(p, "/report-settings") ||
		strings.HasPrefix(p, "/report-templates") || strings.HasPrefix(p, "/report-assets") {
		switch m {
		case http.MethodGet:
			return "report:read"
		case http.MethodDelete:
			return "report:delete"
		default:
			return "report:write"
		}
	}

	if strings.HasPrefix(p, "/rbac") {
		if m == http.MethodGet {
			return "rbac:read"
		}
		return "rbac:write"
	}

	// dashboard / stats / commands / conversations / workspace / sync / notify /
	// sidequestion … are unmapped on purpose: fail-open keeps them usable and
	// they carry no cross-user data beyond what the modules above already gate.
	return ""
}

// hostExecRequest reports whether this request reaches a host-execution
// surface (custom tool exec/test, MCP server management): RCE-equivalent, so
// it is admin-only even for operators with tool:write / mcp:write.
func hostExecRequest(method, path string) bool {
	p := strings.TrimPrefix(path, "/api")
	if !strings.Contains(p, "customtools") && !strings.Contains(p, "mcp") {
		return false
	}
	return method == http.MethodPost || method == http.MethodPut || method == http.MethodDelete || method == http.MethodPatch
}

// rbacEnforce wraps the handler chain with per-request permission checks.
// Legacy tokens and admin-role users pass; named users need the mapped
// permission; unmapped routes pass (fail-open); `rbac.enforce=false` disables.
func (s *Server) rbacEnforce(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, ver := rbacClaims(extractToken(r), s.jwtKey)
		if uid == "" { // legacy session: single-admin, never blocked
			next.ServeHTTP(w, r)
			return
		}
		if enforce := s.m.pg.GetBool(settingRBACEnforce, true); !enforce {
			next.ServeHTTP(w, r)
			return
		}
		acc, err := s.m.pg.ResolveRBACAccess(uid)
		if err != nil || acc == nil || !acc.User.Enabled || acc.User.TokenVersion != ver {
			writeErr(w, 401, "session is no longer valid — sign in again")
			return
		}
		if acc.User.ID == db.RBACRoleAdmin || hasRole(acc, db.RBACRoleAdmin) {
			next.ServeHTTP(w, r)
			return
		}
		if hostExecRequest(r.Method, r.URL.Path) {
			writeErr(w, 403, "host-execution surfaces are restricted to the administrator")
			return
		}
		perm := permissionForRequest(r.Method, r.URL.Path)
		if perm == "" || acc.Permissions[perm] {
			next.ServeHTTP(w, r)
			return
		}
		writeErr(w, 403, "missing permission: "+perm)
	})
}

func hasRole(acc *db.RBACAccess, roleID string) bool {
	for _, r := range acc.Roles {
		if r.ID == roleID {
			return true
		}
	}
	return false
}
