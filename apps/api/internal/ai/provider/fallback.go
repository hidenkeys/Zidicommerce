package provider

import (
	"context"
	"errors"
)

// FallbackChatProvider sends a request to Fallback when Primary is rate limited
// or unavailable (HTTP 429 or 5xx). Client errors are returned unchanged.
type FallbackChatProvider struct {
	Primary  ChatProvider
	Fallback ChatProvider
}

func (f *FallbackChatProvider) Name() string  { return f.Primary.Name() }
func (f *FallbackChatProvider) Model() string { return f.Primary.Model() }

func (f *FallbackChatProvider) Complete(ctx context.Context, request ChatRequest) (ChatResponse, error) {
	response, err := f.Primary.Complete(ctx, request)
	var statusErr *StatusError
	if err == nil || f.Fallback == nil || !errors.As(err, &statusErr) || (statusErr.Status != 429 && statusErr.Status < 500) {
		return response, err
	}
	return f.Fallback.Complete(ctx, request)
}
