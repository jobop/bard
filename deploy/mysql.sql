CREATE TABLE IF NOT EXISTS bard_registry (
    id TINYINT PRIMARY KEY CHECK (id = 1),
    policy_hash BINARY(64) NULL,
    revision BIGINT NOT NULL DEFAULT 0,
    lease_revision BIGINT NOT NULL DEFAULT 0
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS bard_entries (
    entry_key VARBINARY(192) NOT NULL,
    revision BIGINT NOT NULL,
    payload MEDIUMBLOB NULL,
    expires_at DATETIME(6) NULL,
    lease_revision BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY(entry_key),
    INDEX beats(lease_revision),
    INDEX changes(revision),
    INDEX expiry(expires_at)
) ENGINE=InnoDB;
