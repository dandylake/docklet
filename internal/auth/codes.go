package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"math/big"
	"strings"
)

// codeAlphabet has no 0/O, 1/I/L, so codes read cleanly from logs and paper.
const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// newCode returns a code like K7QP-3MZD.
func newCode() string {
	var b strings.Builder
	for i := 0; i < 8; i++ {
		if i == 4 {
			b.WriteByte('-')
		}
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(codeAlphabet))))
		if err != nil {
			panic(err)
		}
		b.WriteByte(codeAlphabet[n.Int64()])
	}
	return b.String()
}

// normalizeCode upper-cases and strips spaces and dashes, so "k7qp 3mzd" matches "K7QP-3MZD".
func normalizeCode(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '-' || r == ' ' || r == '\t':
			return -1
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		}
		return r
	}, s)
}

func codesEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(normalizeCode(a)), []byte(normalizeCode(b))) == 1
}
