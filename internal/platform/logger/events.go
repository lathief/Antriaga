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

	// Outbox dispatcher events (§16.3).
	EventOutboxClaimed       = "outbox.claimed"
	EventOutboxPublished     = "outbox.published"
	EventOutboxPublishFailed = "outbox.publish_failed"
	EventOutboxLeaseLost     = "outbox.lease_lost"
	EventOutboxMarkFailed    = "outbox.mark_failed"

	// Worker & Redis execution events (§16.3).
	EventRedisMessageReceived = "redis.message_received"
	EventRedisEnvelopeInvalid = "redis.envelope_invalid"
	EventRedisAckSucceeded    = "redis.ack_succeeded"
	EventRedisAckFailed       = "redis.ack_failed"
	EventJobClaimed           = "job.claimed"
	EventJobStarted           = "job.started"
	EventJobAttemptFailed     = "job.attempt_failed"
	EventJobRetryScheduled    = "job.retry_scheduled"
	EventJobCompleted         = "job.completed"
	EventJobDead              = "job.dead"
	EventWorkerHandlerPanic   = "worker.handler_panic"
	EventWorkerLeaseLost      = "worker.lease_lost"

	// Maintenance scheduler, reaper & reconciler events (§16.3, §29).
	EventSchedulerJobReleased        = "scheduler.job_released"
	EventReaperMessageReclaimed      = "reaper.message_reclaimed"
	EventReaperJobRecovered          = "reaper.job_recovered"
	EventReaperJobDead               = "reaper.job_dead"
	EventReaperAckOnly               = "reaper.ack_only"
	EventReaperConsumerDeleted       = "reaper.consumer_deleted"
	EventReconcilerJobRepublished    = "reconciler.job_republished"
	EventReconcilerInvariantViolated = "reconciler.invariant_violation"
)
