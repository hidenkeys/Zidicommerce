package assistant

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/ai/provider"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
)

func TestAttachmentOnlyAndBlankHistory(t *testing.T) {
	s, a := fixture(t)
	s.options.Mock = false
	session := sessionFor(t, s, a)
	blank := Message{ID: uuid.New(), OrganizationID: a.OrganizationID, SessionID: session.ID, Role: "user", Content: "  ", Attachments: json.RawMessage("[]"), Actions: json.RawMessage("[]"), CreatedAt: s.now().Add(-time.Hour)}
	if err := s.db.Create(&blank).Error; err != nil {
		t.Fatal(err)
	}
	extract := &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{Content: string(encoded(MockDraft("NGN")))}, Usage: provider.Usage{CostKnown: true}}}}
	s.extractor = extract
	turn, err := s.Chat(context.Background(), a, session.ID, MessageInput{Attachments: []Attachment{{Name: "menu.csv", Data: base64.StdEncoding.EncodeToString([]byte("name,price\nRice,2500\n"))}}})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Messages[0].Content != "Import the attached file(s) into my catalogue." {
		t.Fatal(turn)
	}
	var stored Message
	if err := s.db.First(&stored, "id = ?", turn.Messages[0].ID).Error; err != nil || stored.Content != turn.Messages[0].Content {
		t.Fatalf("%v %v", stored, err)
	}
	for _, m := range extract.requests[0].Messages {
		if len(m.Parts) == 0 && strings.TrimSpace(m.Content) == "" {
			t.Fatal("blank extraction history")
		}
	}
	chat := &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{Content: "Hello"}, Usage: provider.Usage{CostKnown: true}}}}
	s.chat = chat
	if _, err := s.Chat(context.Background(), a, session.ID, MessageInput{Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	for _, m := range chat.requests[0].Messages {
		if strings.TrimSpace(m.Content) == "" {
			t.Fatal("blank chat history")
		}
	}
}

func TestOpeningStockAndStaleCreate(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(map[bool]string{false: "create", true: "stale"}[stale], func(t *testing.T) {
			s, a, d := phase3Fixture(t)
			if err := s.db.Delete(&d.level).Error; err != nil {
				t.Fatal(err)
			}
			p, err := s.prepare(context.Background(), a, sessionFor(t, s, a), "draft_inventory_adjust", draftArgs(d, "inventory_adjust"))
			if err != nil {
				t.Fatal(err)
			}
			var draft StockDraft
			_ = json.Unmarshal(p.Payload, &draft)
			if !draft.Adjustments[0].Create || draft.Adjustments[0].CurrentOnHand != 0 {
				t.Fatal(draft)
			}
			if err := s.db.Create(&p).Error; err != nil {
				t.Fatal(err)
			}
			if stale {
				if err := s.db.Create(&d.level).Error; err != nil {
					t.Fatal(err)
				}
			}
			_, err = s.Decide(context.Background(), a, p.ID, nil, true)
			if stale {
				status(t, err, 409)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var level core.InventoryLevel
			if err := s.db.Where("store_id = ? AND variant_id = ?", d.store.ID, d.variant.ID).First(&level).Error; err != nil {
				t.Fatal(err)
			}
			if level.OnHand != 20 || level.ReorderThreshold != 0 {
				t.Fatal(level)
			}
		})
	}
}

func TestRecoverableUnknownProductTool(t *testing.T) {
	s, a, _ := phase3Fixture(t)
	s.options.Mock = false
	f := &fakeProvider{responses: []provider.ChatResponse{
		{Message: provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: "bad-product", Function: provider.ToolCallFunction{Name: "draft_product_update", Arguments: map[string]any{"changes": []any{map[string]any{"product": "Missing", "field": "price", "to": 4000}}}}}}}, Usage: provider.Usage{CostKnown: true}},
		{Message: provider.Message{Content: "I could not find that product. Please check its name."}, Usage: provider.Usage{CostKnown: true}},
	}}
	s.chat = f
	turn, err := s.Chat(context.Background(), a, sessionFor(t, s, a).ID, MessageInput{Text: "Change the price of Missing to 4000"})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Messages[1].Content != "I could not find that product. Please check its name." {
		t.Fatal(turn)
	}
	messages := f.requests[1].Messages
	last := messages[len(messages)-1]
	if last.Role != "tool" || last.ToolCallID != "bad-product" || !strings.Contains(last.Content, `"error":"Product must match`) {
		t.Fatal(last)
	}
}

