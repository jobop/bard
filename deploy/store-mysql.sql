-- MySQL 8. Only the HTTP Session Store uses these tables.
CREATE TABLE IF NOT EXISTS bard_store_heads (
    bucket VARBINARY(255) NOT NULL,
    session_key VARBINARY(255) NOT NULL,
    current_id BINARY(32) NOT NULL,
    previous_id BINARY(32),
    expires_at BIGINT NOT NULL,
    PRIMARY KEY (bucket, session_key),
    KEY expiry (bucket, expires_at)
) ENGINE=InnoDB;

-- Store bytes in the same transaction as the CAS until S3 acknowledges
-- the upload. A zero cleanup deadline marks a retired version.
CREATE TABLE IF NOT EXISTS bard_store_objects (
    bucket VARBINARY(255) NOT NULL,
    object_id BINARY(32) NOT NULL,
    policy MEDIUMBLOB NOT NULL,
    cleanup_at BIGINT NOT NULL,
    pending_data LONGBLOB,
    next_work BIGINT NOT NULL,
    lease_until BIGINT NOT NULL DEFAULT 0,
    attempts INT UNSIGNED NOT NULL DEFAULT 0,
    PRIMARY KEY (bucket, object_id),
    KEY work_queue (bucket, next_work)
) ENGINE=InnoDB;

-- Replay acknowledgements contain no body. Survive a crash after COMMIT.
CREATE TABLE IF NOT EXISTS bard_store_receipts (
    ticket BINARY(64) PRIMARY KEY,
    receipt BLOB NOT NULL,
    until_at BIGINT NOT NULL,
    KEY expiry (until_at)
) ENGINE=InnoDB;
