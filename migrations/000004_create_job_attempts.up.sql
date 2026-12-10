CREATE TABLE job_attempts (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    job_id CHAR(36) NOT NULL,
    attempt_number INT NOT NULL,
    worker_id VARCHAR(128) NOT NULL,
    lease_token CHAR(36) NOT NULL,
    status VARCHAR(24) NOT NULL,
    error_code VARCHAR(80) NULL,
    error_message TEXT NULL,
    started_at DATETIME(3) NOT NULL,
    finished_at DATETIME(3) NULL,
    duration_ms BIGINT NULL,
    created_at DATETIME(3) NOT NULL,
    UNIQUE KEY uq_attempt_job_number (job_id, attempt_number),
    KEY idx_attempts_job (job_id, started_at),
    CONSTRAINT fk_attempts_job FOREIGN KEY (job_id) REFERENCES jobs(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
