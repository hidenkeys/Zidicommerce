package provider

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
)

type ChatProvider interface {
	Name() string
	Model() string
	Complete(ctx context.Context, req ChatRequest) (ChatResponse, error)
}

type ChatRequest struct {
	Messages       []Message      `json:"messages"`
	Tools          []Tool         `json:"tools,omitempty"`
	ResponseFormat map[string]any `json:"response_format,omitempty"`
	MaxTokens      int            `json:"max_tokens,omitempty"`
}

type ChatResponse struct {
	Message Message `json:"message"`
	Usage   Usage   `json:"usage"`
}

type Message struct {
	Parts      []ContentPart `json:"-"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	Role       string        `json:"role"`
	Content    string        `json:"content,omitempty"`
	ToolName   string        `json:"tool_name,omitempty"`
	ToolCalls  []ToolCall    `json:"tool_calls,omitempty"`
}

type ToolCall struct {
	ID       string           `json:"id,omitempty"`
	Type     string           `json:"type,omitempty"`
	Function ToolCallFunction `json:"function"`
}

type ToolCallFunction struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

type Tool struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

type ToolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// Content remains a string for existing callers. Parts override it on the wire.
type ContentPart struct {
	Type     string       `json:"type"`
	Text     string       `json:"text,omitempty"`
	ImageURL *ImageURL    `json:"image_url,omitempty"`
	File     *FileContent `json:"file,omitempty"`
}
type ImageURL struct {
	URL string `json:"url"`
}
type FileContent struct {
	Data      string `json:"data"`
	MediaType string `json:"media_type"`
	Filename  string `json:"filename"`
}
type Usage struct {
	InputTokens  int     `json:"prompt_tokens"`
	OutputTokens int     `json:"completion_tokens"`
	CostUSD      float64 `json:"cost"`
	CostKnown    bool    `json:"-"`
}

func (m Message) MarshalJSON() ([]byte, error) {
	type alias Message
	if len(m.Parts) == 0 {
		return json.Marshal(alias(m))
	}
	return json.Marshal(struct {
		alias
		Content []ContentPart `json:"content"`
	}{alias(m), m.Parts})
}

// OpenAI tool arguments are JSON strings; accept the object form used internally too.
func (f *ToolCallFunction) UnmarshalJSON(b []byte) error {
	var wire struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(b, &wire); err != nil {
		return err
	}
	f.Name = wire.Name
	if len(wire.Arguments) == 0 || string(wire.Arguments) == "null" {
		return nil
	}
	var str string
	if json.Unmarshal(wire.Arguments, &str) == nil {
		return json.Unmarshal([]byte(str), &f.Arguments)
	}
	return json.Unmarshal(wire.Arguments, &f.Arguments)
}

// Some gateways encode USD cost as a string; distinguish free calls from missing billing.
func (u *Usage) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Input  int             `json:"prompt_tokens"`
		Output int             `json:"completion_tokens"`
		Cost   json.RawMessage `json:"cost"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	u.InputTokens = wire.Input
	u.OutputTokens = wire.Output
	u.CostKnown = false
	u.CostUSD = 0
	if len(wire.Cost) == 0 || string(wire.Cost) == "null" {
		return nil
	}
	var amount float64
	if err := json.Unmarshal(wire.Cost, &amount); err != nil {
		var str string
		if json.Unmarshal(wire.Cost, &str) != nil {
			return nil
		}
		amount, err = strconv.ParseFloat(str, 64)
		if err != nil {
			return nil
		}
	}
	if amount >= 0 && !math.IsNaN(amount) && !math.IsInf(amount, 0) {
		u.CostUSD = amount
		u.CostKnown = true
	}
	return nil
}
