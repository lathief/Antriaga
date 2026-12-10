package credentials_test

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/lathief/Antriaga/internal/platform/credentials"
	"github.com/stretchr/testify/require"
)

func testPepper() []byte {
	return bytes.Repeat([]byte{0x5a}, 32)
}

func TestGenerate_1000UniqueKeysAndVerify(t *testing.T) {
	pepper := testPepper()
	seenPlain := make(map[string]struct{}, 1000)
	seenDigest := make(map[string]struct{}, 1000)

	for i := 0; i < 1000; i++ {
		id, err := uuid.NewV7()
		require.NoError(t, err)
		plain, digest, err := credentials.Generate(id.String(), "test", pepper)
		require.NoError(t, err)

		_, dupPlain := seenPlain[plain]
		require.False(t, dupPlain, "duplicate plaintext at %d", i)
		seenPlain[plain] = struct{}{}

		hexDigest := hex.EncodeToString(digest[:])
		_, dupDigest := seenDigest[hexDigest]
		require.False(t, dupDigest, "duplicate digest at %d", i)
		seenDigest[hexDigest] = struct{}{}

		require.True(t, credentials.Verify(plain, digest[:], pepper))
		require.False(t, credentials.Verify(plain+"x", digest[:], pepper))

		wrongPepper := bytes.Repeat([]byte{0x3c}, 32)
		require.False(t, credentials.Verify(plain, digest[:], wrongPepper))

		parsed, err := credentials.Parse(plain, 256)
		require.NoError(t, err)
		require.Equal(t, "test", parsed.Environment)
		require.Equal(t, id.String(), parsed.KeyID)
	}
}

func TestParse_HandlesUnderscoresInBase64URLSecret(t *testing.T) {
	id, err := uuid.NewV7()
	require.NoError(t, err)
	raw := "ant_live_" + id.String() + "_abc_def_ghi_1234567890"
	parsed, err := credentials.Parse(raw, 256)
	require.NoError(t, err)
	require.Equal(t, "live", parsed.Environment)
	require.Equal(t, id.String(), parsed.KeyID)
	require.Equal(t, "abc_def_ghi_1234567890", parsed.Secret)

	// Invalid cases
	for _, bad := range []string{
		"",
		"wrong_live_" + id.String() + "_abcdefghijklmnop",
		"ant_prod_" + id.String() + "_abcdefghijklmnop",
		"ant_live_not-a-uuid_abcdefghijklmnop",
		"ant_live_" + id.String() + "_short",
		"ant_live_" + id.String() + "_" + strings.Repeat("a", 300),
		"ant_live_" + id.String() + "_has space 12345678",
	} {
		_, err := credentials.Parse(bad, 256)
		require.ErrorIs(t, err, credentials.ErrInvalidKeyFormat, "input=%q", bad)
	}
}

func TestGenerate_RejectsInvalidConfig(t *testing.T) {
	id, err := uuid.NewV7()
	require.NoError(t, err)

	_, _, err = credentials.Generate("bad-uuid", "test", testPepper())
	require.ErrorIs(t, err, credentials.ErrInvalidConfig)

	_, _, err = credentials.Generate(id.String(), "staging", testPepper())
	require.ErrorIs(t, err, credentials.ErrInvalidConfig)

	_, _, err = credentials.Generate(id.String(), "test", []byte("short"))
	require.ErrorIs(t, err, credentials.ErrInvalidConfig)
}
