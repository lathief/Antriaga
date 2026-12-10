package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Core MVP job types and queues (§10.1, implementation-plan.md).
const (
	JobTypeEmailSend      = "email.send"
	JobTypeWebhookDeliver = "webhook.deliver"

	QueueEmail   = "email"
	QueueWebhook = "webhook"

	MinMaxAttempts     = 1
	MaxMaxAttempts     = 10
	DefaultMaxAttempts = 5
	DefaultPayloadVer  = uint16(1)
)

// JobSpec defines the static metadata and payload validator for a (type, payload_version) pair.
type JobSpec struct {
	Type            string
	Queue           string
	PayloadVersion  uint16
	ValidatePayload func(raw []byte) error
}

// Registry maps static (job_type, payload_version) pairs to queues and validators (§10.1, §30).
type Registry struct {
	typeQueues map[string]string
	specs      map[registryKey]JobSpec
}

type registryKey struct {
	jobType string
	version uint16
}

// NewCoreMVPRegistry creates the Core MVP registry supporting email.send (v1) and webhook.deliver (v1).
// Unimplemented blueprint job types (payment.capture, report.generate) return ErrUnsupportedJobType.
func NewCoreMVPRegistry() *Registry {
	r := &Registry{
		typeQueues: make(map[string]string),
		specs:      make(map[registryKey]JobSpec),
	}
	r.Register(JobSpec{
		Type:            JobTypeEmailSend,
		Queue:           QueueEmail,
		PayloadVersion:  1,
		ValidatePayload: validateEmailSendV1,
	})
	r.Register(JobSpec{
		Type:            JobTypeWebhookDeliver,
		Queue:           QueueWebhook,
		PayloadVersion:  1,
		ValidatePayload: validateWebhookDeliverV1,
	})
	return r
}

// Register adds a job specification to the registry.
func (r *Registry) Register(spec JobSpec) {
	r.typeQueues[spec.Type] = spec.Queue
	r.specs[registryKey{jobType: spec.Type, version: spec.PayloadVersion}] = spec
}

// Lookup resolves a (jobType, version) pair, distinguishing unknown type from unsupported payload_version.
func (r *Registry) Lookup(jobType string, version uint16) (JobSpec, error) {
	if _, ok := r.typeQueues[jobType]; !ok {
		return JobSpec{}, &ValidationError{
			Sentinel: ErrUnsupportedJobType,
			Message:  "job type is not supported",
			Details:  []ValidationDetail{{Field: "type", Reason: "unsupported job type"}},
		}
	}
	spec, ok := r.specs[registryKey{jobType: jobType, version: version}]
	if !ok {
		return JobSpec{}, &ValidationError{
			Sentinel: ErrUnsupportedPayloadVersion,
			Message:  "payload version is not supported for this job type",
			Details:  []ValidationDetail{{Field: "payload_version", Reason: "unsupported payload version"}},
		}
	}
	return spec, nil
}

// IsKnownQueue reports whether queue is registered by at least one job type.
func (r *Registry) IsKnownQueue(queue string) bool {
	for _, q := range r.typeQueues {
		if q == queue {
			return true
		}
	}
	return false
}

// ResolveQueue validates an optional client-supplied queue against the server mapping.
func (r *Registry) ResolveQueue(jobType, providedQueue string) (string, error) {
	mapped, ok := r.typeQueues[jobType]
	if !ok {
		return "", &ValidationError{
			Sentinel: ErrUnsupportedJobType,
			Message:  "job type is not supported",
			Details:  []ValidationDetail{{Field: "type", Reason: "unsupported job type"}},
		}
	}
	if providedQueue != "" && providedQueue != mapped {
		return "", &ValidationError{
			Sentinel: ErrQueueMismatch,
			Message:  fmt.Sprintf("queue %q does not match job type %q", providedQueue, jobType),
			Details:  []ValidationDetail{{Field: "queue", Reason: "does not match job type mapping"}},
		}
	}
	return mapped, nil
}

type emailSendV1Payload struct {
	To       string `json:"to"`
	Subject  string `json:"subject"`
	Template string `json:"template"`
}

func validateEmailSendV1(raw []byte) error {
	var p emailSendV1Payload
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return &ValidationError{
			Sentinel: ErrValidationFailed,
			Message:  "invalid email.send payload",
			Details:  []ValidationDetail{{Field: "payload", Reason: "invalid email.send schema"}},
		}
	}

	var details []ValidationDetail
	to := strings.TrimSpace(p.To)
	if to == "" || !strings.Contains(to, "@") || strings.HasPrefix(to, "@") || strings.HasSuffix(to, "@") || strings.ContainsAny(to, " \t\r\n") {
		details = append(details, ValidationDetail{Field: "payload.to", Reason: "must be a valid email address"})
	}
	if strings.TrimSpace(p.Subject) == "" {
		details = append(details, ValidationDetail{Field: "payload.subject", Reason: "must not be empty"})
	}
	if strings.TrimSpace(p.Template) == "" {
		details = append(details, ValidationDetail{Field: "payload.template", Reason: "must not be empty"})
	}
	if len(details) > 0 {
		return &ValidationError{
			Sentinel: ErrValidationFailed,
			Message:  "email.send payload validation failed",
			Details:  details,
		}
	}
	return nil
}

type webhookDeliverV1Payload struct {
	Event       string          `json:"event"`
	ReferenceID string          `json:"reference_id"`
	Data        json.RawMessage `json:"data"`
}

func validateWebhookDeliverV1(raw []byte) error {
	var p webhookDeliverV1Payload
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return &ValidationError{
			Sentinel: ErrValidationFailed,
			Message:  "invalid webhook.deliver payload",
			Details:  []ValidationDetail{{Field: "payload", Reason: "invalid webhook.deliver schema"}},
		}
	}

	var details []ValidationDetail
	if strings.TrimSpace(p.Event) == "" {
		details = append(details, ValidationDetail{Field: "payload.event", Reason: "must not be empty"})
	}
	if strings.TrimSpace(p.ReferenceID) == "" {
		details = append(details, ValidationDetail{Field: "payload.reference_id", Reason: "must not be empty"})
	}
	trimmedData := bytes.TrimSpace(p.Data)
	if len(trimmedData) == 0 || trimmedData[0] != '{' {
		details = append(details, ValidationDetail{Field: "payload.data", Reason: "must be a JSON object"})
	}
	if len(details) > 0 {
		return &ValidationError{
			Sentinel: ErrValidationFailed,
			Message:  "webhook.deliver payload validation failed",
			Details:  details,
		}
	}
	return nil
}
