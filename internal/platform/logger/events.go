package logger

// Stable structured log event names (blueprint §16.3).
const (
	EventHTTPRequestCompleted = "http.request_completed"
	EventComponentStarted     = "component.started"
	EventComponentStopping    = "component.stopping"
	EventComponentStopped     = "component.stopped"

	// Admin CLI events (§27.5).
	EventClientCreated  = "client.created"
	EventClientDisabled = "client.disabled"
	EventAPIKeyCreated  = "api_key.created"
	EventAPIKeyRotated  = "api_key.rotated"
	EventAPIKeyRevoked  = "api_key.revoked"

	// Auth & Job intake events (§16.3).
	EventAPIKeyAuthFailed = "api_key.auth_failed"
	EventJobAccepted      = "job.accepted"
	EventJobReplayed      = "job.replayed"
	EventJobRejected      = "job.rejected"
	EventDBCommitFailed   = "db.commit_failed"
)
