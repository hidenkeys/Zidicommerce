package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/organization"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type StockChange struct {
	Create        bool      `json:"create,omitempty"`
	StoreID       uuid.UUID `json:"store_id"`
	StoreName     string    `json:"store_name"`
	VariantID     uuid.UUID `json:"variant_id"`
	ProductName   string    `json:"product_name"`
	VariantName   string    `json:"variant_name"`
	CurrentOnHand int       `json:"current_on_hand"`
	NewOnHand     int       `json:"new_on_hand"`
	Reason        string    `json:"reason"`
}
type StockDraft struct {
	Adjustments []StockChange `json:"adjustments"`
}
type ProductChange struct {
	ProductID   uuid.UUID       `json:"product_id"`
	VariantID   *uuid.UUID      `json:"variant_id,omitempty"`
	ProductName string          `json:"product_name"`
	Field       string          `json:"field"`
	From        json.RawMessage `json:"from"`
	To          json.RawMessage `json:"to"`
}
type ProductDraft struct {
	Changes []ProductChange `json:"changes"`
}
type Hours struct {
	DayOfWeek int    `json:"day_of_week"`
	OpensAt   string `json:"opens_at"`
	ClosesAt  string `json:"closes_at"`
	Closed    bool   `json:"closed"`
}
type HoursDraft struct {
	StoreID   uuid.UUID `json:"store_id"`
	StoreName string    `json:"store_name"`
	Hours     []Hours   `json:"hours"`
}

func matches(query, name string, id uuid.UUID) bool {
	return query == id.String() || strings.EqualFold(strings.TrimSpace(query), name)
}
func resolveStore(stores []core.Store, query string) (core.Store, error) {
	var result core.Store
	n := 0
	for _, store := range stores {
		if matches(query, store.Name, store.ID) {
			result = store
			n++
		}
	}
	if n != 1 {
		return result, httperror.BadRequest("Store must match one accessible store name or ID")
	}
	return result, nil
}
func resolveProduct(products []core.Product, query string) (core.Product, error) {
	var result core.Product
	n := 0
	for _, p := range products {
		if matches(query, p.Name, p.ID) {
			result = p
			n++
		}
	}
	if n != 1 {
		names := []string{}
		for i, p := range products {
			if i == 20 {
				break
			}
			names = append(names, p.Name)
		}
		return result, httperror.BadRequest("Product must match one name or ID. Catalogue products: " + strings.Join(names, ", "))
	}
	return result, nil
}

