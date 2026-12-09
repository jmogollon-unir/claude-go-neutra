CREATE TABLE organizations (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    active     INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
    created_at INTEGER NOT NULL
);

CREATE TABLE users (
    id              INTEGER PRIMARY KEY,
    organization_id INTEGER REFERENCES organizations(id),
    email           TEXT    NOT NULL UNIQUE,
    name            TEXT    NOT NULL,
    password_hash   TEXT    NOT NULL,
    role            TEXT    NOT NULL CHECK (role IN ('global_admin', 'org_admin', 'agent', 'client')),
    active          INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
    created_at      INTEGER NOT NULL,
    CHECK (role <> 'global_admin' OR organization_id IS NULL),
    CHECK (role NOT IN ('org_admin', 'agent') OR organization_id IS NOT NULL)
);

CREATE TABLE sessions (
    token_hash BLOB    PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);

CREATE INDEX sessions_user_id ON sessions(user_id);

CREATE TABLE password_reset_codes (
    user_id    INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    code_hash  BLOB    NOT NULL,
    attempts   INTEGER NOT NULL DEFAULT 0,
    expires_at INTEGER NOT NULL
);

CREATE TABLE invitations (
    organization_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    email           TEXT    NOT NULL,
    role            TEXT    NOT NULL CHECK (role IN ('org_admin', 'agent', 'client')),
    token_hash      BLOB    NOT NULL UNIQUE,
    invited_by      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at      INTEGER NOT NULL,
    PRIMARY KEY (organization_id, email)
);

CREATE TABLE tickets (
    id               INTEGER PRIMARY KEY,
    organization_id  INTEGER NOT NULL REFERENCES organizations(id),
    title            TEXT    NOT NULL,
    description      TEXT    NOT NULL,
    -- Copias en minúsculas y sin tildes para buscar y ordenar.
    title_fold       TEXT    NOT NULL,
    description_fold TEXT    NOT NULL,
    priority         TEXT    NOT NULL CHECK (priority IN ('low', 'medium', 'high', 'urgent')),
    status           TEXT    NOT NULL CHECK (status IN ('open', 'in_progress', 'on_hold', 'resolved', 'closed')),
    category         TEXT    NOT NULL,
    creator_id       INTEGER NOT NULL REFERENCES users(id),
    assignee_id      INTEGER REFERENCES users(id),
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    closed_at        INTEGER,
    CHECK ((status = 'closed') = (closed_at IS NOT NULL))
);

CREATE INDEX tickets_organization ON tickets(organization_id, created_at);
CREATE INDEX tickets_assignee ON tickets(assignee_id);

CREATE TABLE ticket_tags (
    ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    tag       TEXT    NOT NULL,
    PRIMARY KEY (ticket_id, tag)
);

-- Sin claves ajenas: el registro debe sobrevivir a lo que describe.
CREATE TABLE audit_log (
    id              INTEGER PRIMARY KEY,
    at              INTEGER NOT NULL,
    actor_id        INTEGER,
    actor_email     TEXT    NOT NULL,
    organization_id INTEGER,
    action          TEXT    NOT NULL,
    entity_type     TEXT    NOT NULL,
    entity_id       INTEGER,
    data            TEXT    NOT NULL,
    request_id      TEXT    NOT NULL
);

CREATE INDEX audit_log_organization ON audit_log(organization_id, at);

CREATE TRIGGER audit_log_no_update BEFORE UPDATE ON audit_log
BEGIN SELECT RAISE(ABORT, 'la auditoría es de solo inserción'); END;

CREATE TRIGGER audit_log_no_delete BEFORE DELETE ON audit_log
BEGIN SELECT RAISE(ABORT, 'la auditoría es de solo inserción'); END;

CREATE TABLE notifications (
    id         INTEGER PRIMARY KEY,
    -- NULL mientras la persona invitada no tenga cuenta.
    user_id    INTEGER REFERENCES users(id) ON DELETE CASCADE,
    email      TEXT    NOT NULL,
    type       TEXT    NOT NULL,
    ticket_id  INTEGER,
    subject    TEXT    NOT NULL,
    message    TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    delivered  INTEGER NOT NULL DEFAULT 0 CHECK (delivered IN (0, 1))
);

CREATE INDEX notifications_user ON notifications(user_id, id);
