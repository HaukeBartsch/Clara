-- clara:sqlite-foreign-keys-off
-- Username as the account identifier, address optional (REQ-DB-058, REQ-AUTH-106,
-- DEV-AUTH-24; Database_Schema_Design.md §4).
--
-- SQLite cannot drop NOT NULL from users.email in place, so the table is rebuilt.
-- The first line above makes the runner apply this file with foreign keys off
-- (Database_Schema_Design.md §10): with them on, DROP TABLE users would cascade
-- into every table that references an account. The runner checks
-- PRAGMA foreign_key_check before it commits.
--
-- Every existing account gets the lower-cased local part of its address as its
-- username; repeats are numbered in id order (the first keeps the bare name, the
-- n-th takes name-n). Addresses are kept as they are. Two addresses differing only
-- in letter case, or a generated name-n equal to another account's local part,
-- fail a unique index and stop the migration unchanged.
--
-- SQLite's LOWER() folds ASCII letters only; a non-ASCII local part keeps its
-- capitals in username_key until the account is next written (development and
-- test data only — Database_Schema_Design.md §10).
CREATE TABLE users_new (
    id                      INTEGER PRIMARY KEY,
    username                TEXT NOT NULL,
    username_key            TEXT NOT NULL UNIQUE,
    email                   TEXT,
    email_key               TEXT UNIQUE,
    display_name            TEXT NOT NULL,
    enabled                 INTEGER NOT NULL DEFAULT 1,
    auth_source             TEXT NOT NULL,
    password_hash           TEXT,
    valid_until             TEXT,
    last_login_at           TEXT,
    is_admin                INTEGER NOT NULL DEFAULT 0,
    ui_language             TEXT NOT NULL DEFAULT 'en',
    created_at              TEXT NOT NULL,
    ui_theme                TEXT,
    session_epoch           INTEGER NOT NULL DEFAULT 0,
    preferred_region        TEXT,
    automatic_region        TEXT,
    automatic_region_source TEXT
);

INSERT INTO users_new (id, username, username_key, email, email_key, display_name, enabled,
    auth_source, password_hash, valid_until, last_login_at, is_admin, ui_language, created_at,
    ui_theme, session_epoch, preferred_region, automatic_region, automatic_region_source)
SELECT id,
       CASE WHEN rn = 1 THEN substr(base, 1, 64)
            ELSE substr(base, 1, 63 - length(CAST(rn AS TEXT))) || '-' || rn END,
       CASE WHEN rn = 1 THEN substr(base, 1, 64)
            ELSE substr(base, 1, 63 - length(CAST(rn AS TEXT))) || '-' || rn END,
       email, LOWER(email), display_name, enabled, auth_source, password_hash, valid_until,
       last_login_at, is_admin, ui_language, created_at, ui_theme, session_epoch,
       preferred_region, automatic_region, automatic_region_source
  FROM (SELECT u.*,
               LOWER(CASE WHEN instr(email, '@') > 1 THEN substr(email, 1, instr(email, '@') - 1)
                          ELSE email END) AS base,
               ROW_NUMBER() OVER (
                   PARTITION BY LOWER(CASE WHEN instr(email, '@') > 1
                                           THEN substr(email, 1, instr(email, '@') - 1)
                                           ELSE email END)
                   ORDER BY id) AS rn
          FROM users u);

DROP TABLE users;
ALTER TABLE users_new RENAME TO users;
