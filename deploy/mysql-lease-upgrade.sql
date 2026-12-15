-- Run once on an existing v1 directory before upgrading the servers.
ALTER TABLE bard_clusters ADD COLUMN lease_revision BIGINT NOT NULL DEFAULT 0;
ALTER TABLE bard_directory ADD COLUMN lease_revision BIGINT NOT NULL DEFAULT 0,
    ADD INDEX beats(cluster_id, lease_revision);
