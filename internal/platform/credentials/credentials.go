package credentials

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

const (
	prefix          = "ant"
	minPepperBytes  = 32
	secretRandBytes = 32
	defaultMaxLen   = 256
)

var (
	// ErrInvalidConfig indicates invalid inputs when generating a key.
	ErrInvalidConfig = errors.New("invalid key generation configuration")
	// ErrInvalidKeyFormat indicates a malformed API key string.
	ErrInvalidKeyFormat = errors.New("invalid api key format")
)

// ParsedKey contains the non-secret metadata parsed from an X-API-Key header.
type ParsedKey struct {
	Environment string
	KeyID       string
	Secret      string
}

// Generate creates a cryptographically random API key and its 32-byte HMAC-SHA256 digest (§27.3).
// Format: ant_<live|test>_<key_id_uuid>_<base64url_32_random_bytes>.
func Generate(keyID, env string, pepper []byte) (string, [32]byte, error) {
	var digest [32]byte
	if _, err := uuid.Parse(keyID); err != nil {
		return "", digest, ErrInvalidConfig
	}
	if (env != "live" && env != "test") || len(pepper) < minPepperBytes {
		return "", digest, ErrInvalidConfig
	}

	randomBytes := make([]byte, secretRandBytes)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", digest, err
	}
	secret := base64.RawURLEncoding.EncodeToString(randomBytes)
	plaintext := fmt.Sprintf("%s_%s_%s_%s", prefix, env, keyID, secret)

	mac := hmac.New(sha256.New, pepper)
	_, _ = mac.Write([]byte(plaintext))
	copy(digest[:], mac.Sum(nil))
	return plaintext, digest, nil
}

// Verify checks plaintext against storedDigest in constant time using HMAC-SHA256 (§27.3).
func Verify(plaintext string, storedDigest []byte, pepper []byte) bool {
	if len(storedDigest) != sha256.Size || len(pepper) < minPepperBytes {
		return false
	}
	mac := hmac.New(sha256.New, pepper)
	_, _ = mac.Write([]byte(plaintext))
	return hmac.Equal(storedDigest, mac.Sum(nil))
}

var dummyDigest = make([]byte, sha256.Size)

// DummyCompare performs constant-work HMAC comparison when a key_id is not found (§27.4).
func DummyCompare(plaintext string, pepper []byte) {
	if len(pepper) == 0 {
		return
	}
	mac := hmac.New(sha256.New, pepper)
	_, _ = mac.Write([]byte(plaintext))
	_ = hmac.Equal(dummyDigest, mac.Sum(nil))
}

// Parse validates shape, length, prefix, environment, and UUID key_id using SplitN(..., "_", 4) (§27.1).
// Base64url secrets may contain '_', so SplitN(..., 4) is mandatory.
func Parse(raw string, maxLen int) (ParsedKey, error) {
	if maxLen <= 0 {
		maxLen = defaultMaxLen
	}
	if len(raw) == 0 || len(raw) > maxLen {
		return ParsedKey{}, ErrInvalidKeyFormat
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x21 || raw[i] > 0x7E {
			return ParsedKey{}, ErrInvalidKeyFormat
		}
	}

	parts := strings.SplitN(raw, "_", 4)
	if len(parts) != 4 || parts[0] != prefix {
		return ParsedKey{}, ErrInvalidKeyFormat
	}
	env := parts[1]
	if env != "live" && env != "test" {
		return ParsedKey{}, ErrInvalidKeyFormat
	}
	keyID := parts[2]
	if _, err := uuid.Parse(keyID); err != nil {
		return ParsedKey{}, ErrInvalidKeyFormat
	}
	secret := parts[3]
	if len(secret) < 16 {
		return ParsedKey{}, ErrInvalidKeyFormat
	}

	return ParsedKey{
		Environment: env,
		KeyID:       keyID,
		Secret:      secret,
	}, nil
}

// Service adapts package functions to application/ports.KeyHasher.
type Service struct{}

func (Service) Generate(keyID, env string, pepper []byte) (string, [32]byte, error) {
	return Generate(keyID, env, pepper)
}

func (Service) Verify(plaintext string, storedDigest, pepper []byte) bool {
	return Verify(plaintext, storedDigest, pepper)
}

func (Service) DummyCompare(plaintext string, pepper []byte) {
	DummyCompare(plaintext, pepper)
}

func (Service) Parse(raw string, maxLen int) (string, string, error) {
	p, err := Parse(raw, maxLen)
	if err != nil {
		return "", "", err
	}
	return p.Environment, p.KeyID, nil
}
