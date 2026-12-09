package webpush

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The example in RFC 8291, appendix A.
func TestEncryptRFC8291Example(t *testing.T) {
	sub := Subscription{
		P256dh: "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4",
		Auth:   "BTBZMqHH6r4Tts7J_aSIgg",
	}
	salt, _ := b64.DecodeString("DGv6ra1nlYgDCS1FRnbzlw")
	as, _ := b64.DecodeString("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw")
	got, err := Encrypt(sub, []byte("When I grow up, I want to be a watermelon"), salt, as)
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if b64.EncodeToString(got) != want {
		t.Fatalf("got  %s\nwant %s", b64.EncodeToString(got), want)
	}
}

// decrypt is the browser's side, to check a round trip.
func decrypt(t *testing.T, ua *ecdh.PrivateKey, auth, body []byte) []byte {
	t.Helper()
	salt, idlen := body[:16], int(body[20])
	asPub := body[21 : 21+idlen]
	as, _ := ecdh.P256().NewPublicKey(asPub)
	shared, _ := ua.ECDH(as)
	info := append(append([]byte("WebPush: info\x00"), ua.PublicKey().Bytes()...), asPub...)
	ikm, _ := hkdf.Key(sha256.New, shared, auth, string(info), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	out, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if out[len(out)-1] != 2 {
		t.Fatal("missing the last-record delimiter")
	}
	return out[:len(out)-1]
}

func TestSendToAPushService(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	keys, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	var got *http.Request
	var body []byte
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/gone") {
			w.WriteHeader(http.StatusGone)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	c := &Client{Keys: keys, Subject: "https://example.com", HTTP: srv.Client()}
	sub := Subscription{Endpoint: srv.URL + "/push/abc", P256dh: b64.EncodeToString(ua.PublicKey().Bytes()), Auth: b64.EncodeToString(auth)}
	payload := []byte(`{"title":"worker is crash-looping"}`)
	if err := c.Send(context.Background(), sub, payload, High, 3600); err != nil {
		t.Fatal(err)
	}
	if string(decrypt(t, ua, auth, body)) != string(payload) {
		t.Fatal("round trip")
	}
	if got.Header.Get("Urgency") != "high" || got.Header.Get("Content-Encoding") != "aes128gcm" {
		t.Fatalf("headers %v", got.Header)
	}

	// The JWT is signed by the VAPID key and names the push service's origin.
	authz := got.Header.Get("Authorization")
	tok := strings.TrimSuffix(strings.SplitN(strings.TrimPrefix(authz, "vapid t="), ", k=", 2)[0], ",")
	if !strings.HasSuffix(authz, ", k="+keys.Public) {
		t.Fatalf("auth %q", authz)
	}
	parts := strings.Split(tok, ".")
	claimsJSON, _ := b64.DecodeString(parts[1])
	var claims struct {
		Aud string
		Sub string
	}
	_ = json.Unmarshal(claimsJSON, &claims)
	if claims.Aud != srv.URL || claims.Sub != "https://example.com" {
		t.Fatalf("claims %s", claimsJSON)
	}
	sig, _ := b64.DecodeString(parts[2])
	pub, _ := b64.DecodeString(keys.Public)
	pk := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(pub[1:33]), Y: new(big.Int).SetBytes(pub[33:])}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pk, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("the JWT doesn't verify")
	}

	sub.Endpoint = srv.URL + "/push/gone"
	if err := c.Send(context.Background(), sub, payload, Normal, 60); err != ErrGone {
		t.Fatalf("gone: %v", err)
	}
}
