package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

func TestGoogleVerifier(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	listener := &googlePipeListener{connections: make(chan net.Conn), closed: make(chan struct{})}
	server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		json.NewEncoder(w).Encode(map[string]interface{}{"keys": []interface{}{map[string]string{"kty": "RSA", "alg": "RS256", "kid": "key", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
	})}}
	server.Start()
	defer server.Close()
	verifier := NewGoogleVerifier("other-client, client")
	verifier.JWKSURL = server.URL
	transport := &http.Transport{DialContext: listener.dial}
	defer transport.CloseIdleConnections()
	verifier.client.Transport = transport
	sign := func(claims jwt.MapClaims, kid string) string {
		t.Helper()
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		token.Header["kid"] = kid
		raw, err := token.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	base := func() jwt.MapClaims {
		return jwt.MapClaims{"iss": "https://accounts.google.com", "aud": "client", "sub": "123", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "email": "USER@Example.com", "email_verified": true, "given_name": "Ada", "family_name": "Lovelace"}
	}
	for _, test := range []struct {
		name, field string
		value       interface{}
	}{
		{"valid", "", nil}, {"wrong audience", "aud", "wrong"}, {"wrong issuer", "iss", "wrong"}, {"expired", "exp", time.Now().Add(-time.Minute).Unix()}, {"unverified", "email_verified", false}, {"future issued", "iat", time.Now().Add(time.Hour).Unix()}, {"missing email", "email", ""}, {"missing expiration", "exp", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			claims := base()
			if test.field != "" {
				claims[test.field] = test.value
			}
			result, err := verifier.Verify(context.Background(), sign(claims, "key"))
			if test.field == "" {
				if err != nil || result.Email != "user@example.com" || result.Sub != "123" {
					t.Fatalf("claims=%+v err=%v", result, err)
				}
			} else if err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
	if ttl := time.Until(verifier.expires); ttl < 59*time.Minute || ttl > time.Hour {
		t.Fatalf("unexpected cache lifetime %v", ttl)
	}
	if requests.Load() != 1 {
		t.Fatalf("cache fetched %d times", requests.Load())
	}
	if _, err := verifier.Verify(context.Background(), sign(base(), "unknown")); err == nil {
		t.Fatal("unknown key accepted")
	}
	if requests.Load() != 1 {
		t.Fatal("unknown key refreshed inside the cooldown")
	}
	verifier.fetched = time.Now().Add(-2 * time.Minute)
	if _, err := verifier.Verify(context.Background(), sign(base(), "unknown")); err == nil {
		t.Fatal("unknown key accepted")
	}
	if requests.Load() != 2 {
		t.Fatal("unknown key did not refresh once after the cooldown")
	}
	badAlgorithm := jwt.NewWithClaims(jwt.SigningMethodHS256, base())
	badAlgorithm.Header["kid"] = "key"
	raw, err := badAlgorithm.SignedString([]byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(context.Background(), raw); err == nil {
		t.Fatal("non-RS256 token accepted")
	}
	// A newly published key is found after the warm-cache miss refresh.
	verifier.mu.Lock()
	delete(verifier.keys, "key")
	verifier.fetched = time.Now().Add(-2 * time.Minute)
	verifier.mu.Unlock()
	if _, err := verifier.Verify(context.Background(), sign(base(), "key")); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 3 {
		t.Fatal("rotated key did not refresh")
	}
}

// A real httptest HTTP server over net.Pipe keeps verification tests offline,
// including in sandboxes that prohibit binding loopback ports.
type googlePipeListener struct {
	connections chan net.Conn
	closed      chan struct{}
	once        sync.Once
}

func (l *googlePipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.connections:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *googlePipeListener) Close() error { l.once.Do(func() { close(l.closed) }); return nil }
func (l *googlePipeListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 80}
}
func (l *googlePipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.connections <- server:
		return client, nil
	case <-l.closed:
		client.Close()
		server.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		client.Close()
		server.Close()
		return nil, ctx.Err()
	}
}
