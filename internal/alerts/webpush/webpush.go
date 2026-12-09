// Package webpush sends Web Push messages with the standard library only: VAPID
// keys and their JWT (RFC 8292), and the aes128gcm payload encryption (RFC 8291).
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

var b64 = base64.RawURLEncoding

// Keys are the panel's VAPID key pair.
type Keys struct {
	Private string `json:"private"` // the P-256 scalar, base64url
	Public  string `json:"public"`  // the uncompressed point, base64url: what browsers subscribe with
	priv    *ecdsa.PrivateKey
}

// NewKeys makes a key pair.
func NewKeys() (*Keys, error) {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return ParseKeys(b64.EncodeToString(k.Bytes()))
}

// ParseKeys reads a private key and works out the rest.
func ParseKeys(private string) (*Keys, error) {
	d, err := b64.DecodeString(private)
	if err != nil {
		return nil, err
	}
	ek, err := ecdh.P256().NewPrivateKey(d)
	if err != nil {
		return nil, err
	}
	pub := ek.PublicKey().Bytes()
	x, y := new(big.Int).SetBytes(pub[1:33]), new(big.Int).SetBytes(pub[33:])
	priv := &ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, D: new(big.Int).SetBytes(d)}
	return &Keys{Private: private, Public: b64.EncodeToString(pub), priv: priv}, nil
}

// Subscription is what a browser's PushManager.subscribe gives.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

// Urgency tells the push service how soon to wake the device.
type Urgency string

// Urgencies (RFC 8030).
const (
	High   Urgency = "high"
	Normal Urgency = "normal"
	Low    Urgency = "low"
)

// ErrGone means the subscription is no longer valid: forget it.
var ErrGone = errors.New("the subscription has expired or was removed")

// Client sends pushes.
type Client struct {
	Keys *Keys
	// Subject is the contact the push service may use (mailto: or https:).
	Subject string
	HTTP    *http.Client
	now     func() time.Time
}

// Send encrypts payload for sub and posts it to the push service.
func (c *Client) Send(ctx context.Context, sub Subscription, payload []byte, urgency Urgency, ttl time.Duration) error {
	body, err := Encrypt(sub, payload, nil, nil)
	if err != nil {
		return err
	}
	u, err := url.Parse(sub.Endpoint)
	if err != nil || u.Scheme != "https" {
		return errors.New("the push endpoint isn't an https URL")
	}
	jwt, err := c.token(u.Scheme + "://" + u.Host)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "vapid t="+jwt+", k="+c.Keys.Public)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(ttl.Seconds())))
	req.Header.Set("Urgency", string(urgency))
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return ErrGone
	case res.StatusCode >= 300:
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("the push service answered %d: %s", res.StatusCode, bytes.TrimSpace(b))
	}
	return nil
}

// token is the VAPID JWT for a push service's origin, valid 12 hours.
func (c *Client) token(aud string) (string, error) {
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	header := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": aud, "exp": now().Add(12 * time.Hour).Unix(), "sub": c.Subject})
	msg := header + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(msg))
	r, s, err := ecdsa.Sign(rand.Reader, c.Keys.priv, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return msg + "." + b64.EncodeToString(sig), nil
}

// recordSize is the record size the header states; one record holds any payload
// a push service accepts (4 KB).
const recordSize = 4096

// Encrypt makes an aes128gcm body for sub (RFC 8291). salt and the sender's key are
// random unless given, which only tests do.
func Encrypt(sub Subscription, plaintext []byte, salt []byte, senderPriv []byte) ([]byte, error) {
	uaPub, err := b64.DecodeString(sub.P256dh)
	if err != nil {
		return nil, fmt.Errorf("the subscription's key: %w", err)
	}
	authSecret, err := b64.DecodeString(sub.Auth)
	if err != nil || len(authSecret) < 16 {
		return nil, errors.New("the subscription's auth secret is wrong")
	}
	curve := ecdh.P256()
	ua, err := curve.NewPublicKey(uaPub)
	if err != nil {
		return nil, fmt.Errorf("the subscription's key: %w", err)
	}
	var as *ecdh.PrivateKey
	if senderPriv != nil {
		as, err = curve.NewPrivateKey(senderPriv)
	} else {
		as, err = curve.GenerateKey(rand.Reader)
	}
	if err != nil {
		return nil, err
	}
	if salt == nil {
		salt = make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return nil, err
		}
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPub := as.PublicKey().Bytes()
	keyInfo := append(append([]byte("WebPush: info\x00"), uaPub...), asPub...)
	ikm, err := hkdf.Key(sha256.New, shared, authSecret, string(keyInfo), 32)
	if err != nil {
		return nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(plaintext)+1+16 > recordSize {
		return nil, errors.New("the message is too long for one push")
	}
	sealed := gcm.Seal(nil, nonce, append(append([]byte{}, plaintext...), 0x02), nil)
	out := make([]byte, 0, 16+4+1+len(asPub)+len(sealed))
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(out, byte(len(asPub)))
	out = append(out, asPub...)
	return append(out, sealed...), nil
}