// resolveProductVariant also accepts "Pepper Soup Goat" or "Pepper Soup (Goat)"
// when no separate variant is given, as merchants often name the size inline.
func resolveProductVariant(products []core.Product, product, variant string) (core.Product, core.Variant, error) {
	p, err := resolveProduct(products, product)
	if err == nil {
		v, verr := resolveVariant(p, variant)
		return p, v, verr
	}
	if strings.TrimSpace(variant) == "" {
		query := strings.ToLower(strings.Join(strings.Fields(strings.NewReplacer("(", " ", ")", " ", "-", " ", ",", " ").Replace(product)), " "))
		var foundP core.Product
		var foundV core.Variant
		n := 0
		for _, candidate := range products {
			for _, v := range candidate.Variants {
				for _, form := range []string{candidate.Name + " " + v.Name, v.Name + " " + candidate.Name} {
					if strings.EqualFold(strings.Join(strings.Fields(form), " "), query) {
						foundP, foundV = candidate, v
						n++
						break
					}
				}
			}
		}
		if n == 1 {
			return foundP, foundV, nil
		}
	}
	return p, core.Variant{}, err
}
func resolveVariant(p core.Product, query string) (core.Variant, error) {
	var result core.Variant
	n := 0
	for _, v := range p.Variants {
		if matches(query, v.Name, v.ID) {
			result = v
			n++
		}
	}
	if n != 1 && strings.TrimSpace(query) == "" && len(p.Variants) == 1 {
		return p.Variants[0], nil
	}
	if n != 1 {
		return result, httperror.BadRequest("Variant must match one name or ID")
	}
	return result, nil
}
func validateHours(hours []Hours) error {
	if len(hours) < 1 || len(hours) > 7 {
		return httperror.BadRequest("Provide 1–7 opening hours")
	}
	seen := map[int]bool{}
	for _, h := range hours {
		if h.DayOfWeek < 0 || h.DayOfWeek > 6 || seen[h.DayOfWeek] {
			return httperror.BadRequest("Opening days must be unique and between 0 and 6")
		}
		seen[h.DayOfWeek] = true
		for _, v := range []string{h.OpensAt, h.ClosesAt} {
			if len(v) != 5 {
				return httperror.BadRequest("Hours must be HH:MM")
			}
			if _, err := time.Parse("15:04", v); err != nil {
				return httperror.BadRequest("Hours must be HH:MM")
			}
		}
		if !h.Closed && h.OpensAt >= h.ClosesAt {
			return httperror.BadRequest("Closing time must be after opening time")
		}
	}
	return nil
}
func validateChange(c ProductChange) error {
	switch c.Field {
	case "price_minor":
		var n int64
		if c.VariantID == nil || json.Unmarshal(c.To, &n) != nil || n < 0 || n > 1e12 {
			return httperror.BadRequest("Price must be 0–1000000000000 minor units with a variant")
		}
	case "name", "description", "status":
		var value string
		if c.VariantID != nil || json.Unmarshal(c.To, &value) != nil {
			return httperror.BadRequest("This field requires a product string value")
		}
		if c.Field == "status" && value != "draft" && value != core.StatusActive && value != core.StatusInactive {
			return httperror.BadRequest("Status must be draft, active or inactive")
		}
		if c.Field == "name" && (strings.TrimSpace(value) == "" || len(value) > 200) {
			return httperror.BadRequest("Product name must be 1–200 bytes")
		}
		if c.Field == "description" && len(value) > 10000 {
			return httperror.BadRequest("Description is too long")
		}
	default:
		return httperror.BadRequest("Unsupported product field")
	}
	return nil
}
func (s *Service) prepare(ctx context.Context, a auth.CurrentUser, session Session, name string, args map[string]any) (Proposal, error) {
	tool, err := toolFor(a, name, args)
	if err != nil {
		return Proposal{}, err
	}
	if tool.Mode != "write" {
		return Proposal{}, httperror.BadRequest("Expected draft tool")
	}
	var payload any
	kind := strings.TrimPrefix(name, "draft_")
	switch name {
	case "draft_member_invite", "draft_member_update", "draft_member_remove", "draft_knowledge_add":
		payload, err = s.prepareTeamKnowledge(ctx, a, name, args)
		if err != nil {
			return Proposal{}, err
		}
	case "draft_experience", "draft_experience_edit":
		payload, kind, err = s.prepareExperience(ctx, a, session, name, args)
		if err != nil {
			return Proposal{}, err
		}
	case "draft_inventory_adjust":
		var input struct {
			Adjustments []struct {
				Store     string `json:"store"`
				Product   string `json:"product"`
				Variant   string `json:"variant"`
				NewOnHand int    `json:"new_on_hand"`
				Reason    string `json:"reason"`
			} `json:"adjustments"`
		}
		if decodeArgs(args, &input) != nil {
			return Proposal{}, httperror.BadRequest("Invalid adjustments")
		}
		stores, err := s.commerce.ListStores(ctx, a)
		if err != nil {
			return Proposal{}, err
		}
		products, err := s.commerce.ListProducts(ctx, a)
		if err != nil {
			return Proposal{}, err
		}
		draft := StockDraft{Adjustments: []StockChange{}}
		seen := map[string]bool{}
		for _, row := range input.Adjustments {
			store, err := resolveStore(stores, row.Store)
			if err != nil {
				return Proposal{}, err
			}
			p, v, err := resolveProductVariant(products, row.Product, row.Variant)
			if err != nil {
				return Proposal{}, err
			}
			levels, err := s.commerce.ListInventory(ctx, a, &store.ID)
			if err != nil {
				return Proposal{}, err
			}
			var level *core.InventoryLevel
			for i := range levels {
				if levels[i].VariantID == v.ID {
					level = &levels[i]
					break
				}
			}
			create := level == nil
			if create {
				level = &core.InventoryLevel{}
			}
			key := store.ID.String() + v.ID.String()
			if seen[key] || strings.TrimSpace(row.Reason) == "" {
				return Proposal{}, httperror.BadRequest("Each adjustment must be unique and have a reason")
			}
			seen[key] = true
			draft.Adjustments = append(draft.Adjustments, StockChange{Create: create, StoreID: store.ID, StoreName: store.Name, VariantID: v.ID, ProductName: p.Name, VariantName: v.Name, CurrentOnHand: level.OnHand, NewOnHand: row.NewOnHand, Reason: row.Reason})
		}
		payload = draft
	case "draft_product_update":
		var input struct {
			Changes []struct {
				Product string          `json:"product"`
				Variant string          `json:"variant"`
				Field   string          `json:"field"`
				To      json.RawMessage `json:"to"`
			} `json:"changes"`
		}
		if decodeArgs(args, &input) != nil {
			return Proposal{}, httperror.BadRequest("Invalid product changes")
		}
		products, err := s.commerce.ListProducts(ctx, a)
		if err != nil {
			return Proposal{}, err
		}
		draft := ProductDraft{Changes: []ProductChange{}}
		seen := map[string]bool{}
		for _, row := range input.Changes {
			p, err := resolveProduct(products, row.Product)
			if err != nil {
				return Proposal{}, err
			}
			change := ProductChange{ProductID: p.ID, ProductName: p.Name, Field: row.Field, To: row.To}
			switch row.Field {
			case "name":
				change.From = encoded(p.Name)
			case "description":
				change.From = encoded(p.Description)
			case "status":
				change.From = encoded(p.Status)
			case "price_minor", "price":
				v, err := resolveVariant(p, row.Variant)
				if err != nil {
					return Proposal{}, err
				}
				if row.Field == "price" {
					// Models give prices as written (major units); store minor units.
					var major float64
					if json.Unmarshal(row.To, &major) != nil {
						var text string
						if json.Unmarshal(row.To, &text) != nil {
							return Proposal{}, httperror.BadRequest("Price must be a number")
						}
						parsed, perr := strconv.ParseFloat(strings.NewReplacer(",", "", "₦", "", "NGN", "", " ", "").Replace(text), 64)
						if perr != nil {
							return Proposal{}, httperror.BadRequest("Price must be a number")
						}
						major = parsed
					}
					change.Field = "price_minor"
					change.To = encoded(int64(math.Round(major * math.Pow10(minorUnitDigits(v.Currency)))))
				}
				change.VariantID = &v.ID
				change.From = encoded(v.PriceMinor)
			}
			if row.Variant != "" && change.Field != "price_minor" {
				return Proposal{}, httperror.BadRequest("variant is only valid for price_minor")
			}
			if err := validateChange(change); err != nil {
				return Proposal{}, err
			}
			key := p.ID.String() + change.Field
			if change.VariantID != nil {
				key += change.VariantID.String()
			}
			if seen[key] {
				return Proposal{}, httperror.BadRequest("Duplicate product change")
			}
			seen[key] = true
			draft.Changes = append(draft.Changes, change)
		}
		payload = draft
	case "draft_store_hours_update":
		var input struct {
			Store string  `json:"store"`
			Hours []Hours `json:"hours"`
		}
		if decodeArgs(args, &input) != nil {
			return Proposal{}, httperror.BadRequest("Invalid store hours")
		}
		input.Hours = normalizeHours(input.Hours)
		if err := validateHours(input.Hours); err != nil {
			return Proposal{}, err
		}
		stores, err := s.commerce.ListStores(ctx, a)
		if err != nil {
			return Proposal{}, err
		}
		store, err := resolveStore(stores, input.Store)
		if err != nil {
			return Proposal{}, err
		}
		payload = HoursDraft{StoreID: store.ID, StoreName: store.Name, Hours: input.Hours}
	default:
		return Proposal{}, httperror.BadRequest("Unknown draft tool")
	}
	now := s.now()
	return Proposal{ID: uuid.New(), OrganizationID: a.OrganizationID, SessionID: session.ID, Kind: kind, Status: "pending", Summary: proposalSummary(kind), Payload: encoded(payload), Permission: tool.Permission, CreatedBy: a.ID, CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour), Result: json.RawMessage("null")}, nil
}

