// Package secretbox derives purpose-specific keys from Docklet's master secret
// (DOCKLET_SECRET, or a random one kept in the state file) and seals small values
// with AES-256-GCM.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
)

// Keys holds the keys derived from the master secret.
type Keys struct {
	cookie []byte
	aead   cipher.AEAD
}

// New derives keys from master.
func New(master []byte) (*Keys, error) {
	if len(master) < 16 {
		return nil, errors.New("secret is too short")
	}
	derive := func(info string) []byte {
		k, err := hkdf.Key(sha256.New, master, []byte("docklet"), info, 32)
		if err != nil {
			panic(err) // only fails for absurd lengths
		}
		return k
	}
	block, err := aes.NewCipher(derive("docklet totp encryption v1"))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Keys{cookie: derive("docklet cookie signing v1"), aead: aead}, nil
}

// RandomSecret returns a new base64 master secret.
func RandomSecret() string {
	return base64.RawStdEncoding.EncodeToString(RandomBytes(32))
}

// RandomBytes returns n random bytes.
func RandomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

const sealPrefix = "v1:"

// Seal encrypts plaintext. purpose is bound as associated data, so a value sealed for
// one field can't be swapped into another.
func (k *Keys) Seal(purpose string, plaintext []byte) string {
	nonce := RandomBytes(k.aead.NonceSize())
	out := k.aead.Seal(nonce, nonce, plaintext, []byte(purpose))
	return sealPrefix + base64.RawStdEncoding.EncodeToString(out)
}

// ErrOpen means a sealed value couldn't be decrypted, usually because DOCKLET_SECRET changed.
var ErrOpen = errors.New("can't decrypt a stored secret; was DOCKLET_SECRET changed?")

// Open decrypts a value from Seal.
func (k *Keys) Open(purpose, sealed string) ([]byte, error) {
	raw, ok := strings.CutPrefix(sealed, sealPrefix)
	if !ok {
		return nil, ErrOpen
	}
	b, err := base64.RawStdEncoding.DecodeString(raw)
	if err != nil || len(b) < k.aead.NonceSize() {
		return nil, ErrOpen
	}
	pt, err := k.aead.Open(nil, b[:k.aead.NonceSize()], b[k.aead.NonceSize():], []byte(purpose))
	if err != nil {
		return nil, ErrOpen
	}
	return pt, nil
}

// Sign returns an HMAC-SHA256 tag for msg, base64url-encoded.
func (k *Keys) Sign(msg string) string {
	m := hmac.New(sha256.New, k.cookie)
	m.Write([]byte(msg))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Verify checks a tag from Sign in constant time.
func (k *Keys) Verify(msg, tag string) bool {
	want := k.Sign(msg)
	return hmac.Equal([]byte(want), []byte(tag))
}
