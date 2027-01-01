// Package auth holds password hashing, random tokens and the attempt limiter.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	argonTime    = 2
	argonMemory  = 32 * 1024 // KiB
	argonThreads = 1
	argonKeyLen  = 32
)

// Hashing is deliberately expensive; only a few may run at once so a burst of
// logins cannot exhaust the memory of a small server.
var hashSlots = make(chan struct{}, 3)

func derive(password string, salt []byte, t, m uint32, p uint8, n uint32) []byte {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return argon2.IDKey([]byte(password), salt, t, m, p, n)
}

// HashPassword returns an argon2id hash in the PHC string format.
func HashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	key := derive(password, salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version,
		argonMemory, argonTime, argonThreads, b.EncodeToString(salt), b.EncodeToString(key))
}

// dummyHash is verified when there is no real hash, so that a login takes the
// same time whether or not the account exists.
var dummyHash = sync.OnceValue(func() string { return HashPassword("dummy") })

// CheckPassword verifies password against hash. An empty hash never matches.
func CheckPassword(hash, password string) bool {
	real := hash != ""
	if !real {
		hash = dummyHash()
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got := derive(password, salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1 && real
}

// Token returns a random URL-safe token with 192 bits of entropy.
func Token() string {
	b := make([]byte, 24)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// HashToken is what gets stored for tokens that work like a password.
func HashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// Limiter counts failed attempts per key in a fixed window.
type Limiter struct {
	mu     sync.Mutex
	window time.Duration
	now    func() time.Time
	hits   map[string]*bucket
	swept  time.Time
}

type bucket struct {
	n     int
	reset time.Time
}

func NewLimiter(window time.Duration, now func() time.Time) *Limiter {
	return &Limiter{window: window, now: now, hits: map[string]*bucket{}}
}

// Take records one attempt and reports whether it is still within max. It is
// counted up front, so parallel requests cannot slip past the limit.
func (l *Limiter) Take(key string, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.hits) > 10000 && now.Sub(l.swept) >= time.Minute {
		l.swept = now
		for k, b := range l.hits {
			if now.After(b.reset) {
				delete(l.hits, k)
			}
		}
	}
	b := l.hits[key]
	if b == nil || now.After(b.reset) {
		b = &bucket{reset: now.Add(l.window)}
		l.hits[key] = b
	}
	b.n++
	return b.n <= max
}

// Release takes back one attempt that turned out fine.
func (l *Limiter) Release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b := l.hits[key]; b != nil && b.n > 0 {
		b.n--
	}
}
