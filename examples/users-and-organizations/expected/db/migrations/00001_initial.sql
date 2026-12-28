-- +goose Up
CREATE TABLE organizations (
    id   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name varchar(100) NOT NULL
);

CREATE TABLE users (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name            varchar(100) NOT NULL,
    email           varchar(254) NOT NULL,
    -- RESTRICT blocks deleting an organization that still has users.
    organization_id bigint REFERENCES organizations (id) ON DELETE RESTRICT
);

CREATE UNIQUE INDEX users_email_key ON users (lower(email));
CREATE INDEX users_organization_id_idx ON users (organization_id);

-- +goose Down
DROP TABLE users;
DROP TABLE organizations;