// All stale checks hold row locks until the enclosing decision transaction commits.
// Writes always use the same core methods as Admin.
func (s *Service) applyMutation(ctx context.Context, tx *gorm.DB, a auth.CurrentUser, p Proposal) (any, error) {
	if p.Kind == "member_invite" || p.Kind == "member_update" || p.Kind == "member_remove" || p.Kind == "knowledge_add" {
		var current organization.OrganizationMembership
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND user_id = ?", a.OrganizationID, a.ID).First(&current).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				return nil, httperror.Forbidden("You no longer have permission to apply this proposal")
			}
			return nil, err
		}
		if current.Status != "active" {
			return nil, httperror.Forbidden("You no longer have permission to apply this proposal")
		}
		a.Role = current.Role
	}
	permissions := map[string]authz.Permission{"member_invite": authz.PermissionStaffInvite, "member_update": authz.PermissionStaffUpdate, "member_remove": authz.PermissionStaffRemove, "knowledge_add": authz.PermissionKnowledgeManage, "experience_draft": authz.PermissionBotManage, "experience_edit": authz.PermissionBotManage, "inventory_adjust": authz.PermissionInventoryAdjust, "product_update": authz.PermissionCatalogueManage, "store_hours_update": authz.PermissionStoresUpdate}
	permission, ok := permissions[p.Kind]
	if !ok || p.Permission != permission || !a.Role.HasPermission(permission) {
		return nil, httperror.Forbidden("You no longer have permission to apply this proposal")
	}
	if p.Kind == "experience_draft" || p.Kind == "experience_edit" {
		return s.applyExperience(ctx, tx, a, p)
	}
	if p.Kind == "member_invite" || p.Kind == "member_update" || p.Kind == "member_remove" || p.Kind == "knowledge_add" {
		return s.applyTeamKnowledge(ctx, tx, a, p)
	}
	commerce := core.NewService(tx, nil)
	switch p.Kind {
	case "inventory_adjust":
		var draft StockDraft
		if json.Unmarshal(p.Payload, &draft) != nil || len(draft.Adjustments) == 0 {
			return nil, httperror.BadRequest("Invalid inventory draft")
		}
		for _, row := range draft.Adjustments {
			if _, err := commerce.GetStore(ctx, a, row.StoreID); err != nil {
				return nil, err
			}
			// Missing rows cannot be row-locked. Serialize creation against Admin
			// upserts too, so a concurrent insert is observed before UpsertInventory.
			if row.Create && tx.Dialector.Name() == "postgres" {
				if err := tx.Exec("LOCK TABLE inventory_levels IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
					return nil, err
				}
			}
			var level core.InventoryLevel
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND store_id = ? AND variant_id = ?", a.OrganizationID, row.StoreID, row.VariantID).First(&level).Error
			if row.Create {
				if err == nil {
					return nil, httperror.Conflict("Stock was recorded since this draft; ask Zidi for a fresh one")
				}
				if err != gorm.ErrRecordNotFound {
					return nil, err
				}
				if _, err := commerce.UpsertInventory(ctx, a, core.InventoryCreateInput{StoreID: row.StoreID, VariantID: row.VariantID, OnHand: row.NewOnHand, ReorderThreshold: 0}); err != nil {
					return nil, err
				}
				continue
			}
			if err == gorm.ErrRecordNotFound {
				return nil, httperror.Conflict("Stock changed since this draft; ask Zidi for a fresh one")
			}
			if err != nil {
				return nil, err
			}
			if level.OnHand != row.CurrentOnHand {
				return nil, httperror.Conflict("Stock changed since this draft; ask Zidi for a fresh one")
			}
			if _, err := commerce.UpdateInventory(ctx, a, level.ID, core.InventoryInput{SetOnHand: &row.NewOnHand, Reason: row.Reason}); err != nil {
				return nil, err
			}
		}
	case "product_update":
		var draft ProductDraft
		if json.Unmarshal(p.Payload, &draft) != nil || len(draft.Changes) == 0 {
			return nil, httperror.BadRequest("Invalid product draft")
		}
		for _, row := range draft.Changes {
			if err := validateChange(row); err != nil {
				return nil, err
			}
			var product core.Product
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND id = ?", a.OrganizationID, row.ProductID).First(&product).Error; err != nil {
				return nil, err
			}
			var current any
			input := core.ProductInput{}
			switch row.Field {
			case "price_minor":
				var v core.Variant
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND product_id = ? AND id = ?", a.OrganizationID, row.ProductID, *row.VariantID).First(&v).Error; err != nil {
					return nil, err
				}
				current = v.PriceMinor
			case "name":
				current = product.Name
				_ = json.Unmarshal(row.To, &input.Name)
			case "description":
				current = product.Description
				var value string
				_ = json.Unmarshal(row.To, &value)
				input.DescriptionValue = &value
			case "status":
				current = product.Status
				_ = json.Unmarshal(row.To, &input.Status)
			}
			if string(encoded(current)) != string(row.From) {
				return nil, httperror.Conflict("Product changed since this draft; ask Zidi for a fresh one")
			}
			if row.Field == "price_minor" {
				var value int64
				_ = json.Unmarshal(row.To, &value)
				if _, err := commerce.UpdateVariant(ctx, a, *row.VariantID, core.VariantUpdateInput{PriceMinor: &value}); err != nil {
					return nil, err
				}
			} else {
				if _, err := commerce.UpdateProduct(ctx, a, row.ProductID, input); err != nil {
					return nil, err
				}
			}
		}
	case "store_hours_update":
		var draft HoursDraft
		if json.Unmarshal(p.Payload, &draft) != nil {
			return nil, httperror.BadRequest("Invalid store hours draft")
		}
		if err := validateHours(draft.Hours); err != nil {
			return nil, err
		}
		var locked core.Store
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND id = ?", a.OrganizationID, draft.StoreID).First(&locked).Error; err != nil {
			return nil, err
		}
		store, err := commerce.GetStore(ctx, a, draft.StoreID)
		if err != nil {
			return nil, err
		}
		hours := []core.StoreHourInput{}
		for _, h := range draft.Hours {
			hours = append(hours, core.StoreHourInput{DayOfWeek: h.DayOfWeek, OpensAt: h.OpensAt, ClosesAt: h.ClosesAt, IsClosed: h.Closed})
		}
		_, err = commerce.UpdateStore(ctx, a, store.ID, core.StoreInput{Name: store.Name, Code: store.Code, Status: store.Status, Address: store.Address, City: store.City, Country: store.Country, Latitude: store.Latitude, Longitude: store.Longitude, Metadata: store.Metadata, Hours: hours})
		if err != nil {
			return nil, err
		}
	}
	return map[string]any{"kind": p.Kind, "applied": true}, nil
}

