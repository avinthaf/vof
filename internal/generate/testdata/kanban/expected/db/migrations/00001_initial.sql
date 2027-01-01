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
    actor_id    bigint,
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

-- TASK ENTITY history
-- +goose StatementBegin
CREATE FUNCTION tasks_history() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    -- Who is signed in. Empty when nobody is.
    v_actor bigint := NULLIF(current_setting('vof.actor', true), '')::bigint;
    v_who   text := COALESCE((SELECT name::text FROM users WHERE id = v_actor), '');
BEGIN
    IF TG_OP = 'DELETE' THEN
        INSERT INTO task_logs (task_id, actor_id, actor_name, record_name, action)
        VALUES (OLD.id, v_actor, v_who, COALESCE(OLD.title::text, ''), 'deleted');
        RETURN OLD;
    END IF;
    IF TG_OP = 'INSERT' AND COALESCE(NEW.title::text, '') <> '' THEN
        INSERT INTO task_logs (task_id, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        VALUES (NEW.id, v_actor, v_who, COALESCE(NEW.title::text, ''), 'created', 'title',
            NULL, NULL,
            NEW.title::text, NULL);
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.title IS DISTINCT FROM NEW.title THEN
        INSERT INTO task_logs (task_id, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        VALUES (NEW.id, v_actor, v_who, COALESCE(NEW.title::text, ''), 'changed', 'title',
            OLD.title::text, NULL,
            NEW.title::text, NULL);
    END IF;
    IF TG_OP = 'INSERT' AND COALESCE(NEW.status::text, '') <> '' THEN
        INSERT INTO task_logs (task_id, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        VALUES (NEW.id, v_actor, v_who, COALESCE(NEW.title::text, ''), 'created', 'status',
            NULL, NULL,
            NEW.status::text, NULL);
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.status IS DISTINCT FROM NEW.status THEN
        INSERT INTO task_logs (task_id, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        VALUES (NEW.id, v_actor, v_who, COALESCE(NEW.title::text, ''), 'changed', 'status',
            OLD.status::text, NULL,
            NEW.status::text, NULL);
    END IF;
    IF TG_OP = 'INSERT' AND COALESCE(NEW.priority::text, '') <> '' THEN
        INSERT INTO task_logs (task_id, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        VALUES (NEW.id, v_actor, v_who, COALESCE(NEW.title::text, ''), 'created', 'priority',
            NULL, NULL,
            NEW.priority::text, NULL);
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.priority IS DISTINCT FROM NEW.priority THEN
        INSERT INTO task_logs (task_id, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        VALUES (NEW.id, v_actor, v_who, COALESCE(NEW.title::text, ''), 'changed', 'priority',
            OLD.priority::text, NULL,
            NEW.priority::text, NULL);
    END IF;
    IF TG_OP = 'INSERT' AND COALESCE(NEW.assignee_id::text, '') <> '' THEN
        INSERT INTO task_logs (task_id, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        VALUES (NEW.id, v_actor, v_who, COALESCE(NEW.title::text, ''), 'created', 'assignee',
            NULL, NULL,
            NEW.assignee_id::text, (SELECT COALESCE(name::text, '') FROM users WHERE id = NEW.assignee_id));
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.assignee_id IS DISTINCT FROM NEW.assignee_id THEN
        INSERT INTO task_logs (task_id, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        VALUES (NEW.id, v_actor, v_who, COALESCE(NEW.title::text, ''), 'changed', 'assignee',
            OLD.assignee_id::text, (SELECT COALESCE(name::text, '') FROM users WHERE id = OLD.assignee_id),
            NEW.assignee_id::text, (SELECT COALESCE(name::text, '') FROM users WHERE id = NEW.assignee_id));
    END IF;
    IF TG_OP = 'INSERT' AND COALESCE(NEW.estimate::text, '') <> '' THEN
        INSERT INTO task_logs (task_id, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        VALUES (NEW.id, v_actor, v_who, COALESCE(NEW.title::text, ''), 'created', 'estimate',
            NULL, NULL,
            lpad(((extract(epoch FROM NEW.estimate)::bigint / 60) / 1440)::text, greatest(2, length(((extract(epoch FROM NEW.estimate)::bigint / 60) / 1440)::text)), '0') || ':' || lpad(((extract(epoch FROM NEW.estimate)::bigint / 60) / 60 % 24)::text, 2, '0') || ':' || lpad(((extract(epoch FROM NEW.estimate)::bigint / 60) % 60)::text, 2, '0'), NULL);
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.estimate IS DISTINCT FROM NEW.estimate THEN
        INSERT INTO task_logs (task_id, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        VALUES (NEW.id, v_actor, v_who, COALESCE(NEW.title::text, ''), 'changed', 'estimate',
            lpad(((extract(epoch FROM OLD.estimate)::bigint / 60) / 1440)::text, greatest(2, length(((extract(epoch FROM OLD.estimate)::bigint / 60) / 1440)::text)), '0') || ':' || lpad(((extract(epoch FROM OLD.estimate)::bigint / 60) / 60 % 24)::text, 2, '0') || ':' || lpad(((extract(epoch FROM OLD.estimate)::bigint / 60) % 60)::text, 2, '0'), NULL,
            lpad(((extract(epoch FROM NEW.estimate)::bigint / 60) / 1440)::text, greatest(2, length(((extract(epoch FROM NEW.estimate)::bigint / 60) / 1440)::text)), '0') || ':' || lpad(((extract(epoch FROM NEW.estimate)::bigint / 60) / 60 % 24)::text, 2, '0') || ':' || lpad(((extract(epoch FROM NEW.estimate)::bigint / 60) % 60)::text, 2, '0'), NULL);
    END IF;
    IF TG_OP = 'INSERT' AND COALESCE(NEW.due_date::text, '') <> '' THEN
        INSERT INTO task_logs (task_id, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        VALUES (NEW.id, v_actor, v_who, COALESCE(NEW.title::text, ''), 'created', 'due-date',
            NULL, NULL,
            to_char(NEW.due_date, 'YYYY-MM-DD'), NULL);
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.due_date IS DISTINCT FROM NEW.due_date THEN
        INSERT INTO task_logs (task_id, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        VALUES (NEW.id, v_actor, v_who, COALESCE(NEW.title::text, ''), 'changed', 'due-date',
            to_char(OLD.due_date, 'YYYY-MM-DD'), NULL,
            to_char(NEW.due_date, 'YYYY-MM-DD'), NULL);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER tasks_history AFTER INSERT OR UPDATE ON tasks
    FOR EACH ROW EXECUTE FUNCTION tasks_history();
CREATE TRIGGER tasks_history_delete BEFORE DELETE ON tasks
    FOR EACH ROW EXECUTE FUNCTION tasks_history();

-- +goose Down
ALTER TABLE tasks DROP CONSTRAINT tasks_assignee_team_rule;
DROP TABLE task_logs;
DROP TABLE vof_outbox;
DROP TABLE vof_sessions;
DROP TABLE tasks;
DROP TABLE notifications;
DROP TABLE users;
DROP TABLE teams;
DROP FUNCTION IF EXISTS tasks_history() CASCADE;
