package metrics

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// APIMetrics holds low-cardinality Prometheus metrics for cmd/api (§16.10).
// Never attach high-cardinality labels (job_id, request_id, idempotency_key, client_id).
type APIMetrics struct {
	Registry      *prometheus.Registry
	JobsCreated   *prometheus.CounterVec
	APIRejected   *prometheus.CounterVec
	APIAuthFailed *prometheus.CounterVec
}

// NewAPIMetrics creates an isolated Prometheus registry and registers core API metrics.
func NewAPIMetrics() *APIMetrics {
	reg := prometheus.NewRegistry()

	jobsCreated := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "antriaga_jobs_created_total",
		Help: "Total jobs durably accepted into MySQL.",
	}, []string{"type", "queue"})

	apiRejected := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "antriaga_api_rejected_total",
		Help: "Total API job requests rejected by validation, quota, or backpressure.",
	}, []string{"reason"})

	apiAuthFailed := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "antriaga_api_auth_failed_total",
		Help: "Total API authentication or authorization rejections.",
	}, []string{"reason"})

	reg.MustRegister(jobsCreated, apiRejected, apiAuthFailed)

	return &APIMetrics{
		Registry:      reg,
		JobsCreated:   jobsCreated,
		APIRejected:   apiRejected,
		APIAuthFailed: apiAuthFailed,
	}
}

// Handler returns the HTTP handler serving Prometheus metrics text format.
func (m *APIMetrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{})
}

// MaintenanceMetrics holds low-cardinality Prometheus metrics for cmd/maintenance (§16.10).
type MaintenanceMetrics struct {
	Registry                   *prometheus.Registry
	OutboxPending              *prometheus.GaugeVec
	OutboxOldestPendingSeconds prometheus.Gauge
	QueueDepth                 *prometheus.GaugeVec
	PELUndecodable             *prometheus.CounterVec
	RedisPublishErrors         prometheus.Counter
}

// NewMaintenanceMetrics creates an isolated Prometheus registry for maintenance loops.
func NewMaintenanceMetrics() *MaintenanceMetrics {
	reg := prometheus.NewRegistry()

	outboxPending := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "antriaga_outbox_pending",
		Help: "Current number of pending or publishing outbox events per queue.",
	}, []string{"queue"})

	outboxOldest := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "antriaga_outbox_oldest_pending_seconds",
		Help: "Age in seconds of the oldest pending or publishing outbox event.",
	})

	queueDepth := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "antriaga_queue_depth",
		Help: "Current Redis Stream length per queue.",
	}, []string{"queue"})

	pelUndecodable := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "antriaga_pel_undecodable",
		Help: "Total undecodable Redis Stream envelopes left in the PEL.",
	}, []string{"queue"})

	publishErrors := prometheus.NewCounter(prometheus.CounterOpts{
		Name: "antriaga_redis_publish_errors_total",
		Help: "Total outbox publish errors against Redis.",
	})

	reg.MustRegister(outboxPending, outboxOldest, queueDepth, pelUndecodable, publishErrors)

	return &MaintenanceMetrics{
		Registry:                   reg,
		OutboxPending:              outboxPending,
		OutboxOldestPendingSeconds: outboxOldest,
		QueueDepth:                 queueDepth,
		PELUndecodable:             pelUndecodable,
		RedisPublishErrors:         publishErrors,
	}
}

// Handler returns the Prometheus HTTP handler for maintenance metrics.
func (m *MaintenanceMetrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{})
}

// WorkerMetrics holds low-cardinality Prometheus metrics for cmd/worker (§16.10).
type WorkerMetrics struct {
	Registry       *prometheus.Registry
	JobsCompleted  *prometheus.CounterVec
	JobsDead       *prometheus.CounterVec
	JobsRetried    *prometheus.CounterVec
	WorkerInflight *prometheus.GaugeVec
	AvailableSlots prometheus.Gauge
	LeaseLost      *prometheus.CounterVec
	PELUndecodable *prometheus.CounterVec
	RedisAckErrors *prometheus.CounterVec
	DBCommitErrors *prometheus.CounterVec
}

// NewWorkerMetrics creates an isolated Prometheus registry for worker instances.
func NewWorkerMetrics() *WorkerMetrics {
	reg := prometheus.NewRegistry()

	jobsCompleted := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "antriaga_jobs_completed_total",
		Help: "Total jobs committed as completed.",
	}, []string{"type", "queue"})

	jobsDead := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "antriaga_jobs_dead_total",
		Help: "Total jobs committed as dead.",
	}, []string{"type", "queue", "reason"})

	jobsRetried := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "antriaga_jobs_retried_total",
		Help: "Total job attempts committed for retry.",
	}, []string{"type", "queue"})

	inflight := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "antriaga_worker_inflight",
		Help: "Current number of in-flight jobs being processed by this worker.",
	}, []string{"queue"})

	availableSlots := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "antriaga_worker_available_slots",
		Help: "Current number of free concurrency slots on this worker.",
	})

	leaseLost := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "antriaga_worker_lease_lost_total",
		Help: "Total heartbeat or finalization rejections due to lost DB lease.",
	}, []string{"queue"})

	pelUndecodable := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "antriaga_pel_undecodable",
		Help: "Total undecodable Redis Stream envelopes left in the PEL.",
	}, []string{"queue"})

	ackErrors := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "antriaga_redis_ack_errors_total",
		Help: "Total Redis XACK errors after durable DB commit.",
	}, []string{"queue"})

	dbCommitErrors := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "antriaga_db_commit_errors_total",
		Help: "Total database commit/infrastructure errors.",
	}, []string{"component"})

	reg.MustRegister(
		jobsCompleted, jobsDead, jobsRetried,
		inflight, availableSlots, leaseLost,
		pelUndecodable, ackErrors, dbCommitErrors,
	)

	return &WorkerMetrics{
		Registry:       reg,
		JobsCompleted:  jobsCompleted,
		JobsDead:       jobsDead,
		JobsRetried:    jobsRetried,
		WorkerInflight: inflight,
		AvailableSlots: availableSlots,
		LeaseLost:      leaseLost,
		PELUndecodable: pelUndecodable,
		RedisAckErrors: ackErrors,
		DBCommitErrors: dbCommitErrors,
	}
}

// Handler returns the Prometheus HTTP handler for worker metrics.
func (m *WorkerMetrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{})
}
