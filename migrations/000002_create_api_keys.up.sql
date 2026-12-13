CREATE TABLE api_keys (
    id CHAR(36) NOT NULL PRIMARY KEY,
    client_id CHAR(36) NOT NULL,
    label VARCHAR(100) NOT NULL,
    environment VARCHAR(12) NOT NULL,
    secret_digest BINARY(32) NOT NULL,
    pepper_version SMALLINT UNSIGNED NOT NULL DEFAULT 1,
    scopes JSON NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'active',
    expires_at DATETIME(3) NULL,
    revoked_at DATETIME(3) NULL,
    created_at DATETIME(3) NOT NULL,
    updated_at DATETIME(3) NOT NULL,
    UNIQUE KEY uq_api_keys_digest (secret_digest),
    KEY idx_api_keys_client_status (client_id, status),
    KEY idx_api_keys_expiration (status, expires_at),
    CONSTRAINT fk_api_keys_client FOREIGN KEY (client_id) REFERENCES clients(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
