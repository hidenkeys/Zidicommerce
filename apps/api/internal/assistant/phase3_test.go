package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/ai/provider"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
)

type phase3Data struct {
	store, other core.Store
	product      core.Product
	variant      core.Variant
	level        core.InventoryLevel
}

func phase3Fixture(t *testing.T) (*Service, auth.CurrentUser, phase3Data) {
	t.Helper()
	s, a := fixture(t)
	if err := s.db.AutoMigrate(&core.Customer{}, &core.Order{}, &core.OrderItem{}, &core.Payment{}); err != nil {
		t.Fatal(err)
	}
	d := phase3Data{store: core.Store{ID: uuid.New(), OrganizationID: a.OrganizationID, Name: "Lagos", Code: "LOS", Status: "active", Address: "Keep address", City: "Lagos", Country: "NG", Metadata: "{}"}, other: core.Store{ID: uuid.New(), OrganizationID: a.OrganizationID, Name: "Abuja", Code: "ABJ", Status: "active", Metadata: "{}"}}
	d.product = core.Product{ID: uuid.New(), OrganizationID: a.OrganizationID, Name: "Rice", Slug: "rice", Description: "Tasty", Status: "active", Metadata: "{}"}
	d.variant = core.Variant{ID: uuid.New(), OrganizationID: a.OrganizationID, ProductID: d.product.ID, Name: "Regular", SKU: "RICE", PriceMinor: 250000, Currency: "NGN", Status: "active", Metadata: "{}"}
	d.level = core.InventoryLevel{ID: uuid.New(), OrganizationID: a.OrganizationID, StoreID: d.store.ID, VariantID: d.variant.ID, OnHand: 3, ReorderThreshold: 5}
	for _, row := range []any{&d.store, &d.other, &d.product, &d.variant, &d.level} {
		if err := s.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	return s, a, d
}
func assignStore(t *testing.T, s *Service, a auth.CurrentUser, store uuid.UUID) {
	t.Helper()
	if err := s.db.Create(&core.StoreUserAssignment{ID: uuid.New(), OrganizationID: a.OrganizationID, UserID: a.ID, StoreID: store}).Error; err != nil {
		t.Fatal(err)
	}
}
func createOrder(t *testing.T, s *Service, a auth.CurrentUser, d phase3Data, store core.Store, state string, created time.Time) core.Order {
	t.Helper()
	customer := core.Customer{ID: uuid.New(), OrganizationID: a.OrganizationID, Name: "Ada SecretSurname", Phone: "080SECRET", Email: "private@example.com", Metadata: "{}"}
	if err := s.db.Create(&customer).Error; err != nil {
		t.Fatal(err)
	}
	o := core.Order{ID: uuid.New(), OrganizationID: a.OrganizationID, StoreID: store.ID, CustomerID: customer.ID, OrderNumber: "ZC-" + uuid.NewString(), Status: state, TotalMinor: 500000, Currency: "NGN", CreatedAt: created, Metadata: "{}"}
	if err := s.db.Create(&o).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&core.OrderItem{ID: uuid.New(), OrganizationID: a.OrganizationID, OrderID: o.ID, VariantID: d.variant.ID, ProductName: "Rice", VariantName: "Regular", Quantity: 2, TotalMinor: 500000}).Error; err != nil {
		t.Fatal(err)
	}
	return o
}
func TestPhase3ReadToolsScopedAndTrimmed(t *testing.T) {
	s, a, d := phase3Fixture(t)
	ctx := context.Background()
	now := s.now()
	paid := createOrder(t, s, a, d, d.store, core.OrderCompleted, now.Add(-time.Hour))
	createOrder(t, s, a, d, d.other, core.OrderPaid, now.Add(-time.Hour))
	createOrder(t, s, a, d, d.store, core.OrderAwaitingPayment, now.Add(-time.Hour))
	createOrder(t, s, a, d, d.store, core.OrderAwaitingPayment, now.Add(-time.Minute))
	createOrder(t, s, a, d, d.store, core.OrderCompleted, now.AddDate(0, 0, -8))
	createOrder(t, s, a, d, d.store, core.OrderCancelled, now.Add(-time.Hour))
	if err := s.db.Create(&core.Payment{ID: uuid.New(), OrganizationID: a.OrganizationID, OrderID: paid.ID, Status: core.PaymentPaid, Reference: uuid.NewString(), Metadata: `{"secret":"never"}`}).Error; err != nil {
		t.Fatal(err)
	}
	manager := a
	manager.Role = authz.StoreManager
	assignStore(t, s, manager, d.store.ID)
	for _, name := range []string{"find_orders", "sales_summary", "low_stock", "unpaid_orders"} {
		t.Run(name, func(t *testing.T) {
			args := map[string]any{}
			if name == "sales_summary" {
				args["period"] = "7d"
			}
			data, err := s.runRead(ctx, manager, name, args)
			if err != nil {
				t.Fatal(err)
			}
			body := string(encoded(data))
			for _, pii := range []string{"SecretSurname", "080SECRET", "private@example.com", "never", d.other.ID.String(), "Abuja"} {
				if strings.Contains(body, pii) {
					t.Fatalf("leak %q in %s", pii, body)
				}
			}
			if name == "find_orders" && !strings.Contains(body, `"customer_first_name":"Ada"`) {
				t.Fatal(body)
			}
			if name == "sales_summary" {
				if !strings.Contains(body, `"paid_revenue_minor":500000`) || !strings.Contains(body, `"previous"`) {
					t.Fatal(body)
				}
			}
			if name == "unpaid_orders" {
				var rows []any
				_ = json.Unmarshal(encoded(data), &rows)
				if len(rows) != 1 {
					t.Fatal(body)
				}
			}
			if name == "low_stock" && !strings.Contains(body, `"on_hand":3`) {
				t.Fatal(body)
			}
			args["store_id"] = d.other.ID.String()
			_, err = s.runRead(ctx, manager, name, args)
			if err == nil {
				t.Fatal("unassigned store allowed")
			}
		})
	}
	result, err := s.runRead(ctx, a, "find_orders", map[string]any{"reference": paid.OrderNumber, "limit": 1, "from": now.Add(-2 * time.Hour).Format(time.RFC3339), "to": now.Format(time.RFC3339)})
	if err != nil {
		t.Fatal(err)
	}
	body := string(encoded(result))
	if !strings.Contains(body, `"payment_status":"paid"`) {
		t.Fatal(body)
	}
	_, err = s.runRead(ctx, manager, "sales_summary", map[string]any{"period": "custom", "from": "2026-12-03", "to": "2026-12-01"})
	status(t, err, 400)
	_, err = s.runRead(ctx, a, "find_orders", map[string]any{"limit": 21})
	status(t, err, 400)
}
func draftArgs(d phase3Data, kind string) map[string]any {
	switch kind {
	case "inventory_adjust":
		return map[string]any{"adjustments": []any{map[string]any{"store": d.store.Name, "product": d.product.Name, "variant": d.variant.Name, "new_on_hand": 20, "reason": "Restock"}}}
	case "product_update":
		return map[string]any{"changes": []any{map[string]any{"product": d.product.Name, "field": "name", "to": "Jollof rice"}}}
	default:
		return map[string]any{"store": d.store.Name, "hours": []any{map[string]any{"day_of_week": 1, "opens_at": "09:00", "closes_at": "17:00", "closed": false}}}
	}
}
func persistDraft(t *testing.T, s *Service, a auth.CurrentUser, kind string, args map[string]any) Proposal {
	t.Helper()
	p, err := s.prepare(context.Background(), a, sessionFor(t, s, a), "draft_"+kind, args)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	return p
}
func TestPhase3DraftApplyPermissionsAndScope(t *testing.T) {
	for _, kind := range []string{"inventory_adjust", "product_update", "store_hours_update"} {
		t.Run(kind, func(t *testing.T) {
			s, a, d := phase3Fixture(t)
			ctx := context.Background()
			p := persistDraft(t, s, a, kind, draftArgs(d, kind))
			if p.ExpiresAt.Sub(p.CreatedAt) != 24*time.Hour {
				t.Fatal("expiry")
			}
			var before core.InventoryLevel
			s.db.First(&before, "id = ?", d.level.ID)
			if before.OnHand != 3 {
				t.Fatal("draft mutated inventory")
			}
			viewer := a
			viewer.Role = authz.Viewer
			_, err := s.Decide(ctx, viewer, p.ID, nil, true)
			status(t, err, 403)
			_, err = s.Decide(ctx, a, p.ID, encoded(map[string]any{"forged": true}), true)
			status(t, err, 400)
			got, err := s.Decide(ctx, a, p.ID, nil, true)
			if err != nil || got.Status != "applied" {
				t.Fatalf("%v %v", got, err)
			}
			switch kind {
			case "inventory_adjust":
				s.db.First(&before, "id = ?", d.level.ID)
				if before.OnHand != 20 {
					t.Fatal(before)
				}
			case "product_update":
				var product core.Product
				s.db.First(&product, "id = ?", d.product.ID)
				if product.Name != "Jollof rice" {
					t.Fatal(product)
				}
			case "store_hours_update":
				store, err := s.commerce.GetStore(ctx, a, d.store.ID)
				if err != nil || len(store.Hours) != 1 || store.Address != "Keep address" {
					t.Fatalf("%v %v", store, err)
				}
			}
			var count int64
			s.db.Table("audit_logs").Where("action = ? AND target_id = ?", "assistant_proposal_applied", p.ID).Count(&count)
			if count != 1 {
				t.Fatal("missing audit")
			}
			// Store scope is rechecked at apply after assignments are revoked.
			if kind != "product_update" {
				manager := a
				manager.Role = authz.StoreManager
				assignStore(t, s, manager, d.store.ID)
				p = persistDraft(t, s, manager, kind, draftArgs(d, kind))
				s.db.Where("user_id = ?", manager.ID).Delete(&core.StoreUserAssignment{})
				_, err = s.Decide(ctx, manager, p.ID, nil, true)
				if err == nil {
					t.Fatal("revoked store access allowed")
				}
				_, err = s.prepare(ctx, manager, sessionFor(t, s, manager), "draft_"+kind, draftArgs(d, kind))
				if err == nil {
					t.Fatal("draft outside scope allowed")
				}
			}
		})
	}
}
func TestPhase3StaleDraftsRollback(t *testing.T) {
	for _, kind := range []string{"inventory_adjust", "product_update"} {
		t.Run(kind, func(t *testing.T) {
			s, a, d := phase3Fixture(t)
			p := persistDraft(t, s, a, kind, draftArgs(d, kind))
			if kind == "inventory_adjust" {
				s.db.Model(&core.InventoryLevel{}).Where("id = ?", d.level.ID).Update("on_hand", 4)
			} else {
				s.db.Model(&core.Product{}).Where("id = ?", d.product.ID).Update("name", "Changed")
			}
			_, err := s.Decide(context.Background(), a, p.ID, nil, true)
			status(t, err, 409)
			if kind == "inventory_adjust" && !strings.Contains(err.Error(), "Stock changed since this draft; ask Zidi for a fresh one") {
				t.Fatal(err)
			}
			got, _ := s.Proposal(context.Background(), a, p.ID)
			if got.Status != "pending" {
				t.Fatal(got.Status)
			}
		})
	}
	// The first stock change rolls back when a later row is stale.
	s, a, d := phase3Fixture(t)
	other := d.level
	other.ID = uuid.New()
	other.StoreID = d.other.ID
	s.db.Create(&other)
	args := draftArgs(d, "inventory_adjust")
	args["adjustments"] = append(args["adjustments"].([]any), map[string]any{"store": d.other.Name, "product": d.product.Name, "variant": d.variant.Name, "new_on_hand": 30, "reason": "Restock"})
	p := persistDraft(t, s, a, "inventory_adjust", args)
	s.db.Model(&core.InventoryLevel{}).Where("id = ?", other.ID).Update("on_hand", 4)
	_, err := s.Decide(context.Background(), a, p.ID, nil, true)
	status(t, err, 409)
	var level core.InventoryLevel
	s.db.First(&level, "id = ?", d.level.ID)
	if level.OnHand != 3 {
		t.Fatal("partial apply")
	}
}
func TestPhase3ProductFieldsAndHoursValidation(t *testing.T) {
	for _, field := range []string{"description", "status", "price_minor"} {
		t.Run(field, func(t *testing.T) {
			s, a, d := phase3Fixture(t)
			change := map[string]any{"product": d.product.Name, "field": field}
			switch field {
			case "description":
				change["to"] = ""
			case "status":
				change["to"] = "inactive"
			case "price_minor":
				change["variant"] = d.variant.Name
				change["to"] = 350000
			}
			p := persistDraft(t, s, a, "product_update", map[string]any{"changes": []any{change}})
			if _, err := s.Decide(context.Background(), a, p.ID, nil, true); err != nil {
				t.Fatal(err)
			}
			var product core.Product
			s.db.First(&product, "id = ?", d.product.ID)
			var variant core.Variant
			s.db.First(&variant, "id = ?", d.variant.ID)
			if field == "description" && product.Description != "" || field == "status" && product.Status != "inactive" || field == "price_minor" && variant.PriceMinor != 350000 {
				t.Fatal(product, variant)
			}
		})
	}
	s, a, d := phase3Fixture(t)
	draftStatus := persistDraft(t, s, a, "product_update", map[string]any{"changes": []any{map[string]any{"product": d.product.Name, "field": "status", "to": "draft"}}})
	if _, err := s.Decide(context.Background(), a, draftStatus.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	_, err := s.prepare(context.Background(), a, sessionFor(t, s, a), "draft_product_update", map[string]any{"changes": []any{map[string]any{"product": d.product.Name, "field": "status", "to": "deleted"}}})
	status(t, err, 400)
	if validateHours([]Hours{{DayOfWeek: 7, OpensAt: "09:00", ClosesAt: "17:00"}}) == nil || validateHours([]Hours{{DayOfWeek: 1, OpensAt: "25:00", ClosesAt: "17:00"}}) == nil {
		t.Fatal("invalid hours")
	}
}
func TestPhase3HelpActionsMockAndPage(t *testing.T) {
	for _, q := range []string{"how do i restock inventory", "how to configure Paystack test live", "how to use Flow Studio modes", "how do i handoff conversations", "how to add business knowledge", "how to import catalogue", "how to change team roles", "how to connect WhatsApp", "how to update stores hours", "setup checklist"} {
		if rows := helpAnswer(q); len(rows) == 0 || len(rows) > 2 {
			t.Fatalf("%s: %v", q, rows)
		}
	}
	if validateActions([]Action{{Label: "Unsafe", Href: "https://evil.test"}}) == nil || validateActions([]Action{{Label: "Unsafe", Href: "/orders?redirect=evil"}}) == nil {
		t.Fatal("action bypass")
	}
	s, a, _ := phase3Fixture(t)
	ctx := context.Background()
	sess := sessionFor(t, s, a)
	routes := map[string]string{"sales": "sales_summary", "low stock": "low_stock", "unpaid": "unpaid_orders", "order": "find_orders", "how do i use inventory": "help_answer", "set stock 25": "draft_inventory_adjust", "restock": "draft_inventory_adjust", "rename": "draft_product_update", "price 5000": "draft_product_update", "hours": "draft_store_hours_update"}
	for text, name := range routes {
		t.Run(text, func(t *testing.T) {
			route, _ := mockRoute(text)
			if route != name {
				t.Fatal(route)
			}
			turn, err := s.Chat(ctx, a, sess.ID, MessageInput{Text: text, Page: "/inventory"})
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(name, "draft_") && (turn.Proposal == nil || turn.Proposal.Kind != strings.TrimPrefix(name, "draft_")) {
				t.Fatal("missing draft")
			}
		})
	}
	for _, text := range []string{"refund this", "cancel order", "payments settings", "change role", "publish flow", "activate channel"} {
		turn, err := s.Chat(ctx, a, sess.ID, MessageInput{Text: text})
		if err != nil {
			t.Fatal(err)
		}
		var actions []Action
		if err = json.Unmarshal(turn.Messages[1].Actions, &actions); err != nil || len(actions) != 1 || validateActions(actions) != nil || turn.Proposal != nil {
			t.Fatal(turn, err)
		}
	}
	_, err := s.Chat(ctx, a, sess.ID, MessageInput{Text: "hello", Page: strings.Repeat("a", 201)})
	status(t, err, 400)
	s.options.Mock = false
	f := &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{Content: "Hello"}}, {Message: provider.Message{Content: "Hello again"}}}}
	s.chat = f
	for _, page := range []string{"/inventory", "/orders"} {
		if _, err := s.Chat(ctx, a, sess.ID, MessageInput{Text: "hello", Page: page}); err != nil {
			t.Fatal(err)
		}
	}
	for i, page := range []string{"/inventory", "/orders"} {
		prompt := f.requests[i].Messages[0].Content
		if !strings.Contains(prompt, fmt.Sprintf("%q", page)) || strings.Contains(prompt, `Current Admin page (untrusted context only): "catalogue"`) {
			t.Fatal(prompt)
		}
	}
}
func TestPhase3StrictArgumentsAndRoleCapabilities(t *testing.T) {
	s, a, _ := phase3Fixture(t)
	ctx := context.Background()
	for _, args := range []map[string]any{{"limit": 1.5}, {"limit": "2"}, {"limit": nil}, {"unknown": true}, {"store_id": "bad"}} {
		if _, err := s.runRead(ctx, a, "find_orders", args); err == nil {
			t.Fatal(args)
		}
	}
	for _, role := range []authz.Role{authz.Viewer, authz.SupportAgent, authz.StoreStaff, authz.StoreManager, authz.MerchantAdmin, authz.ServiceProvider} {
		for _, tool := range Capabilities(role) {
			if tool.Name != "help_answer" && !role.HasPermission(tool.Permission) {
				t.Fatalf("%s received %s", role, tool.Name)
			}
			if tool.Parameters["type"] != "object" {
				t.Fatal("missing schema")
			}
			if role == authz.Viewer && tool.Mode != "read" {
				t.Fatal("viewer write")
			}
		}
	}
	_, err := s.prepare(ctx, a, sessionFor(t, s, a), "draft_inventory_adjust", map[string]any{"adjustments": []any{map[string]any{"store": "Lagos", "product": "Rice", "variant": "Regular", "new_on_hand": 10, "current_on_hand": 3, "reason": "Restock"}}})
	status(t, err, 400)
}

