-- +goose Up
CREATE TABLE teams (
    id   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name varchar(100) NOT NULL
);

CREATE TABLE users (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name          varchar(100) NOT NULL,
    email         varchar(254) NOT NULL,
    password_hash text NOT NULL,
    -- RESTRICT blocks deleting a team that still has users.
    team_id       bigint REFERENCES teams (id) ON DELETE RESTRICT
);

CREATE TABLE notifications (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title        text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    recipient_id bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE
);

CREATE TABLE tasks (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title       varchar(200) NOT NULL,
    status      text NOT NULL DEFAULT 'todo' CHECK (status IN ('todo', 'in-progress', 'complete', 'archived')),
    priority    text NOT NULL DEFAULT 'medium' CHECK (priority IN ('high', 'medium', 'low')),
    description text,
    estimate    interval,
    due_date    date,
    -- RESTRICT blocks deleting a user that still has tasks.
    assignee_id bigint REFERENCES users (id) ON DELETE RESTRICT,
    -- RESTRICT blocks deleting a user that still has tasks.
    reporter_id bigint NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    -- RESTRICT blocks deleting a team that still has tasks.
    team_id     bigint NOT NULL REFERENCES teams (id) ON DELETE RESTRICT
);

CREATE TABLE vof_sessions (
    token_hash bytea PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

CREATE TABLE vof_outbox (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    handler     text NOT NULL,
    payload     jsonb NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    attempts    integer NOT NULL DEFAULT 0,
    next_try_at timestamptz NOT NULL DEFAULT now(),
    done_at     timestamptz,
    failed_at   timestamptz,
    last_error  text
);

CREATE TABLE task_logs (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    task_id     bigint NOT NULL,
    actor_id    bigint NOT NULL,
    actor_name  text NOT NULL,
    record_name text NOT NULL,
    action      text NOT NULL,
    field       text,
    from_value  text,
    from_name   text,
    to_value    text,
    to_name     text,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX users_email_key ON users (lower(email));
CREATE INDEX users_team_id_idx ON users (team_id);
CREATE INDEX notifications_recipient_id_idx ON notifications (recipient_id);
CREATE INDEX tasks_assignee_id_idx ON tasks (assignee_id);
CREATE INDEX tasks_reporter_id_idx ON tasks (reporter_id);
CREATE INDEX tasks_team_id_idx ON tasks (team_id);
CREATE INDEX vof_sessions_user_id_idx ON vof_sessions (user_id);
CREATE INDEX vof_outbox_ready_idx ON vof_outbox (id)
    WHERE done_at IS NULL AND failed_at IS NULL;
CREATE INDEX task_logs_task_id_idx ON task_logs (task_id, id);
CREATE INDEX notifications_recipient_id_created_at_idx ON notifications (recipient_id, created_at, id);

ALTER TABLE users ADD CONSTRAINT users_id_team_id_key UNIQUE (id, team_id);
-- TASK ENTITY RULE-001
ALTER TABLE tasks ADD CONSTRAINT tasks_assignee_team_rule
    FOREIGN KEY (assignee_id, team_id) REFERENCES users (id, team_id);

-- +goose Down
ALTER TABLE tasks DROP CONSTRAINT tasks_assignee_team_rule;
DROP TABLE task_logs;
DROP TABLE vof_outbox;
DROP TABLE vof_sessions;
DROP TABLE tasks;
DROP TABLE notifications;
DROP TABLE users;
DROP TABLE teams;
