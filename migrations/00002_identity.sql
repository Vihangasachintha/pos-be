-- +goose Up
CREATE TABLE admin_accounts (
    admin_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    full_name text NOT NULL CHECK (length(btrim(full_name)) BETWEEN 1 AND 120),
    username text NOT NULL UNIQUE CHECK (username ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    email_address text CHECK (length(email_address) BETWEEN 1 AND 254),
    phone_number text CHECK (length(phone_number) BETWEEN 1 AND 32),
    password_hash text NOT NULL,
    preferred_language text NOT NULL DEFAULT 'en' CHECK (preferred_language IN ('en', 'si', 'ta')),
    account_status text NOT NULL DEFAULT 'active' CHECK (account_status IN ('active', 'locked', 'disabled')),
    last_login_at timestamptz
);

CREATE TABLE admin_sessions (
    session_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    admin_id uuid NOT NULL REFERENCES admin_accounts (admin_id) ON DELETE RESTRICT,
    session_token_hash text NOT NULL UNIQUE CHECK (session_token_hash ~ '^[0-9a-f]{64}$'),
    signed_in_at timestamptz NOT NULL,
    session_expires_at timestamptz NOT NULL CHECK (session_expires_at > signed_in_at),
    signed_out_at timestamptz CHECK (signed_out_at >= signed_in_at),
    revoked_at timestamptz CHECK (revoked_at >= signed_in_at)
);
CREATE INDEX admin_sessions_admin_idx ON admin_sessions (admin_id);
CREATE INDEX admin_sessions_expiry_idx ON admin_sessions (session_expires_at);

CREATE TABLE audit_events (
    event_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    actor_id uuid REFERENCES admin_accounts (admin_id) ON DELETE RESTRICT,
    action text NOT NULL,
    entity_type text NOT NULL,
    entity_id text,
    request_key uuid NOT NULL,
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    changes jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(changes) = 'object')
);
CREATE INDEX audit_events_target_time_idx ON audit_events (entity_type, entity_id, occurred_at);

REVOKE ALL ON admin_accounts, admin_sessions, audit_events FROM PUBLIC, superpos_app;
GRANT SELECT ON admin_accounts TO superpos_app;
GRANT UPDATE (full_name, email_address, phone_number, preferred_language, password_hash, last_login_at)
    ON admin_accounts TO superpos_app;
GRANT SELECT, INSERT ON admin_sessions TO superpos_app;
GRANT UPDATE (signed_out_at, revoked_at) ON admin_sessions TO superpos_app;
GRANT INSERT ON audit_events TO superpos_app;
