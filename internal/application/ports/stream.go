package ports

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// StreamSchemaVersionV1 is the Redis Streams transport envelope version (§8.2).
const StreamSchemaVersionV1 = 1

var (
	ErrInvalidStreamEnvelope     = errors.New("invalid redis stream envelope")
	ErrUnsupportedEnvelopeSchema = errors.New("unsupported redis stream schema version")
)

// StreamEnvelope is the 5-field Redis Streams v1 transport payload (§8.2).
// Worker and reaper share DecodeStreamEnvelope to validate every incoming message.
type StreamEnvelope struct {
	EventID       string
	JobID         string
	Queue         string
	EnqueueSeq    int64
	SchemaVersion int
}

// StreamMessage pairs a Redis Stream entry ID with its raw field map.
type StreamMessage struct {
	Queue    string
	StreamID string
	Values   map[string]any
}

// Encode converts a validated v1 envelope into Redis XADD field-value pairs.
func (e StreamEnvelope) Encode() (map[string]any, error) {
	if strings.TrimSpace(e.EventID) == "" || strings.TrimSpace(e.JobID) == "" || strings.TrimSpace(e.Queue) == "" {
		return nil, fmt.Errorf("%w: missing required identifier", ErrInvalidStreamEnvelope)
	}
	if e.EnqueueSeq <= 0 {
		return nil, fmt.Errorf("%w: enqueue_seq must be positive", ErrInvalidStreamEnvelope)
	}
	ver := e.SchemaVersion
	if ver == 0 {
		ver = StreamSchemaVersionV1
	}
	if ver != StreamSchemaVersionV1 {
		return nil, fmt.Errorf("%w: %d", ErrUnsupportedEnvelopeSchema, ver)
	}
	return map[string]any{
		"event_id":       e.EventID,
		"job_id":         e.JobID,
		"queue":          e.Queue,
		"enqueue_seq":    strconv.FormatInt(e.EnqueueSeq, 10),
		"schema_version": strconv.Itoa(ver),
	}, nil
}

// DecodeStreamEnvelope strictly parses and validates the 5 required Redis fields (§8.2).
// expectedQueue (when non-empty) must match the envelope queue field.
func DecodeStreamEnvelope(expectedQueue string, values map[string]any) (StreamEnvelope, error) {
	if values == nil {
		return StreamEnvelope{}, fmt.Errorf("%w: empty field map", ErrInvalidStreamEnvelope)
	}
	eventID, ok := readStringField(values, "event_id")
	if !ok || eventID == "" {
		return StreamEnvelope{}, fmt.Errorf("%w: missing event_id", ErrInvalidStreamEnvelope)
	}
	jobID, ok := readStringField(values, "job_id")
	if !ok || jobID == "" {
		return StreamEnvelope{}, fmt.Errorf("%w: missing job_id", ErrInvalidStreamEnvelope)
	}
	queue, ok := readStringField(values, "queue")
	if !ok || queue == "" {
		return StreamEnvelope{}, fmt.Errorf("%w: missing queue", ErrInvalidStreamEnvelope)
	}
	if expectedQueue != "" && queue != expectedQueue {
		return StreamEnvelope{}, fmt.Errorf("%w: queue mismatch", ErrInvalidStreamEnvelope)
	}
	rawSeq, ok := readStringField(values, "enqueue_seq")
	if !ok || rawSeq == "" {
		return StreamEnvelope{}, fmt.Errorf("%w: missing enqueue_seq", ErrInvalidStreamEnvelope)
	}
	seq, err := strconv.ParseInt(rawSeq, 10, 64)
	if err != nil || seq <= 0 {
		return StreamEnvelope{}, fmt.Errorf("%w: invalid enqueue_seq", ErrInvalidStreamEnvelope)
	}
	rawVer, ok := readStringField(values, "schema_version")
	if !ok || rawVer == "" {
		return StreamEnvelope{}, fmt.Errorf("%w: missing schema_version", ErrInvalidStreamEnvelope)
	}
	ver, err := strconv.Atoi(rawVer)
	if err != nil {
		return StreamEnvelope{}, fmt.Errorf("%w: invalid schema_version", ErrInvalidStreamEnvelope)
	}
	if ver != StreamSchemaVersionV1 {
		return StreamEnvelope{}, fmt.Errorf("%w: %d", ErrUnsupportedEnvelopeSchema, ver)
	}

	return StreamEnvelope{
		EventID:       eventID,
		JobID:         jobID,
		Queue:         queue,
		EnqueueSeq:    seq,
		SchemaVersion: ver,
	}, nil
}

func readStringField(values map[string]any, key string) (string, bool) {
	raw, ok := values[key]
	if !ok || raw == nil {
		return "", false
	}
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v), true
	case []byte:
		return strings.TrimSpace(string(v)), true
	default:
		return "", false
	}
}

// StreamPublisher publishes job-ready envelopes to Redis Streams.
type StreamPublisher interface {
	Publish(ctx context.Context, queue string, envelope StreamEnvelope) (streamID string, err error)
	StreamLen(ctx context.Context, queue string) (int64, error)
}

// StreamConsumer consumes and acknowledges Redis Streams messages for a consumer group.
type StreamConsumer interface {
	EnsureGroups(ctx context.Context, queues []string) error
	ReadGroup(ctx context.Context, consumer string, queues []string, count int64, block time.Duration) ([]StreamMessage, error)
	Ack(ctx context.Context, queue, streamID string) error
}
