package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGatewayEmbeddingProvider(t *testing.T) {
	for _, tc := range []struct {
		name, body    string
		status, calls int
		ok            bool
	}{
		{"valid", `{"data":[{"embedding":[0.5,1,0]}]}`, 200, 1, true},
		{"dimensions", `{"data":[{"embedding":[1]}]}`, 200, 1, false},
		{"empty", `{"data":[]}`, 200, 1, false},
		{"malformed", `bad json`, 200, 1, false},
		{"auth", "private upstream detail", 401, 1, false},
		{"retry", "private upstream detail", 503, 2, false},
		{"rate_limit", "private upstream detail", 429, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "POST" || r.URL.Path != "/v1/embeddings" || r.Header.Get("Authorization") != "Bearer test-key" {
					t.Error("invalid gateway request")
				}
				var body struct {
					Model, Input string
					Dimensions   int
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "openai/text-embedding-3-small" || body.Input != "merchant facts" || body.Dimensions != 3 {
					t.Error("invalid request body")
				}
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			})
			// A recorder transport keeps httptest request/response coverage usable in
			// sandboxes which disallow listening sockets.
			p := NewGatewayEmbeddingProvider("http://gateway.test/v1/", "test-key", "openai/text-embedding-3-small", 3)
			p.client = &http.Client{Transport: embeddingTestTransport{handler}}
			vector, err := p.Embed(context.Background(), "merchant facts")
			if (err == nil) != tc.ok || calls != tc.calls {
				t.Fatalf("vector=%v err=%v calls=%d", vector, err, calls)
			}
			if err != nil && (strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "test-key")) {
				t.Fatal("unsafe error")
			}
		})
	}
}

type embeddingTestTransport struct{ handler http.Handler }

func (t embeddingTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	t.handler.ServeHTTP(w, r)
	return w.Result(), nil
}
