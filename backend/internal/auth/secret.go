// Package auth implements password verification, sessions, feed tokens and
// encrypted token storage.
package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// HashToken returns the lowercase SHA-256 hex digest used as an index.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewFeedToken returns a 32-byte random token and its hash.
func NewFeedToken() (token, hash string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	return token, HashToken(token), nil
}

// Box encrypts feed tokens with AES-256-GCM using APP_SECRET.
type Box struct {
	aead cipher.AEAD
}

const boxVersion byte = 1

func NewBox(secret []byte) (*Box, error) {
	if len(secret) != 32 {
		return nil, fmt.Errorf("secret must be 32 bytes")
	}
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Encrypt returns a versioned base64url payload containing nonce and ciphertext.
func (b *Box) Encrypt(plaintext string) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := b.aead.Seal(nil, nonce, []byte(plaintext), []byte{boxVersion})
	payload := append([]byte{boxVersion}, nonce...)
	payload = append(payload, sealed...)
	return base64.RawURLEncoding.EncodeToString(payload), nil
}

// Decrypt opens a payload produced by Encrypt.
func (b *Box) Decrypt(encoded string) (string, error) {
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", fmt.Errorf("decode token: %w", err)
	}
	nonceSize := b.aead.NonceSize()
	if len(payload) < 1+nonceSize+1 || payload[0] != boxVersion {
		return "", fmt.Errorf("unsupported token payload")
	}
	nonce := payload[1 : 1+nonceSize]
	plaintext, err := b.aead.Open(nil, nonce, payload[1+nonceSize:], []byte{boxVersion})
	if err != nil {
		return "", fmt.Errorf("decrypt token: %w", err)
	}
	return string(plaintext), nil
}
