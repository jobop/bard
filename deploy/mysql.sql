CREATE TABLE IF NOT EXISTS bard_clusters (
    cluster_id VARBINARY(48) PRIMARY KEY,
    policy_generation BIGINT UNSIGNED NOT NULL,
    policy_hash BINARY(64) NOT NULL,
    revision BIGINT NOT NULL DEFAULT 0,
    lease_revision BIGINT NOT NULL DEFAULT 0
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS bard_directory (
    cluster_id VARBINARY(48) NOT NULL,
    entry_key VARBINARY(192) NOT NULL,
    revision BIGINT NOT NULL,
    payload MEDIUMBLOB NULL,
    expires_at DATETIME(6) NULL,
    lease_revision BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY(cluster_id, entry_key),
    INDEX beats(cluster_id, lease_revision),
    INDEX changes(cluster_id, revision),
    INDEX expiry(cluster_id, expires_at)
) ENGINE=InnoDB;
