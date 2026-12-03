-- Username as the account identifier, address optional (REQ-DB-058, REQ-AUTH-106,
-- DEV-AUTH-24; Database_Schema_Design.md §4).
--
-- Every existing account gets the lower-cased local part of its address as its
-- username; repeats are numbered in id order (the first keeps the bare name, the
-- n-th takes name-n). Addresses are kept as they are. The two key columns hold
-- the lower-cased forms the API writes (strings.ToLower) and compare them
-- byte for byte (utf8mb4_bin): the table's utf8mb4_unicode_ci would also equate
-- accented letters, which SQLite does not. A generated name-n equal to another
-- account's local part fails the unique index and stops the migration.
--
-- MariaDB commits each ALTER on its own, so a stopped run leaves the new columns in
-- place. Every statement is safe to repeat, and the names are computed afresh each
-- time: after the operator fixes the colliding address, starting the API again
-- completes the migration.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS username     VARCHAR(64)  CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci NULL AFTER id,
    ADD COLUMN IF NOT EXISTS username_key VARCHAR(64)  CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NULL AFTER username,
    ADD COLUMN IF NOT EXISTS email_key    VARCHAR(254) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NULL AFTER email;

ALTER TABLE users MODIFY email VARCHAR(254) NULL;

UPDATE users SET email_key = LOWER(email) WHERE email IS NOT NULL;

UPDATE users u
  JOIN (SELECT id,
               LOWER(SUBSTRING_INDEX(email, '@', 1)) AS base,
               ROW_NUMBER() OVER (PARTITION BY LOWER(SUBSTRING_INDEX(email, '@', 1)) ORDER BY id) AS rn
          FROM users) n ON n.id = u.id
   SET u.username = CASE WHEN n.rn = 1 THEN LEFT(n.base, 64)
                         ELSE CONCAT(LEFT(n.base, 63 - CHAR_LENGTH(n.rn)), '-', n.rn) END,
       u.username_key = CASE WHEN n.rn = 1 THEN LEFT(n.base, 64)
                             ELSE CONCAT(LEFT(n.base, 63 - CHAR_LENGTH(n.rn)), '-', n.rn) END;

ALTER TABLE users
    MODIFY username     VARCHAR(64) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci NOT NULL,
    MODIFY username_key VARCHAR(64) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS ux_users_username_key ON users (username_key);
CREATE UNIQUE INDEX IF NOT EXISTS ux_users_email_key ON users (email_key);

-- Uniqueness of the address now lives in email_key (byte for byte on the lower-cased
-- form, as on SQLite); the old index on email compared under utf8mb4_unicode_ci and
-- would also refuse addresses that differ only in accents.
ALTER TABLE users DROP INDEX IF EXISTS email;
