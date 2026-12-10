package domain_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lathief/Antriaga/internal/domain"
	"github.com/stretchr/testify/require"
)

type idempotencyFixture struct {
	DefaultPayloadVersion uint16 `json:"default_payload_version"`
	DefaultMaxAttempts    int    `json:"default_max_attempts"`
	Cases                 []struct {
		ID    string `json:"id"`
		First *struct {
			Key    string `json:"key"`
			Body   string `json:"body"`
			Expect string `json:"expect"`
		} `json:"first"`
		Second struct {
			Key    string `json:"key"`
			Body   string `json:"body"`
			Expect string `json:"expect"`
		} `json:"second"`
	} `json:"cases"`
}

func TestCanonicalizer_IdempotencyCasesFixture(t *testing.T) {
	fixturePath := filepath.Join("..", "..", "docs", "examples", "idempotency-cases.json")
	raw, err := os.ReadFile(fixturePath)
	require.NoError(t, err)

	var fx idempotencyFixture
	require.NoError(t, json.Unmarshal(raw, &fx))
	require.Len(t, fx.Cases, 8)

	reg := domain.NewCoreMVPRegistry()

	for _, tc := range fx.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			if tc.First == nil {
				_, err := domain.CanonicalizeCreateJobRequest([]byte(tc.Second.Body), reg, fx.DefaultPayloadVersion, fx.DefaultMaxAttempts)
				require.Equal(t, "invalid_400", tc.Second.Expect)
				require.ErrorIs(t, err, domain.ErrDuplicateJSONKey)
				return
			}

			require.NoError(t, domain.ValidateIdempotencyKey(tc.First.Key))
			require.NoError(t, domain.ValidateIdempotencyKey(tc.Second.Key))

			firstCanon, err := domain.CanonicalizeCreateJobRequest([]byte(tc.First.Body), reg, fx.DefaultPayloadVersion, fx.DefaultMaxAttempts)
			require.NoError(t, err)
			secondCanon, err := domain.CanonicalizeCreateJobRequest([]byte(tc.Second.Body), reg, fx.DefaultPayloadVersion, fx.DefaultMaxAttempts)
			require.NoError(t, err)

			switch tc.Second.Expect {
			case "same_job":
				require.Equal(t, tc.First.Key, tc.Second.Key)
				require.Equal(t, firstCanon.RequestHash, secondCanon.RequestHash)
				require.Equal(t, string(firstCanon.CanonicalJSON), string(secondCanon.CanonicalJSON))
			case "conflict_409":
				require.Equal(t, tc.First.Key, tc.Second.Key)
				require.NotEqual(t, firstCanon.RequestHash, secondCanon.RequestHash)
			case "create":
				// Case-sensitive distinct keys
				require.NotEqual(t, tc.First.Key, tc.Second.Key)
				require.Equal(t, firstCanon.RequestHash, secondCanon.RequestHash)
			default:
				t.Fatalf("unexpected expectation %q", tc.Second.Expect)
			}
		})
	}
}

func TestCanonicalizer_PreservesWebhookNumericTokens(t *testing.T) {
	reg := domain.NewCoreMVPRegistry()
	body := `{"type":"webhook.deliver","payload":{"event":"order.paid","reference_id":"ORD-1","data":{"big":9007199254740993,"precise":0.123456789012345678901,"int":1,"dec":1.0}}}`
	canon, err := domain.CanonicalizeCreateJobRequest([]byte(body), reg, 1, 5)
	require.NoError(t, err)
	require.Contains(t, canon.PayloadRaw, "9007199254740993")
	require.Contains(t, canon.PayloadRaw, "0.123456789012345678901")
	require.Contains(t, string(canon.CanonicalJSON), `"big":9007199254740993`)
	require.Contains(t, string(canon.CanonicalJSON), `"precise":0.123456789012345678901`)
	require.Contains(t, string(canon.CanonicalJSON), `"dec":1.0`)
}

func TestValidateIdempotencyKey(t *testing.T) {
	require.NoError(t, domain.ValidateIdempotencyKey("Event-A_123:~!"))
	require.NoError(t, domain.ValidateIdempotencyKey(strings.Repeat("a", 150)))

	for _, bad := range []string{"", " ", "has space", "has\ttab", "has\nnewline", strings.Repeat("a", 151), "non-ascii-é"} {
		require.ErrorIs(t, domain.ValidateIdempotencyKey(bad), domain.ErrInvalidIdempotencyKey, "key=%q", bad)
	}
}
