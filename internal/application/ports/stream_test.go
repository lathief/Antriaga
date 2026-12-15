package ports_test

import (
	"testing"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/stretchr/testify/require"
)

func TestStreamEnvelopeEncodeDecodeV1(t *testing.T) {
	in := ports.StreamEnvelope{
		EventID:       "evt-1",
		JobID:         "job-1",
		Queue:         "email",
		EnqueueSeq:    2,
		SchemaVersion: ports.StreamSchemaVersionV1,
	}
	encoded, err := in.Encode()
	require.NoError(t, err)
	require.Equal(t, "1", encoded["schema_version"])
	require.Equal(t, "2", encoded["enqueue_seq"])

	decoded, err := ports.DecodeStreamEnvelope("email", encoded)
	require.NoError(t, err)
	require.Equal(t, in, decoded)
}

func TestStreamEnvelopeDecodeRejectsInvalidAndUnsupported(t *testing.T) {
	valid := map[string]any{
		"event_id":       "evt-1",
		"job_id":         "job-1",
		"queue":          "email",
		"enqueue_seq":    "1",
		"schema_version": "1",
	}

	// Missing each required field.
	for _, field := range []string{"event_id", "job_id", "queue", "enqueue_seq", "schema_version"} {
		bad := make(map[string]any, len(valid))
		for k, v := range valid {
			if k != field {
				bad[k] = v
			}
		}
		_, err := ports.DecodeStreamEnvelope("email", bad)
		require.ErrorIs(t, err, ports.ErrInvalidStreamEnvelope, "missing %s", field)
	}

	// Unsupported schema_version.
	badVer := map[string]any{
		"event_id":       "evt-1",
		"job_id":         "job-1",
		"queue":          "email",
		"enqueue_seq":    "1",
		"schema_version": "2",
	}
	_, err := ports.DecodeStreamEnvelope("email", badVer)
	require.ErrorIs(t, err, ports.ErrUnsupportedEnvelopeSchema)

	// Queue mismatch.
	_, err = ports.DecodeStreamEnvelope("webhook", valid)
	require.ErrorIs(t, err, ports.ErrInvalidStreamEnvelope)

	// Non-positive enqueue_seq.
	badSeq := map[string]any{
		"event_id":       "evt-1",
		"job_id":         "job-1",
		"queue":          "email",
		"enqueue_seq":    "0",
		"schema_version": "1",
	}
	_, err = ports.DecodeStreamEnvelope("email", badSeq)
	require.ErrorIs(t, err, ports.ErrInvalidStreamEnvelope)
}
