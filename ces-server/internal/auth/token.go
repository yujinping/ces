package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
)

const DeviceTokenPrefix = "ces_dev_"

// HashToken returns the lowercase hex sha256 of a bearer token. Only this
// value is ever persisted.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomToken(prefix string, n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(buf)
}

// NewDeviceToken returns plaintext, its hash and a short display prefix/name.
func NewDeviceToken() (plaintext, hash, prefix string) {
	plaintext = randomToken(DeviceTokenPrefix, 24)
	hash = HashToken(plaintext)
	prefix = plaintext[:len(DeviceTokenPrefix)+4]
	return plaintext, hash, prefix
}

// NewAdminToken returns a new administrator token and its hash.
func NewAdminToken() (plaintext, hash string) {
	plaintext = randomToken("ces_admin_", 32)
	return plaintext, HashToken(plaintext)
}

// NewSessionToken returns a random opaque session identifier.
func NewSessionToken() string { return randomToken("ses_", 32) }

// NewCSRFToken returns a random CSRF token for an admin session.
func NewCSRFToken() string { return randomToken("csrf_", 24) }
