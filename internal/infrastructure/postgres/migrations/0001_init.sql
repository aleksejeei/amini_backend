CREATE SEQUENCE app_seq;

CREATE TABLE users (
    id UUID PRIMARY KEY,
    username VARCHAR(50) NOT NULL,
    username_normalized VARCHAR(50) NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'blocked', 'deleted')),
    role TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin', 'auditor')),
    consent_policy_version TEXT NOT NULL,
    consent_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ,
    anonymized_at TIMESTAMPTZ
);

CREATE UNIQUE INDEX users_username_normalized_key ON users(username_normalized);
CREATE INDEX users_username_prefix_idx ON users(username_normalized text_pattern_ops);
CREATE INDEX users_status_idx ON users(status);

CREATE TABLE devices (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    pubkey VARCHAR(1024),
    key_algorithm TEXT NOT NULL DEFAULT 'RSA-OAEP-SHA-256' CHECK (key_algorithm = 'RSA-OAEP-SHA-256'),
    fingerprint VARCHAR(64),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    CONSTRAINT devices_key_pair_check CHECK ((pubkey IS NULL) = (fingerprint IS NULL))
);

CREATE INDEX devices_user_idx ON devices(user_id);
CREATE INDEX devices_user_active_idx ON devices(user_id) WHERE revoked_at IS NULL;
CREATE INDEX devices_fingerprint_idx ON devices(fingerprint);

CREATE TABLE auth_sessions (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    absolute_expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    revoke_reason TEXT,
    ip TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT ''
);

CREATE INDEX auth_sessions_user_idx ON auth_sessions(user_id);
CREATE INDEX auth_sessions_device_idx ON auth_sessions(device_id);
CREATE INDEX auth_sessions_active_idx ON auth_sessions(user_id, device_id) WHERE revoked_at IS NULL;
CREATE INDEX auth_sessions_expiry_idx ON auth_sessions(absolute_expires_at);

