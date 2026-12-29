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

CREATE TABLE kahn_sessions (
    token_hash bytea PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX users_email_key ON users (lower(email));
CREATE INDEX users_team_id_idx ON users (team_id);
CREATE INDEX kahn_sessions_user_id_idx ON kahn_sessions (user_id);

-- +goose Down
DROP TABLE kahn_sessions;
DROP TABLE users;
DROP TABLE teams;
