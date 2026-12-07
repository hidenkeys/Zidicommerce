package assistant

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
)

// mergeEdits applies a reviewer's edits to a stored proposal payload. Only the
// values a reviewer may change are taken from the edited payload (new stock and
// reason, a product change's target value, store hours); rows may be removed but
// never added, and identifiers always come from the original draft.
func mergeEdits(kind string, original, edited json.RawMessage) (json.RawMessage, error) {
	invalid := httperror.BadRequest("Edited draft does not match the original proposal; request a fresh draft")
	strict := func(raw json.RawMessage, v any) error {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		return dec.Decode(v)
	}
	if kind == "experience_draft" || kind == "experience_edit" {
		return mergeExperienceEdits(kind, original, edited)
	}
	switch kind {
	case "member_invite", "member_update", "member_remove", "knowledge_add":
		// These review cards are read-only; never accept a changed target or content.
		var base, next any
		if json.Unmarshal(original, &base) != nil || json.Unmarshal(edited, &next) != nil || !reflect.DeepEqual(base, next) {
			return nil, invalid
		}
		return original, nil
	case "inventory_adjust":
		var base, next StockDraft
		if json.Unmarshal(original, &base) != nil || strict(edited, &next) != nil || len(next.Adjustments) == 0 {
			return nil, invalid
		}
		out := StockDraft{}
		seen := map[string]bool{}
		for _, row := range next.Adjustments {
			key := row.StoreID.String() + "/" + row.VariantID.String()
			if seen[key] {
				return nil, invalid
			}
			seen[key] = true
			found := false
			for _, b := range base.Adjustments {
				if b.StoreID == row.StoreID && b.VariantID == row.VariantID {
					if row.NewOnHand < 0 || row.NewOnHand > 10000000 {
						return nil, httperror.BadRequest("Stock must be between 0 and 10,000,000")
					}
					reason := strings.TrimSpace(row.Reason)
					if len(reason) > 200 {
						return nil, httperror.BadRequest("Reason must be 200 characters or fewer")
					}
					b.NewOnHand, b.Reason = row.NewOnHand, reason
					out.Adjustments = append(out.Adjustments, b)
					found = true
					break
				}
			}
			if !found {
				return nil, invalid
			}
		}
		return json.Marshal(out)
	case "product_update":
		var base, next ProductDraft
		if json.Unmarshal(original, &base) != nil || strict(edited, &next) != nil || len(next.Changes) == 0 {
			return nil, invalid
		}
		out := ProductDraft{}
		seen := map[string]bool{}
		for _, row := range next.Changes {
			variant := ""
			if row.VariantID != nil {
				variant = row.VariantID.String()
			}
			key := row.ProductID.String() + "/" + variant + "/" + row.Field
			if seen[key] {
				return nil, invalid
			}
			seen[key] = true
			found := false
			for _, b := range base.Changes {
				bv := ""
				if b.VariantID != nil {
					bv = b.VariantID.String()
				}
				if b.ProductID == row.ProductID && bv == variant && b.Field == row.Field {
					b.To = row.To
					if err := validateChange(b); err != nil {
						return nil, err
					}
					out.Changes = append(out.Changes, b)
					found = true
					break
				}
			}
			if !found {
				return nil, invalid
			}
		}
		return json.Marshal(out)
	case "store_hours_update":
		var base, next HoursDraft
		if json.Unmarshal(original, &base) != nil || strict(edited, &next) != nil || next.StoreID != base.StoreID {
			return nil, invalid
		}
		next.Hours = normalizeHours(next.Hours)
		if err := validateHours(next.Hours); err != nil {
			return nil, err
		}
		base.Hours = next.Hours
		return json.Marshal(base)
	}
	return nil, invalid
}
