package assistant

import (
	"context"
	"errors"
	"strings"

	"github.com/hidenkeys/zidicommerce/apps/api/internal/ai/provider"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/organization"
)

func toolError(err error) (string, bool) {
	var e httperror.APIError
	if !errors.As(err, &e) {
		return "", false
	}
	switch e.StatusCode {
	case 400, 404, 409, 422:
		return string(encoded(map[string]string{"error": e.Message})), true
	case 403:
		return string(encoded(map[string]string{"error": "You don't have permission to use this action."})), true
	}
	return "", false
}

// Only a direct clarification exchange may accompany the latest source message.
func extractionHistory(history []provider.Message) []provider.Message {
	if len(history) == 0 {
		return nil
	}
	start := len(history) - 1
	if start >= 2 && history[start-1].Role == "assistant" && strings.Contains(history[start-1].Content, "?") && history[start-2].Role == "user" {
		start -= 2
	}
	return history[start:]
}

type setupItem struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Complete bool   `json:"complete"`
	Required bool   `json:"required"`
	Href     string `json:"href,omitempty"`
}
type setupResult struct {
	Items []setupItem `json:"items"`
}

func (s *Service) setupStatus(ctx context.Context, a auth.CurrentUser) (setupResult, error) {
	var org organization.Organization
	if err := s.db.WithContext(ctx).Where("id = ?", a.OrganizationID).First(&org).Error; err != nil {
		return setupResult{}, err
	}
	profile := strings.TrimSpace(org.Name) != "" && strings.TrimSpace(org.Country) != "" && strings.TrimSpace(org.Currency) != "" && strings.TrimSpace(org.Timezone) != ""
	result := setupResult{Items: []setupItem{{Key: "organization", Label: "Business profile", Complete: profile, Required: true, Href: "/setup"}}}
	checks := []struct {
		key, label, href, table, where string
		required                       bool
	}{
		{"stores", "Store", "/stores", "stores", "status = 'active'", true},
		{"catalogue", "Catalogue", "/catalogue", "products", "status = 'active' AND EXISTS (SELECT 1 FROM product_variants WHERE product_variants.product_id = products.id AND product_variants.organization_id = products.organization_id AND product_variants.status = 'active')", true},
		{"inventory", "Inventory", "/inventory", "inventory_levels", "on_hand > reserved", true},
		{"payments", "Payments", "/settings/payments", "payment_configurations", "enabled = true AND status = 'active'", true},
		{"faqs", "Business knowledge", "/knowledge", "bot_faqs", "status = 'active'", true},
		{"bot", "Assistant", "/journeys", "bots", "published_version_id IS NOT NULL AND status = 'active'", true},
		{"team", "Team", "/team", "organization_memberships", "status = 'active'", false},
		{"whatsapp", "Customer channel", "/settings/whatsapp", "channels", "status = 'active'", false},
	}
	for _, c := range checks {
		var n int64
		if err := s.db.WithContext(ctx).Table(c.table).Where("organization_id = ?", a.OrganizationID).Where(c.where).Count(&n).Error; err != nil {
			return setupResult{}, err
		}
		complete := n > 0
		if c.key == "team" {
			complete = n > 1
		}
		if c.key == "faqs" {
			var knowledge int64
			if err := s.db.WithContext(ctx).Table("merchant_knowledge_entries").Where("organization_id = ? AND status = ?", a.OrganizationID, "active").Count(&knowledge).Error; err != nil {
				return setupResult{}, err
			}
			complete = complete || knowledge > 0
		}
		item := setupItem{Key: c.key, Label: c.label, Complete: complete, Required: c.required}
		if !complete {
			item.Href = c.href
		}
		result.Items = append(result.Items, item)
	}
	if profile {
		result.Items[0].Href = ""
	}
	return result, nil
}
func setupActions(data any) []Action {
	result, ok := data.(setupResult)
	if !ok {
		return nil
	}
	actions := []Action{}
	for _, item := range result.Items {
		if !item.Complete && item.Required && allowedHrefs[item.Href] {
			actions = append(actions, Action{Label: item.Label, Href: item.Href})
			if len(actions) == 3 {
				break
			}
		}
	}
	return actions
}
