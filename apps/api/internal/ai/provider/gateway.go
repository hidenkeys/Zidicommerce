package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type GatewayChatProvider struct {
	apiKey  string
	baseURL string
	model   string
	client  *http.Client
}

func NewGatewayChatProvider(key, baseURL, model string) *GatewayChatProvider {
	return &GatewayChatProvider{apiKey: strings.TrimSpace(key), baseURL: strings.TrimRight(baseURL, "/"), model: model, client: &http.Client{Timeout: 45 * time.Second}}
}
func (p *GatewayChatProvider) Name() string  { return "vercel_gateway" }
func (p *GatewayChatProvider) Model() string { return p.model }
func (p *GatewayChatProvider) Complete(ctx context.Context, request ChatRequest) (ChatResponse, error) {
	if p.apiKey == "" {
		return ChatResponse{}, fmt.Errorf("AI_GATEWAY_API_KEY is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	// Normalize OpenAI tool arguments here, preserving object arguments for Ollama callers.
	messages := make([]map[string]any, 0, len(request.Messages))
	for _, message := range request.Messages {
		raw, err := json.Marshal(message)
		if err != nil {
			return ChatResponse{}, err
		}
		var wire map[string]any
		if err := json.Unmarshal(raw, &wire); err != nil {
			return ChatResponse{}, err
		}
		if calls, ok := wire["tool_calls"].([]any); ok {
			for _, value := range calls {
				call, ok := value.(map[string]any)
				if !ok {
					continue
				}
				function, ok := call["function"].(map[string]any)
				if !ok {
					continue
				}
				args := function["arguments"]
				if args == nil {
					args = map[string]any{}
				}
				data, err := json.Marshal(args)
				if err != nil {
					return ChatResponse{}, err
				}
				function["arguments"] = string(data)
			}
		}
		messages = append(messages, wire)
	}
	payload := map[string]any{"model": p.model, "messages": messages}
	if len(request.Tools) > 0 {
		payload["tools"] = request.Tools
	}
	if request.ResponseFormat != nil {
		payload["response_format"] = request.ResponseFormat
	}
	if request.MaxTokens > 0 {
		payload["max_tokens"] = request.MaxTokens
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ChatResponse{}, err
	}
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(body))
		if err != nil {
			return ChatResponse{}, fmt.Errorf("invalid gateway endpoint")
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+p.apiKey)
		response, err := p.client.Do(req)
		if err != nil {
			return ChatResponse{}, fmt.Errorf("AI gateway is unavailable")
		}
		if response.StatusCode >= 200 && response.StatusCode < 300 {
			var result struct {
				Usage   Usage `json:"usage"`
				Choices []struct {
					Message Message `json:"message"`
				} `json:"choices"`
			}
			err = json.NewDecoder(io.LimitReader(response.Body, 1024*1024)).Decode(&result)
			response.Body.Close()
			if err != nil || len(result.Choices) == 0 {
				return ChatResponse{}, fmt.Errorf("AI gateway returned an invalid response")
			}
			return ChatResponse{Message: result.Choices[0].Message, Usage: result.Usage}, nil
		}
		response.Body.Close()
		if attempt == 2 || (response.StatusCode != 429 && response.StatusCode < 500) {
			return ChatResponse{}, fmt.Errorf("AI gateway request failed with status %d", response.StatusCode)
		}
		timer := time.NewTimer(time.Duration(attempt+1) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ChatResponse{}, fmt.Errorf("AI gateway request timed out")
		case <-timer.C:
		}
	}
	return ChatResponse{}, fmt.Errorf("AI gateway is unavailable")
}