var clockPattern = regexp.MustCompile(`^(\d{1,2})(?:[:.](\d{2}))?\s*(am|pm|a\.m\.|p\.m\.)?$`)

// normalizeTime accepts "8am", "10 pm", "8:30pm", "8.30", "0800"-style input and returns HH:MM.
func normalizeTime(v string) string {
	text := strings.ToLower(strings.TrimSpace(v))
	switch text {
	case "noon", "midday":
		return "12:00"
	case "midnight":
		return "00:00"
	}
	if len(text) == 4 && !strings.ContainsAny(text, ":.apm ") {
		text = text[:2] + ":" + text[2:]
	}
	m := clockPattern.FindStringSubmatch(text)
	if m == nil {
		return v
	}
	hour, _ := strconv.Atoi(m[1])
	minute := 0
	if m[2] != "" {
		minute, _ = strconv.Atoi(m[2])
	}
	switch strings.ReplaceAll(m[3], ".", "") {
	case "am":
		if hour == 12 {
			hour = 0
		}
	case "pm":
		if hour < 12 {
			hour += 12
		}
	}
	if hour > 23 || minute > 59 {
		return v
	}
	return fmt.Sprintf("%02d:%02d", hour, minute)
}

// normalizeHours fixes model-friendly times and gives closed days placeholder times.
func normalizeHours(hours []Hours) []Hours {
	out := make([]Hours, 0, len(hours))
	for _, h := range hours {
		if h.Closed && strings.TrimSpace(h.OpensAt) == "" {
			h.OpensAt = "00:00"
		}
		if h.Closed && strings.TrimSpace(h.ClosesAt) == "" {
			h.ClosesAt = "00:00"
		}
		h.OpensAt, h.ClosesAt = normalizeTime(h.OpensAt), normalizeTime(h.ClosesAt)
		out = append(out, h)
	}
	return out
}

func proposalSummary(kind string) string {
	switch kind {
	case "member_invite":
		return "Prepared a team invitation for your review."
	case "member_update":
		return "Prepared a member access update for your review."
	case "member_remove":
		return "Prepared a member removal for your review."
	case "knowledge_add":
		return "Prepared business knowledge entries for your review."
	case "inventory_adjust":
		return "Prepared a stock update for your review."
	case "product_update":
		return "Prepared a product update for your review."
	case "store_hours_update":
		return "Prepared new opening hours for your review."
	case "experience_draft":
		return "Prepared a new experience for your review."
	case "experience_edit":
		return "Prepared changes to this experience for your review."
	}
	return "Prepared a draft for your review."
}