CREATE TABLE refresh_tokens (
    id UUID PRIMARY KEY,
    session_id UUID NOT NULL REFERENCES auth_sessions(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    used_at TIMESTAMPTZ,
    replaced_by_token_id UUID,
    revoked_at TIMESTAMPTZ
);

CREATE INDEX refresh_tokens_session_idx ON refresh_tokens(session_id);
CREATE INDEX refresh_tokens_expiry_idx ON refresh_tokens(expires_at);

CREATE TABLE login_attempts (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username_normalized VARCHAR(50) NOT NULL,
    ip TEXT NOT NULL,
    success BOOLEAN NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX login_attempts_throttle_idx ON login_attempts(username_normalized, ip, created_at DESC);
CREATE INDEX login_attempts_cleanup_idx ON login_attempts(created_at);

CREATE TABLE chats (
    id VARCHAR(64) PRIMARY KEY,
    type TEXT NOT NULL CHECK (type IN ('direct', 'group')),
    title VARCHAR(100),
    created_by UUID NOT NULL REFERENCES users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chats_shape_check CHECK (
        (type = 'direct' AND title IS NULL)
        OR (type = 'group' AND title IS NOT NULL)
    ),
    CONSTRAINT chats_id_shape_check CHECK (
        (type = 'direct' AND id ~ '^[0-9a-f]{64}$')
        OR (type = 'group' AND id ~ '^[0-9a-fA-F-]{36}$')
    )
);

CREATE INDEX chats_created_by_idx ON chats(created_by);

CREATE TABLE chat_members (
    chat_id VARCHAR(64) NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('owner', 'admin', 'member')),
    joined_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    left_at TIMESTAMPTZ,
    visible_from_seq BIGINT NOT NULL DEFAULT 0,
    last_read_seq BIGINT NOT NULL DEFAULT 0,
    notifications_muted BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (chat_id, user_id)
);

CREATE INDEX chat_members_user_idx ON chat_members(user_id);
CREATE INDEX chat_members_active_idx ON chat_members(chat_id, user_id) WHERE left_at IS NULL;

CREATE TABLE messages (
    id UUID PRIMARY KEY,
    chat_id VARCHAR(64) NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
    sender_id UUID NOT NULL REFERENCES users(id),
    sender_device_id UUID NOT NULL REFERENCES devices(id),
    client_msg_id UUID NOT NULL,
    seq BIGINT NOT NULL DEFAULT nextval('app_seq'),
    type TEXT NOT NULL DEFAULT 'text' CHECK (type IN ('text', 'file')),
    data TEXT NOT NULL,
    iv TEXT NOT NULL,
    mentions JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT messages_idempotency_key UNIQUE (sender_device_id, client_msg_id),
    CONSTRAINT messages_seq_unique UNIQUE (seq)
);

CREATE INDEX messages_chat_created_idx ON messages(chat_id, created_at DESC, id DESC);
CREATE INDEX messages_sender_idx ON messages(sender_id);
CREATE INDEX messages_sender_device_idx ON messages(sender_device_id);
CREATE INDEX messages_type_idx ON messages(type);

CREATE TABLE message_keys (
    message_id UUID NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    key TEXT NOT NULL,
    algorithm TEXT NOT NULL CHECK (algorithm = 'RSA-OAEP-SHA-256'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (message_id, device_id)
);

CREATE INDEX message_keys_user_idx ON message_keys(user_id);
CREATE INDEX message_keys_device_idx ON message_keys(device_id);

CREATE TABLE message_statuses (
    message_id UUID NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status TEXT NOT NULL DEFAULT 'sent' CHECK (status IN ('sent', 'delivered', 'read')),
    delivered_at TIMESTAMPTZ,
    read_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (message_id, user_id)
);

CREATE INDEX message_statuses_user_idx ON message_statuses(user_id, status);

CREATE TABLE device_events (
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    seq BIGINT NOT NULL,
    event_type TEXT NOT NULL,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (device_id, seq)
);

CREATE INDEX device_events_created_idx ON device_events(created_at);

CREATE TABLE files (
    id UUID PRIMARY KEY,
    owner_id UUID NOT NULL REFERENCES users(id),
    chat_id VARCHAR(64) NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
    size BIGINT NOT NULL CHECK (size >= 0),
    storage_path TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX files_chat_idx ON files(chat_id, created_at);
CREATE INDEX files_owner_idx ON files(owner_id, created_at);
CREATE INDEX files_created_idx ON files(created_at);

CREATE TABLE push_subscriptions (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    endpoint TEXT NOT NULL UNIQUE,
    p256dh TEXT NOT NULL,
    auth TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT push_subscriptions_device_key UNIQUE (device_id)
);

CREATE INDEX push_subscriptions_user_idx ON push_subscriptions(user_id);

CREATE TABLE key_backups (
    device_id UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    encrypted_blob BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX key_backups_user_idx ON key_backups(user_id);

CREATE TABLE deletion_requests (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    requested_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    purge_after TIMESTAMPTZ NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'completed')),
    completed_at TIMESTAMPTZ
);

CREATE INDEX deletion_requests_pending_idx ON deletion_requests(purge_after) WHERE status = 'pending';

CREATE TABLE audit_log (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    entry_sequence BIGINT NOT NULL UNIQUE,
    occurred_at TIMESTAMPTZ NOT NULL,
    actor_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    actor_device_id UUID,
    event_type TEXT NOT NULL,
    object_type TEXT,
    object_id TEXT,
    result TEXT NOT NULL CHECK (result IN ('success', 'failure')),
    source_ip TEXT,
    user_agent TEXT,
    request_id TEXT,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    previous_hash TEXT NOT NULL,
    entry_hash TEXT NOT NULL UNIQUE
);

CREATE INDEX audit_log_occurred_idx ON audit_log(occurred_at);
CREATE INDEX audit_log_actor_idx ON audit_log(actor_user_id, occurred_at);
CREATE INDEX audit_log_event_idx ON audit_log(event_type, occurred_at);
CREATE INDEX audit_log_object_idx ON audit_log(object_type, object_id, occurred_at);
CREATE INDEX audit_log_request_idx ON audit_log(request_id);

CREATE OR REPLACE FUNCTION prevent_audit_log_modification()
RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'audit_log is append-only';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER audit_log_no_update
BEFORE UPDATE ON audit_log
FOR EACH ROW EXECUTE FUNCTION prevent_audit_log_modification();

CREATE TRIGGER audit_log_no_delete
BEFORE DELETE ON audit_log
FOR EACH ROW EXECUTE FUNCTION prevent_audit_log_modification();
