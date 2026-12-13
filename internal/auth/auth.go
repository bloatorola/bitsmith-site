package auth

import (
	"crypto/sha256"
	"crypto/subtle"

	"golang.org/x/crypto/bcrypt"
)

// Guard checks the admin password. The password is pre-hashed so the
// full value matters (bcrypt alone only uses the first 72 bytes) and the
// plaintext is not kept after New returns.
type Guard struct {
	hash []byte
	fp   string
}

func New(password string, cost int) (*Guard, error) {
	if cost == 0 {
		cost = 12
	}
	sum := sha256.Sum256([]byte(password))
	hash, err := bcrypt.GenerateFromPassword(sum[:], cost)
	if err != nil {
		return nil, err
	}
	fpSum := sha256.Sum256(hash)
	return &Guard{hash: hash, fp: fmtHex(fpSum[:8])}, nil
}

func (g *Guard) Match(password string) bool {
	sum := sha256.Sum256([]byte(password))
	return bcrypt.CompareHashAndPassword(g.hash, sum[:]) == nil
}

// Fingerprint changes when the password changes, so old sessions stop working.
func (g *Guard) Fingerprint() string {
	return g.fp
}

func csrfEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Equal compares two secrets without leaking which one matched first.
func Equal(a, b string) bool {
	return csrfEqual(a, b)
}

func fmtHex(b []byte) string {
	const hexdigits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, c := range b {
		out[i*2] = hexdigits[c>>4]
		out[i*2+1] = hexdigits[c&0x0f]
	}
	return string(out)
}
