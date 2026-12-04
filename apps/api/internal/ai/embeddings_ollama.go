package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// QueryEmbedder is implemented by providers whose model needs a different
// input form for search queries than for stored documents.
type QueryEmbedder interface {
	EmbedQuery(ctx context.Context, input string) ([]float32, error)
}

// BatchEmbedder is implemented by providers that can embed several documents
// in one request. Vectors are returned in input order.
type BatchEmbedder interface {
	EmbedBatch(ctx context.Context, inputs []string) ([][]float32, error)
}

// nomic-embed-text is trained with task prefixes; without them query/document
// similarity is noticeably worse.
const (
	nomicDocumentPrefix = "search_document: "
	nomicQueryPrefix    = "search_query: "
)

// Ollama's default context for nomic-embed-text is 2048 tokens. Chunks are
// capped at 1,200 characters, so this only trims unusually long manual entries.
const ollamaMaxEmbedInputRunes = 6000

type OllamaEmbeddingProvider struct {
	baseURL    string
	model      string
	dimensions int
	client     *http.Client
	usePrefix  bool
}

func NewOllamaEmbeddingProvider(baseURL, model string, dimensions int) *OllamaEmbeddingProvider {
	model = strings.TrimSpace(model)
	if model == "" {
		model = "nomic-embed-text"
	}
	return &OllamaEmbeddingProvider{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		model:      model,
		dimensions: dimensions,
		client:     &http.Client{Timeout: 30 * time.Second},
		usePrefix:  strings.HasPrefix(strings.ToLower(model), "nomic-embed"),
	}
}

func (p *OllamaEmbeddingProvider) Name() string  { return "ollama" }
func (p *OllamaEmbeddingProvider) Model() string { return p.model }

func (p *OllamaEmbeddingProvider) Embed(ctx context.Context, input string) ([]float32, error) {
	vectors, err := p.embed(ctx, []string{p.prefixed(nomicDocumentPrefix, input)})
	if err != nil {
		return nil, err
	}
	return vectors[0], nil
}

func (p *OllamaEmbeddingProvider) EmbedQuery(ctx context.Context, input string) ([]float32, error) {
	vectors, err := p.embed(ctx, []string{p.prefixed(nomicQueryPrefix, input)})
	if err != nil {
		return nil, err
	}
	return vectors[0], nil
}

func (p *OllamaEmbeddingProvider) EmbedBatch(ctx context.Context, inputs []string) ([][]float32, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	prepared := make([]string, len(inputs))
	for i, input := range inputs {
		prepared[i] = p.prefixed(nomicDocumentPrefix, input)
	}
	return p.embed(ctx, prepared)
}

// Ping checks that the model answers, for the startup log.
func (p *OllamaEmbeddingProvider) Ping(ctx context.Context) error {
	_, err := p.EmbedQuery(ctx, "ping")
	return err
}

func (p *OllamaEmbeddingProvider) prefixed(prefix, input string) string {
	input = strings.TrimSpace(input)
	if runes := []rune(input); len(runes) > ollamaMaxEmbedInputRunes {
		input = string(runes[:ollamaMaxEmbedInputRunes])
	}
	if !p.usePrefix {
		return input
	}
	return prefix + input
}

type ollamaEmbedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type ollamaEmbedResponse struct {
	Embeddings [][]float32 `json:"embeddings"`
	Error      string      `json:"error"`
}

func (p *OllamaEmbeddingProvider) embed(ctx context.Context, inputs []string) ([][]float32, error) {
	if p.baseURL == "" {
		return nil, errors.New("ollama embedding base URL is not configured")
	}
	body, err := json.Marshal(ollamaEmbedRequest{Model: p.model, Input: inputs})
	if err != nil {
		return nil, err
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		vectors, retryable, err := p.post(ctx, body)
		if err == nil {
			return p.checkVectors(vectors, len(inputs))
		}
		lastErr = err
		if !retryable || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return nil, lastErr
}

func (p *OllamaEmbeddingProvider) post(ctx context.Context, body []byte) ([][]float32, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/api/embed", bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, true, fmt.Errorf("ollama embed request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, true, fmt.Errorf("ollama embed response could not be read: %w", err)
	}
	var decoded ollamaEmbedResponse
	_ = json.Unmarshal(raw, &decoded)
	if resp.StatusCode >= 500 {
		return nil, true, fmt.Errorf("ollama embed returned %d: %s", resp.StatusCode, firstNonEmpty(decoded.Error, truncateForError(string(raw))))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("ollama embed returned %d: %s", resp.StatusCode, firstNonEmpty(decoded.Error, truncateForError(string(raw))))
	}
	return decoded.Embeddings, false, nil
}

func (p *OllamaEmbeddingProvider) checkVectors(vectors [][]float32, expected int) ([][]float32, error) {
	if len(vectors) != expected {
		return nil, fmt.Errorf("ollama returned %d embeddings for %d inputs", len(vectors), expected)
	}
	for _, vector := range vectors {
		if len(vector) == 0 {
			return nil, errors.New("ollama returned an empty embedding")
		}
		if p.dimensions > 0 && len(vector) != p.dimensions {
			return nil, ErrEmbeddingDimensionMismatch{Got: len(vector), Want: p.dimensions}
		}
	}
	return vectors, nil
}

// ErrEmbeddingDimensionMismatch means the model and AI_EMBEDDING_DIMENSIONS
// disagree. Retrying cannot fix it, so jobs treat it as permanent.
type ErrEmbeddingDimensionMismatch struct {
	Got  int
	Want int
}

func (e ErrEmbeddingDimensionMismatch) Error() string {
	return fmt.Sprintf("embedding has %d dimensions but AI_EMBEDDING_DIMENSIONS is %d", e.Got, e.Want)
}

func truncateForError(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 200 {
		return value[:200]
	}
	return value
}
