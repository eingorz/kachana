package push

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"
)

func unb64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := b64.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// RFC 8291, section 5 and appendix A.
func TestRFC8291Vector(t *testing.T) {
	const (
		plain     = "When I grow up, I want to be a watermelon"
		asPrivate = "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"
		uaPublic  = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
		uaPrivate = "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"
		salt      = "DGv6ra1nlYgDCS1FRnbzlw"
		auth      = "BTBZMqHH6r4Tts7J_aSIgg"
		want      = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	)
	key, err := ecdh.P256().NewPrivateKey(unb64(t, asPrivate))
	if err != nil {
		t.Fatal(err)
	}
	got, err := encryptWith(key, unb64(t, salt), []byte(plain), unb64(t, uaPublic), unb64(t, auth))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 145-1 && len(got) != 145 {
		t.Errorf("length %d", len(got))
	}
	if b64.EncodeToString(got) != want {
		t.Errorf("got  %s\nwant %s", b64.EncodeToString(got), want)
	}

	// The browser side used by the other tests reads the vector too.
	ua, err := ecdh.P256().NewPrivateKey(unb64(t, uaPrivate))
	if err != nil {
		t.Fatal(err)
	}
	back, err := decrypt(ua, unb64(t, auth), unb64(t, want))
	if err != nil || string(back) != plain {
		t.Errorf("decrypt: %q, %v", back, err)
	}
}

// decrypt is what a browser does with a message.
func decrypt(ua *ecdh.PrivateKey, auth, body []byte) ([]byte, error) {
	if len(body) < 86 || body[20] != 65 || binary.BigEndian.Uint32(body[16:]) != recordSize || len(body) > recordSize {
		return nil, errors.New("bad header")
	}
	as, err := ecdh.P256().NewPublicKey(body[21:86])
	if err != nil {
		return nil, err
	}
	secret, err := ua.ECDH(as)
	if err != nil {
		return nil, err
	}
	gcm, nonce, err := contentKey(secret, auth, body[:16], ua.PublicKey().Bytes(), body[21:86])
	if err != nil {
		return nil, err
	}
	rec, err := gcm.Open(nil, nonce, body[86:], nil)
	if err != nil {
		return nil, err
	}
	rec = bytes.TrimRight(rec, "\x00")
	if len(rec) == 0 || rec[len(rec)-1] != 2 {
		return nil, errors.New("bad delimiter")
	}
	return rec[:len(rec)-1], nil
}

func TestEncryptLimitsAndFreshness(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	full, err := encrypt(make([]byte, maxPlain), ua.PublicKey().Bytes(), auth)
	if err != nil || len(full) != 4096 {
		t.Errorf("largest message: %d bytes, %v", len(full), err)
	}
	if _, err := encrypt(make([]byte, maxPlain+1), ua.PublicKey().Bytes(), auth); err == nil {
		t.Error("too long message accepted")
	}
	a, _ := encrypt([]byte("x"), ua.PublicKey().Bytes(), auth)
	b, _ := encrypt([]byte("x"), ua.PublicKey().Bytes(), auth)
	if bytes.Equal(a[:16], b[:16]) || bytes.Equal(a[21:86], b[21:86]) {
		t.Error("salt or key reused")
	}
}

// checkVAPID verifies the header as a push service would.
func checkVAPID(t *testing.T, header, origin, public string, now time.Time) map[string]any {
	t.Helper()
	rest, ok := strings.CutPrefix(header, "vapid t=")
	token, k, ok2 := strings.Cut(rest, ", k=")
	parts := strings.Split(token, ".")
	if !ok || !ok2 || len(parts) != 3 || k != public {
		t.Fatalf("header %q", header)
	}
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), unb64(t, k))
	if err != nil {
		t.Fatal(err)
	}
	sig := unb64(t, parts[2])
	if len(sig) != 64 {
		t.Fatalf("signature has %d bytes", len(sig))
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(key, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Error("bad signature")
	}
	var claims map[string]any
	if err := json.Unmarshal(unb64(t, parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	if claims["aud"] != origin {
		t.Errorf("aud = %v, want %s", claims["aud"], origin)
	}
	left := time.Unix(int64(claims["exp"].(float64)), 0).Sub(now)
	if left <= 0 || left > 24*time.Hour {
		t.Errorf("token valid for %s", left)
	}
	return claims
}

func TestVAPID(t *testing.T) {
	raw, err := newVAPIDKey()
	if err != nil {
		t.Fatal(err)
	}
	v, err := newVAPID(raw, "https://duck.example")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	h, err := v.authorization("https://push.example", now)
	if err != nil {
		t.Fatal(err)
	}
	if c := checkVAPID(t, h, "https://push.example", v.public, now); c["sub"] != "https://duck.example" {
		t.Errorf("sub = %v", c["sub"])
	}
	if again, _ := v.authorization("https://push.example", now.Add(time.Hour)); again != h {
		t.Error("token not reused")
	}
	later := now.Add(tokenKeep)
	renewed, _ := v.authorization("https://push.example", later)
	if renewed == h {
		t.Error("token not renewed")
	}
	other, _ := v.authorization("https://other.example", now)
	checkVAPID(t, other, "https://other.example", v.public, now)
}