func TestPhase3LiveArgumentsAndFourBudgetRounds(t *testing.T) {
	s, a, d := phase3Fixture(t)
	s.options.Mock = false
	responses := []provider.ChatResponse{}
	for i := 0; i < 3; i++ {
		responses = append(responses, provider.ChatResponse{Message: provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: fmt.Sprint(i), Function: provider.ToolCallFunction{Name: "help_answer", Arguments: map[string]any{"question": "inventory"}}}}}, Usage: provider.Usage{CostKnown: true}})
	}
	responses = append(responses, provider.ChatResponse{Message: provider.Message{Content: "Inventory help"}, Usage: provider.Usage{CostKnown: true}})
	f := &fakeProvider{responses: responses}
	s.chat = f
	if _, err := s.Chat(context.Background(), a, sessionFor(t, s, a).ID, MessageInput{Text: "Please explain inventory"}); err != nil {
		t.Fatal(err)
	}
	if len(f.requests) != 4 {
		t.Fatal("four rounds not completed")
	}
	var count int64
	s.db.Model(&Usage{}).Where("feature = ?", "chat").Count(&count)
	if count != 4 {
		t.Fatalf("usage records %d", count)
	}
	args := draftArgs(d, "inventory_adjust")
	s.chat = &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{{Function: provider.ToolCallFunction{Name: "draft_inventory_adjust", Arguments: args}}}}, Usage: provider.Usage{CostKnown: true}}}}
	turn, err := s.Chat(context.Background(), a, sessionFor(t, s, a).ID, MessageInput{Text: "Prepare replenishment"})
	if err != nil || turn.Proposal == nil {
		t.Fatalf("%v %v", turn, err)
	}
	var draft StockDraft
	_ = json.Unmarshal(turn.Proposal.Payload, &draft)
	if draft.Adjustments[0].CurrentOnHand != 3 || draft.Adjustments[0].NewOnHand != 20 {
		t.Fatal(draft)
	}
	s.chat = &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{{Function: provider.ToolCallFunction{Name: "find_orders", Arguments: map[string]any{"secret_query": "bad"}}}}}, Usage: provider.Usage{CostKnown: true}}, {Message: provider.Message{Content: "Please refine the search."}, Usage: provider.Usage{CostKnown: true}}}}
	_, err = s.Chat(context.Background(), a, sessionFor(t, s, a).ID, MessageInput{Text: "Search"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPhase3SalesCurrenciesRankingAndComparison(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	from := now.Add(-24 * time.Hour)
	orders := []core.Order{}
	for i := 0; i < 7; i++ {
		id := uuid.New()
		orders = append(orders, core.Order{Status: core.OrderCompleted, Currency: "NGN", TotalMinor: int64(100 + i), CreatedAt: now.Add(-time.Hour), Items: []core.OrderItem{{VariantID: id, ProductName: fmt.Sprint(i), Quantity: i + 1, TotalMinor: int64(700 - i)}}})
	}
	orders = append(orders, core.Order{Status: core.OrderPaid, Currency: "USD", TotalMinor: 999, CreatedAt: now.Add(-time.Hour)}, core.Order{Status: core.OrderAwaitingPayment, Currency: "NGN", TotalMinor: 999999, CreatedAt: now.Add(-time.Hour)}, core.Order{Status: core.OrderRefunded, Currency: "NGN", TotalMinor: 999999, CreatedAt: now.Add(-time.Hour)})
	current := summarizeSales(orders, from, now)
	if current.OrderCount != 8 || len(current.Currencies) != 2 {
		t.Fatal(current)
	}
	ngn := current.Currencies[0]
	if ngn.Currency != "NGN" || ngn.PaidRevenueMinor != 721 || ngn.AverageOrderValueMinor != 103 || len(ngn.TopQuantity) != 5 || len(ngn.TopRevenue) != 5 || ngn.TopQuantity[0].Quantity != 7 || ngn.TopRevenue[0].RevenueMinor != 700 {
		t.Fatal(ngn)
	}
	previous := summarizeSales(nil, from.Add(-24*time.Hour), from)
	comparison := string(encoded(compareSales(current, previous)))
	if !strings.Contains(comparison, `"paid_revenue_change_minor":721`) || !strings.Contains(comparison, `"paid_revenue_change_percent":null`) {
		t.Fatal(comparison)
	}
}
func TestPhase3ExpiredAndAuditFailureRollback(t *testing.T) {
	for _, kind := range []string{"inventory_adjust", "product_update", "store_hours_update"} {
		t.Run(kind, func(t *testing.T) {
			s, a, d := phase3Fixture(t)
			ctx := context.Background()
			p := persistDraft(t, s, a, kind, draftArgs(d, kind))
			s.db.Model(&Proposal{}).Where("id = ?", p.ID).Update("expires_at", s.now().Add(-time.Second))
			_, err := s.Decide(ctx, a, p.ID, nil, true)
			status(t, err, 409)
			p = persistDraft(t, s, a, kind, draftArgs(d, kind))
			if err = s.db.Migrator().DropTable("audit_logs"); err != nil {
				t.Fatal(err)
			}
			if _, err = s.Decide(ctx, a, p.ID, nil, true); err == nil {
				t.Fatal("audit failure accepted")
			}
			got, err := s.Proposal(ctx, a, p.ID)
			if err != nil || got.Status != "pending" {
				t.Fatal(got, err)
			}
			var product core.Product
			s.db.First(&product, "id = ?", d.product.ID)
			var level core.InventoryLevel
			s.db.First(&level, "id = ?", d.level.ID)
			var count int64
			s.db.Model(&core.StoreHour{}).Where("store_id = ?", d.store.ID).Count(&count)
			if product.Name != "Rice" || level.OnHand != 3 || count != 0 {
				t.Fatal("mutation survived audit rollback")
			}
		})
	}
}
func TestPhase3PriceStalenessAndOtherTenantReads(t *testing.T) {
	s, a, d := phase3Fixture(t)
	p := persistDraft(t, s, a, "product_update", map[string]any{"changes": []any{map[string]any{"product": d.product.Name, "variant": d.variant.Name, "field": "price_minor", "to": 300000}}})
	s.db.Model(&core.Variant{}).Where("id = ?", d.variant.ID).Update("price_minor", 270000)
	_, err := s.Decide(context.Background(), a, p.ID, nil, true)
	status(t, err, 409)
	foreign := a
	foreign.OrganizationID = uuid.New()
	createOrder(t, s, a, d, d.store, core.OrderCompleted, s.now().Add(-time.Hour))
	for _, name := range []string{"find_orders", "unpaid_orders", "low_stock", "sales_summary"} {
		args := map[string]any{}
		if name == "sales_summary" {
			args["period"] = "7d"
		}
		data, err := s.runRead(context.Background(), foreign, name, args)
		if err != nil {
			t.Fatal(err)
		}
		body := string(encoded(data))
		if strings.Contains(body, d.store.Name) || strings.Contains(body, d.product.Name) {
			t.Fatal("cross-tenant leak", body)
		}
	}
}
