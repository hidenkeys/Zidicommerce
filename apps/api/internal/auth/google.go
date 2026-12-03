package auth

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

type GoogleClaims struct {
	jwt.RegisteredClaims
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	GivenName     string `json:"given_name"`
	FamilyName    string `json:"family_name"`
	Name          string `json:"name"`
	Sub           string `json:"-"`
}

type GoogleTokenVerifier interface {
	Verify(context.Context, string) (GoogleClaims, error)
}

type GoogleVerifier struct {
	audiences []string
	JWKSURL   string
	client    *http.Client
	mu        sync.Mutex
	keys      map[string]*rsa.PublicKey
	expires   time.Time
	fetched   time.Time
}

func GoogleClientIDs(raw string) []string {
	var ids []string
	for _, id := range strings.Split(raw, ",") {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func NewGoogleVerifier(clientIDs string) *GoogleVerifier {
	return &GoogleVerifier{audiences: GoogleClientIDs(clientIDs), JWKSURL: "https://www.googleapis.com/oauth2/v3/certs", client: &http.Client{Timeout: 10 * time.Second}}
}

func (v *GoogleVerifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	// A cold/expired cache already fetches once; a warm cache miss triggers one refresh.
	if time.Now().Before(v.expires) {
		if key := v.keys[kid]; key != nil {
			return key, nil
		}
		// Unknown key IDs must not force a JWKS download on every request.
		if time.Since(v.fetched) < time.Minute {
			return nil, errors.New("unknown Google signing key")
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.JWKSURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("JWKS status %d", resp.StatusCode)
	}
	var document struct {
		Keys []struct{ Kty, Kid, Alg, Use, N, E string } `json:"keys"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 1<<20)).Decode(&document); err != nil {
		return nil, err
	}
	keys := make(map[string]*rsa.PublicKey)
	for _, k := range document.Keys {
		if k.Kty != "RSA" || (k.Alg != "" && k.Alg != "RS256") || (k.Use != "" && k.Use != "sig") {
			continue
		}
		n, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			continue
		}
		e, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		exponent := new(big.Int).SetBytes(e).Int64()
		if len(n) < 256 || exponent < 3 || exponent%2 == 0 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(exponent)}
	}
	ttl := time.Hour
	for _, part := range strings.Split(resp.Header.Get("Cache-Control"), ",") {
		pair := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(pair) == 2 && strings.EqualFold(pair[0], "max-age") {
			if seconds, err := strconv.ParseInt(strings.Trim(pair[1], "\""), 10, 32); err == nil && seconds >= 0 {
				ttl = time.Duration(seconds) * time.Second
			}
		}
	}
	v.keys, v.expires, v.fetched = keys, time.Now().Add(ttl), time.Now()
	if key := keys[kid]; key != nil {
		return key, nil
	}
	return nil, errors.New("unknown Google signing key")
}

func (v *GoogleVerifier) Verify(ctx context.Context, credential string) (GoogleClaims, error) {
	var claims GoogleClaims
	token, err := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithoutClaimsValidation()).ParseWithClaims(credential, &claims, func(token *jwt.Token) (interface{}, error) {
		if token.Method != jwt.SigningMethodRS256 {
			return nil, errors.New("invalid algorithm")
		}
		kid, ok := token.Header["kid"].(string)
		if !ok || kid == "" {
			return nil, errors.New("missing key ID")
		}
		return v.key(ctx, kid)
	})
	if err != nil || token == nil || !token.Valid {
		return GoogleClaims{}, errors.New("invalid Google token")
	}
	now, leeway := time.Now(), 30*time.Second
	audienceOK := false
	for _, audience := range v.audiences {
		if claims.VerifyAudience(audience, true) {
			audienceOK = true
			break
		}
	}
	if !audienceOK || (claims.Issuer != "accounts.google.com" && claims.Issuer != "https://accounts.google.com") || claims.ExpiresAt == nil || !now.Before(claims.ExpiresAt.Add(leeway)) || claims.IssuedAt == nil || claims.IssuedAt.After(now.Add(leeway)) || !claims.ExpiresAt.After(claims.IssuedAt.Time) || (claims.NotBefore != nil && claims.NotBefore.After(now.Add(leeway))) || !claims.EmailVerified || strings.TrimSpace(claims.Email) == "" || claims.Subject == "" {
		return GoogleClaims{}, errors.New("invalid Google claims")
	}
	claims.Email = strings.ToLower(strings.TrimSpace(claims.Email))
	claims.Sub = claims.Subject
	return claims, nil
}
