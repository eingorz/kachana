package push

import (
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
	"sync"
	"time"
)

const (
	recordSize = 4096
	// maxPlain is what fits into the 4096 bytes every push service accepts:
	// 86 bytes of header, 16 of tag and 1 delimiter.
	maxPlain = recordSize - 86 - 16 - 1
)

var b64 = base64.RawURLEncoding

// encrypt makes the body of one push message (RFC 8291, aes128gcm of RFC 8188).
func encrypt(plain, uaPublic, authSecret []byte) ([]byte, error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	return encryptWith(key, salt, plain, uaPublic, authSecret)
}

func encryptWith(key *ecdh.PrivateKey, salt, plain, uaPublic, authSecret []byte) ([]byte, error) {
	if len(plain) > maxPlain {
		return nil, errors.New("push message too long")
	}
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, err
	}
	secret, err := key.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := key.PublicKey().Bytes()
	gcm, nonce, err := contentKey(secret, authSecret, salt, uaPublic, asPublic)
	if err != nil {
		return nil, err
	}
	out := append([]byte{}, salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(out, byte(len(asPublic)))
	out = append(out, asPublic...)
	// 2 marks the last (here the only) record.
	record := append(append([]byte{}, plain...), 2)
	return gcm.Seal(out, nonce, record, nil), nil
}

// contentKey derives the cipher and nonce shared by both ends.
func contentKey(secret, authSecret, salt, uaPublic, asPublic []byte) (cipher.AEAD, []byte, error) {
	info := "WebPush: info\x00" + string(uaPublic) + string(asPublic)
	ikm, err := hkdf.Key(sha256.New, secret, authSecret, info, 32)
	if err != nil {
		return nil, nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	return gcm, nonce, err
}

const (
	tokenLife = 12 * time.Hour // RFC 8292 allows at most 24
	tokenKeep = 6 * time.Hour  // Apple dislikes tokens renewed too often
)

// vapid signs requests so push services know who sends them (RFC 8292).
type vapid struct {
	key     *ecdsa.PrivateKey
	public  string // base64url, also the applicationServerKey in the browser
	subject string // contact, "" to leave out

	mu     sync.Mutex
	tokens map[string]signed // by origin of the push service
}

type signed struct {
	header string
	at     time.Time
}

func newVAPIDKey() ([]byte, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return k.Bytes()
}

func newVAPID(private []byte, subject string) (*vapid, error) {
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), private)
	if err != nil {
		return nil, err
	}
	pub, err := k.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	return &vapid{key: k, public: b64.EncodeToString(pub), subject: subject, tokens: map[string]signed{}}, nil
}

// authorization returns the Authorization header for an origin.
func (v *vapid) authorization(origin string, now time.Time) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if t, ok := v.tokens[origin]; ok && now.Sub(t.at) < tokenKeep {
		return t.header, nil
	}
	claims := map[string]any{"aud": origin, "exp": now.Add(tokenLife).Unix()}
	if v.subject != "" {
		claims["sub"] = v.subject
	}
	body, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	token := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(body)
	sum := sha256.Sum256([]byte(token))
	r, s, err := ecdsa.Sign(rand.Reader, v.key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	header := "vapid t=" + token + "." + b64.EncodeToString(sig) + ", k=" + v.public
	if len(v.tokens) >= 100 {
		clear(v.tokens)
	}
	v.tokens[origin] = signed{header, now}
	return header, nil
}
