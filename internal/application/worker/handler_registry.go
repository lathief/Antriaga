package worker

import (
	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
)

// HandlerKey uniquely identifies a registered business handler by (job_type, payload_version) (§30).
type HandlerKey struct {
	Type    string
	Version uint16
}

// HandlerRegistry maps (job_type, payload_version) to concrete JobHandler implementations (§10.1, §30).
type HandlerRegistry struct {
	knownTypes map[string]struct{}
	handlers   map[HandlerKey]ports.JobHandler
}

// NewHandlerRegistry creates an empty HandlerRegistry.
func NewHandlerRegistry() *HandlerRegistry {
	return &HandlerRegistry{
		knownTypes: make(map[string]struct{}),
		handlers:   make(map[HandlerKey]ports.JobHandler),
	}
}

// Register binds a handler to a (jobType, version) pair.
func (r *HandlerRegistry) Register(jobType string, version uint16, handler ports.JobHandler) {
	r.knownTypes[jobType] = struct{}{}
	r.handlers[HandlerKey{Type: jobType, Version: version}] = handler
}

// Lookup resolves a handler, distinguishing unknown job type (permanent) from unsupported payload_version
// during rolling deployment (bounded retryable per §30).
func (r *HandlerRegistry) Lookup(jobType string, version uint16) (ports.JobHandler, error) {
	if _, ok := r.knownTypes[jobType]; !ok {
		return nil, &domain.ExecutionError{
			Code:       "UNKNOWN_JOB_TYPE",
			Retryable:  false,
			SafeReason: "job type is not registered on worker",
		}
	}
	h, ok := r.handlers[HandlerKey{Type: jobType, Version: version}]
	if !ok {
		return nil, &domain.ExecutionError{
			Code:       "UNSUPPORTED_PAYLOAD_VERSION_ON_WORKER",
			Retryable:  true,
			SafeReason: "payload version is not supported by this worker build",
		}
	}
	return h, nil
}
