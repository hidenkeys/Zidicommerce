package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

// GatewayEmbeddingProvider uses the same gateway credentials as chat, but never
// includes upstream response bodies or credentials in persisted errors.
type GatewayEmbeddingProvider struct {
	baseURL, apiKey, model string
	dimensions             int
	client                 *http.Client
}

func NewGatewayEmbeddingProvider(baseURL, apiKey, model string, dimensions int) *GatewayEmbeddingProvider {
	return &GatewayEmbeddingProvider{strings.TrimRight(baseURL, "/"), apiKey, model, dimensions, &http.Client{Timeout: 4 * time.Second}}
}
func (p *GatewayEmbeddingProvider) Name() string  { return "gateway" }
func (p *GatewayEmbeddingProvider) Model() string { return p.model }
func (p *GatewayEmbeddingProvider) Embed(ctx context.Context, input string) ([]float32, error) {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	if p.apiKey == "" || p.model == "" || p.dimensions <= 0 {
		return nil, errors.New("embedding gateway configuration is incomplete")
	}
	body, err := json.Marshal(map[string]any{"model": p.model, "input": input, "dimensions": p.dimensions, "encoding_format": "float"})
	if err != nil {
		return nil, errors.New("invalid embedding request")
	}
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/embeddings", bytes.NewReader(body))
		if err != nil {
			return nil, errors.New("invalid embedding gateway URL")
		}
		req.Header.Set("Authorization", "Bearer "+p.apiKey)
		req.Header.Set("Content-Type", "application/json")
		res, err := p.client.Do(req)
		if err == nil {
			if res.StatusCode == http.StatusOK {
				var payload struct {
					Data []struct {
						Embedding []float32 `json:"embedding"`
					} `json:"data"`
				}
				err = json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&payload)
				res.Body.Close()
				if err != nil || len(payload.Data) != 1 || len(payload.Data[0].Embedding) != p.dimensions {
					return nil, errors.New("invalid embedding gateway response")
				}
				vector := payload.Data[0].Embedding
				nonzero := false
				for _, v := range vector {
					if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
						return nil, errors.New("invalid embedding vector")
					}
					nonzero = nonzero || v != 0
				}
				if !nonzero {
					return nil, errors.New("empty embedding vector")
				}
				return vector, nil
			}
			status := res.StatusCode
			res.Body.Close()
			if status != 429 && status < 500 {
				return nil, fmt.Errorf("embedding gateway HTTP %d", status)
			}
		}
		if attempt == 0 {
			select {
			case <-ctx.Done():
				return nil, errors.New("embedding gateway request timed out or canceled")
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	return nil, errors.New("embedding gateway unavailable")
}
