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
