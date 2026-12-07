package assistant

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
)

func mockRoute(text string) (string, map[string]any) {
	text = strings.ToLower(text)
	args := map[string]any{}
	switch {
	case strings.Contains(text, "how do i") || strings.Contains(text, "how to"):
		args["question"] = text
		return "help_answer", args
	case strings.Contains(text, "setup") || strings.Contains(text, "still need to do"):
		return "setup_status", args
	case strings.Contains(text, "templates"):
		return "list_journey_templates", args
	case strings.Contains(text, "experiences") && strings.Contains(text, "list"):
		return "list_experiences", args
	case strings.Contains(text, "experience") || strings.Contains(text, "journey") || strings.Contains(text, "flow"):
		mode := "guided_questions"
		for _, m := range []string{"automated_commerce", "guided_questions", "whatsapp_flow", "ai"} {
			if strings.Contains(text, m) && (m != "ai" || regexp.MustCompile(`\bai\b`).MatchString(text)) {
				mode = m
			}
		}
		if strings.Contains(text, "whatsapp flow") {
			mode = "whatsapp_flow"
		}
		if strings.Contains(text, "automated") {
			mode = "automated_commerce"
		}
		return "draft_experience", map[string]any{"mode": mode, "name": "Customer experience", "purpose": "Help customers", "description": text}
	case strings.Contains(text, "set stock") || strings.Contains(text, "restock"):
		return "draft_inventory_adjust", args
	case strings.Contains(text, "rename") || strings.Contains(text, "price"):
		return "draft_product_update", args
	case strings.Contains(text, "hours"):
		return "draft_store_hours_update", args
	case strings.Contains(text, "sales"):
		args["period"] = "7d"
		return "sales_summary", args
	case strings.Contains(text, "low stock"):
		return "low_stock", args
	case strings.Contains(text, "unpaid"):
		return "unpaid_orders", args
	case strings.Contains(text, "order"):
		return "find_orders", args
	case strings.Contains(text, "stores"):
		return "list_stores", args
	case strings.Contains(text, "catalogue"):
		return "list_catalogue", args
	}
	return "", args
}
func (s *Service) mockArguments(ctx context.Context, a auth.CurrentUser, name, text string, args map[string]any) (map[string]any, error) {
	if !strings.HasPrefix(name, "draft_") {
		return args, nil
	}
	// Check permissions before resolving any records.
	allowed := false
	for _, tool := range Capabilities(a.Role) {
		allowed = allowed || tool.Name == name
	}
	if !allowed {
		return nil, httperror.Forbidden("Assistant tool is unavailable")
	}
	number := int64(10)
	if found := regexp.MustCompile(`-?[0-9]+`).FindString(text); found != "" {
		n, err := strconv.ParseInt(found, 10, 64)
		if err != nil {
			return nil, httperror.BadRequest("Invalid mock number")
		}
		number = n
	}
	switch name {
	case "draft_inventory_adjust":
		levels, err := s.commerce.ListInventory(ctx, a, nil)
		if err != nil {
			return nil, err
		}
		if len(levels) == 0 {
			return nil, httperror.BadRequest("No accessible inventory to draft")
		}
		sortInventory(levels)
		r := levels[0]
		return map[string]any{"adjustments": []any{map[string]any{"store": r.StoreID.String(), "product": r.Variant.ProductID.String(), "variant": r.VariantID.String(), "new_on_hand": number, "reason": "Requested through Zidi mock"}}}, nil
	case "draft_product_update":
		products, err := s.commerce.ListProducts(ctx, a)
		if err != nil {
			return nil, err
		}
		if len(products) == 0 {
			return nil, httperror.BadRequest("No product to draft")
		}
		sortProducts(products)
		p := products[0]
		change := map[string]any{"product": p.ID.String(), "field": "name", "to": p.Name + " (updated)"}
		if strings.Contains(strings.ToLower(text), "price") {
			if len(p.Variants) == 0 {
				return nil, httperror.BadRequest("No variant to draft")
			}
			change["field"] = "price_minor"
			change["variant"] = p.Variants[0].ID.String()
			change["to"] = number
		}
		return map[string]any{"changes": []any{change}}, nil
	case "draft_store_hours_update":
		stores, err := s.commerce.ListStores(ctx, a)
		if err != nil {
			return nil, err
		}
		if len(stores) == 0 {
			return nil, httperror.BadRequest("No accessible store to draft")
		}
		sortStores(stores)
		return map[string]any{"store": stores[0].ID.String(), "hours": []any{map[string]any{"day_of_week": 1, "opens_at": "09:00", "closes_at": "17:00", "closed": false}}}, nil
	}
	return args, nil
}

// Stable ordering makes mock choices reproducible even for equal timestamps.
func sortInventory(rows []core.InventoryLevel) {
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID.String() < rows[j].ID.String() })
}
func sortProducts(rows []core.Product) {
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID.String() < rows[j].ID.String() })
	for i := range rows {
		sort.Slice(rows[i].Variants, func(a, b int) bool { return rows[i].Variants[a].ID.String() < rows[i].Variants[b].ID.String() })
	}
}
func sortStores(rows []core.Store) {
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID.String() < rows[j].ID.String() })
}