func TestRoutingFallbackAndExtractionContext(t *testing.T) {
	for _, text := range []string{"Can you create my store at 5 Adeniran St, open 9am-9pm", "Add stock 40", "Create branch 2", "Include payment 5"} {
		if wantsImport(MessageInput{Text: text}) {
			t.Fatal(text)
		}
	}
	s, a := fixture(t)
	s.options.Mock = false
	s.extractor = &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{Content: `{"currency":"NGN","categories":[],"products":[]}`}, Usage: provider.Usage{CostKnown: true}}}}
	s.chat = &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{Content: "Please open Stores."}, Usage: provider.Usage{CostKnown: true}}}}
	turn, err := s.Chat(context.Background(), a, sessionFor(t, s, a).ID, MessageInput{Text: "Create something 5"})
	if err != nil || turn.Proposal != nil || turn.Messages[1].Content != "Please open Stores." {
		t.Fatalf("%v %v", turn, err)
	}
	history := []provider.Message{{Role: "user", Content: "old items"}, {Role: "assistant", Content: "Draft prepared."}, {Role: "user", Content: "latest items"}}
	if got := extractionHistory(history); len(got) != 1 || got[0].Content != "latest items" {
		t.Fatal(got)
	}
	history[1].Content = "Which size?"
	if len(extractionHistory(history)) != 3 {
		t.Fatal("clarification context lost")
	}
}

func TestDateAndNoInventory(t *testing.T) {
	s, a := fixture(t)
	s.now = func() time.Time { return time.Date(2026, 12, 7, 23, 30, 0, 0, time.FixedZone("west", -3600)) }
	if prompt := s.systemPrompt(context.Background(), a, "/setup"); !strings.Contains(prompt, "Today is 2026-12-08 (Africa/Lagos).") {
		t.Fatal(prompt)
	}
	data, err := s.runRead(context.Background(), a, "low_stock", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if body := string(encoded(data)); !strings.Contains(body, `"no_inventory_recorded":true`) || !strings.Contains(body, `"levels":[]`) {
		t.Fatal(body)
	}
}

func TestSetupStatusAndActions(t *testing.T) {
	s, a := fixture(t)
	// Minimal local table shapes keep this test independent of bot imports.
	for _, query := range []string{
		"CREATE TABLE bot_faqs (organization_id text, status text)",
		"CREATE TABLE merchant_knowledge_entries (organization_id text, status text)",
		"CREATE TABLE bots (organization_id text, status text, published_version_id text)",
	} {
		if err := s.db.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := s.db.AutoMigrate(&core.PaymentConfiguration{}, &core.Channel{}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Exec("CREATE TABLE organization_memberships (organization_id text, status text)").Error; err != nil {
		t.Fatal(err)
	}
	data, err := s.runRead(context.Background(), a, "setup_status", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	result := data.(setupResult)
	if len(result.Items) != 9 {
		t.Fatal(result)
	}
	actions := setupActions(data)
	if len(actions) != 3 || actions[0].Href != "/setup" || actions[1].Href != "/stores" || actions[2].Href != "/catalogue" {
		t.Fatal(actions)
	}
	turn, err := s.Chat(context.Background(), a, sessionFor(t, s, a).ID, MessageInput{Text: "What do I still need to do?"})
	if err != nil {
		t.Fatal(err)
	}
	if string(turn.Messages[1].Actions) != string(encoded(actions)) {
		t.Fatal(turn)
	}
	s.options.Mock = false
	f := &fakeProvider{responses: []provider.ChatResponse{
		{Message: provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: "setup", Function: provider.ToolCallFunction{Name: "setup_status", Arguments: map[string]any{}}}}}, Usage: provider.Usage{CostKnown: true}},
		{Message: provider.Message{Content: "Complete your business profile, store and catalogue."}, Usage: provider.Usage{CostKnown: true}},
	}}
	s.chat = f
	turn, err = s.Chat(context.Background(), a, sessionFor(t, s, a).ID, MessageInput{Text: "What remains for setup?"})
	if err != nil {
		t.Fatal(err)
	}
	if string(turn.Messages[1].Actions) != string(encoded(actions)) {
		t.Fatal(turn)
	}

	if err := s.db.Exec("INSERT INTO merchant_knowledge_entries (organization_id,status) VALUES (?,?)", a.OrganizationID, "active").Error; err != nil {
		t.Fatal(err)
	}
	data, err = s.runRead(context.Background(), a, "setup_status", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if !data.(setupResult).Items[5].Complete {
		t.Fatal(data)
	}
}

func TestResolveProductVariantInlineSize(t *testing.T) {
	goat := core.Variant{ID: uuid.New(), Name: "Goat"}
	fish := core.Variant{ID: uuid.New(), Name: "Catfish"}
	products := []core.Product{{ID: uuid.New(), Name: "Pepper Soup", Variants: []core.Variant{goat, fish}}, {ID: uuid.New(), Name: "Moi Moi", Variants: []core.Variant{{ID: uuid.New(), Name: "Regular"}}}}
	for _, query := range []string{"Pepper Soup Goat", "pepper soup (goat)", "Goat Pepper Soup"} {
		_, v, err := resolveProductVariant(products, query, "")
		if err != nil || v.ID != goat.ID {
			t.Fatalf("%q: variant=%v err=%v", query, v.Name, err)
		}
	}
	if _, _, err := resolveProductVariant(products, "Egusi Soup", ""); err == nil || !strings.Contains(err.Error(), "Pepper Soup") {
		t.Fatalf("expected catalogue names in error, got %v", err)
	}
	if _, v, err := resolveProductVariant(products, "Moi Moi", ""); err != nil || v.Name != "Regular" {
		t.Fatalf("single variant: %v %v", v.Name, err)
	}
}
