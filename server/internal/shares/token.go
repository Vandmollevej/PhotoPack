package shares

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
)

// A link token has two parts written after each other: the selector, which finds the share in the database, and the
// validator, which is the secret. Only a hash of the validator is stored, and it is compared in constant time, so
// neither a copy of the database nor the time an answer takes gives a working link away.
const (
	selectorSize  = 16 // bytes
	validatorSize = 32 // bytes: 256 bits, far beyond guessing
)

var tokenEncoding = base64.RawURLEncoding.Strict()

var (
	selectorLen  = tokenEncoding.EncodedLen(selectorSize)
	validatorLen = tokenEncoding.EncodedLen(validatorSize)
)

func newToken() (token, selector string, hash []byte, err error) {
	raw := make([]byte, selectorSize+validatorSize)
	if _, err = rand.Read(raw); err != nil {
		return "", "", nil, err
	}
	selector = tokenEncoding.EncodeToString(raw[:selectorSize])
	validator := raw[selectorSize:]
	return selector + tokenEncoding.EncodeToString(validator), selector, hashValidator(validator), nil
}

// parseToken splits a token. Anything that is not the exact shape is refused without looking in the database.
func parseToken(token string) (selector string, validator []byte, ok bool) {
	if len(token) != selectorLen+validatorLen {
		return "", nil, false
	}
	if _, err := tokenEncoding.DecodeString(token[:selectorLen]); err != nil {
		return "", nil, false
	}
	validator, err := tokenEncoding.DecodeString(token[selectorLen:])
	if err != nil {
		return "", nil, false
	}
	return token[:selectorLen], validator, true
}

func hashValidator(validator []byte) []byte {
	sum := sha256.Sum256(validator)
	return sum[:]
}

// sameHash compares in constant time.
func sameHash(a, b []byte) bool { return subtle.ConstantTimeCompare(a, b) == 1 }
