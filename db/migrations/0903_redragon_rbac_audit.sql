-- RedDragon Phase 2G (ported from AntiFox, AGPL-3.0): multi-user RBAC + audit
-- log. ARTEX's legacy single-admin login (username "ARTEX", password in
-- settings) is PRESERVED: it keeps issuing admin-equivalent tokens. Named
-- accounts below add multi-user access with server-side permission
-- enforcement; BootstrapRBAC seeds the catalog + 4 system roles + the builtin
-- admin from the legacy password hash when the platform has no users yet.

CREATE TABLE IF NOT EXISTS rbac_users (
    id            TEXT PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    display_name  TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL,
    enabled       BOOLEAN NOT NULL DEFAULT true,
    is_builtin    BOOLEAN NOT NULL DEFAULT false,
    -- bumped on password change/disable; a JWT carrying an older version is
    -- rejected immediately (forced re-login).
    token_version INT NOT NULL DEFAULT 0,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS rbac_roles (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    scope       TEXT NOT NULL DEFAULT 'assigned',   -- all | assigned | own
    is_system   BOOLEAN NOT NULL DEFAULT false,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS rbac_permissions (
    key         TEXT PRIMARY KEY,
    description TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS rbac_role_permissions (
    role_id        TEXT NOT NULL REFERENCES rbac_roles(id) ON DELETE CASCADE,
    permission_key TEXT NOT NULL,
    PRIMARY KEY (role_id, permission_key)
);

CREATE TABLE IF NOT EXISTS rbac_user_roles (
    user_id TEXT NOT NULL REFERENCES rbac_users(id) ON DELETE CASCADE,
    role_id TEXT NOT NULL REFERENCES rbac_roles(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, role_id)
);
CREATE INDEX IF NOT EXISTS idx_rbac_user_roles_user ON rbac_user_roles(user_id);
CREATE INDEX IF NOT EXISTS idx_rbac_role_perms_role ON rbac_role_permissions(role_id);

-- Platform operation/login audit. best-effort writes; never blocks the action.
CREATE TABLE IF NOT EXISTS audit_logs (
    id         BIGSERIAL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    actor      TEXT NOT NULL DEFAULT '',   -- acting username
    category   TEXT NOT NULL DEFAULT '',   -- auth / rbac / task / ...
    action     TEXT NOT NULL DEFAULT '',   -- login / login_failed / create_user / ...
    result     TEXT NOT NULL DEFAULT 'success', -- success / fail
    ip         TEXT NOT NULL DEFAULT '',
    message    TEXT NOT NULL DEFAULT '',
    detail     JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX IF NOT EXISTS idx_audit_logs_id ON audit_logs(id DESC);
CREATE INDEX IF NOT EXISTS idx_audit_logs_actor ON audit_logs(actor);
CREATE INDEX IF NOT EXISTS idx_audit_logs_cat ON audit_logs(category, action);
