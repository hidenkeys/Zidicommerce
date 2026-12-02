package provider

import (
	"context"
	"testing"
)

type stubProvider struct {
	err   error
	calls int
}

func (s *stubProvider) Name() string  { return "stub" }
func (s *stubProvider) Model() string { return "stub" }
func (s *stubProvider) Complete(context.Context, ChatRequest) (ChatResponse, error) {
	s.calls++
	return ChatResponse{Message: Message{Content: "ok"}}, s.err
}

func TestFallbackOnlyOnRateLimitOrServerError(t *testing.T) {
	for status, wantFallback := range map[int]bool{429: true, 503: true, 400: false, 403: false} {
		primary, fallback := &stubProvider{err: &StatusError{Status: status}}, &stubProvider{}
		_, err := (&FallbackChatProvider{Primary: primary, Fallback: fallback}).Complete(context.Background(), ChatRequest{})
		if (fallback.calls == 1) != wantFallback || (wantFallback && err != nil) {
			t.Fatalf("status %d: fallback calls %d err %v", status, fallback.calls, err)
		}
	}
}
