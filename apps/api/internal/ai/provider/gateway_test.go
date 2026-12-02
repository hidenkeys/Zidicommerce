package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestGatewayAuthenticationAndSafeErrors(t *testing.T) {
	calls := 0
	p := NewGatewayChatProvider("fixture-key", "https://unused.invalid", "test-model")
	p.client = &http.Client{Transport: captureTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Authorization") != "Bearer fixture-key" || r.URL.Path != "/chat/completions" {
			t.Error("invalid gateway request")
		}
		code, body := 200, `{"choices":[{"message":{"role":"assistant","content":"Grounded answer"}}]}`
		if calls > 1 {
			code = 401
			body = `{"error":"fixture-key private provider diagnostics"}`
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}

	result, err := p.Complete(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "Question"}}})
	if err != nil || result.Message.Content != "Grounded answer" || p.Name() != "vercel_gateway" {
		t.Fatalf("unexpected response %v %v", result, err)
	}
	_, err = p.Complete(context.Background(), ChatRequest{})
	if err == nil || strings.Contains(err.Error(), "fixture-key") || strings.Contains(err.Error(), "private") || calls != 2 {
		t.Fatalf("unsafe error or unexpected retry: %v calls=%d", err, calls)
	}
}

// captureTransport verifies gateway wire format entirely in process.
type captureTransport func(*http.Request) (*http.Response, error)

func (f captureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestGatewayMultimodalSchemaToolsAndUsage(t *testing.T) {
	p := NewGatewayChatProvider("fixture-key", "https://unused.invalid/v1", "test-model")
	p.client = &http.Client{Transport: captureTransport(func(r *http.Request) (*http.Response, error) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body["response_format"]), "json_schema") || !strings.Contains(string(body["tools"]), "list_stores") {
			t.Fatal("missing schema/tools")
		}
		var messages []struct {
			Content json.RawMessage `json:"content"`
		}
		json.Unmarshal(body["messages"], &messages)
		var parts []ContentPart
		if err := json.Unmarshal(messages[1].Content, &parts); err != nil {
			t.Fatal(err)
		}
		if string(messages[0].Content) != `"existing caller"` || len(parts) != 3 || parts[1].ImageURL.URL != "data:image/png;base64,YQ==" || parts[2].File.MediaType != "application/pdf" {
			t.Fatal("invalid multimodal wire format")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"list_stores","arguments":"{}"}}]}}],"usage":{"prompt_tokens":100,"completion_tokens":20,"cost":0.005}}`))}, nil
	})}
	response, err := p.Complete(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "existing caller"}, {Role: "user", Parts: []ContentPart{{Type: "text", Text: "extract"}, {Type: "image_url", ImageURL: &ImageURL{URL: "data:image/png;base64,YQ=="}}, {Type: "file", File: &FileContent{Data: "YQ==", MediaType: "application/pdf", Filename: "menu.pdf"}}}}}, Tools: []Tool{{Type: "function", Function: ToolFunction{Name: "list_stores"}}}, ResponseFormat: map[string]any{"type": "json_schema"}, MaxTokens: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if response.Usage.InputTokens != 100 || response.Usage.CostUSD != 0.005 || response.Message.ToolCalls[0].Function.Name != "list_stores" {
		t.Fatal("invalid response")
	}
}

func TestUsageBillingAndToolCompatibility(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		known bool
		cost  float64
	}{{`{"cost":"0.02"}`, true, 0.02}, {`{"cost":0}`, true, 0}, {`{}`, false, 0}, {`{"cost":null}`, false, 0}, {`{"cost":"NaN"}`, false, 0}, {`{"cost":-1}`, false, 0}} {
		var usage Usage
		if err := json.Unmarshal([]byte(tc.raw), &usage); err != nil {
			t.Fatal(err)
		}
		if usage.CostKnown != tc.known || usage.CostUSD != tc.cost {
			t.Fatalf("incorrect billing parse for %s", tc.raw)
		}
	}
	raw, err := json.Marshal(Message{Role: "assistant", ToolCalls: []ToolCall{{Function: ToolCallFunction{Name: "existing", Arguments: map[string]any{"id": 1}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"arguments":{"id":1}`) {
		t.Fatal("existing object tool arguments changed")
	}
	for _, arg := range []string{`null`, `{}`, `"{}"`} {
		var f ToolCallFunction
		if err := json.Unmarshal([]byte(`{"name":"read","arguments":`+arg+`}`), &f); err != nil {
			t.Fatal(err)
		}
	}
}
