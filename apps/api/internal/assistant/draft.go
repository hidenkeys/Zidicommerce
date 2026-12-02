package assistant

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"io"
	"math"
	"regexp"
	"strings"
)

type Draft struct {
	Currency   string           `json:"currency"`
	Categories []DraftCategory  `json:"categories"`
	Products   []DraftProduct   `json:"products"`
	Inventory  []DraftInventory `json:"inventory,omitempty"`
}
type DraftCategory struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}
type DraftProduct struct {
	Key         string         `json:"key"`
	CategoryKey string         `json:"category_key"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Variants    []DraftVariant `json:"variants"`
	Confidence  string         `json:"confidence"`
	Note        string         `json:"note"`
	PhotoRef    string         `json:"photo_ref,omitempty"`
}
type DraftVariant struct {
	Name       string `json:"name"`
	PriceMinor *int64 `json:"price_minor"`
	Currency   string `json:"currency"`
	// Price is the model-facing major-unit price (e.g. 3500 for NGN 3,500).
	// NormalizePrices converts it to PriceMinor; stored drafts never carry it.
	Price *float64 `json:"price,omitempty"`
}
type DraftInventory struct {
	StoreID     string `json:"store_id"`
	ProductKey  string `json:"product_key"`
	VariantName string `json:"variant_name"`
	OnHand      *int   `json:"on_hand"`
}

var slugPattern = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	return strings.Trim(slugPattern.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-"), "-")
}

var currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)

func DecodeDraft(raw []byte) (Draft, error) {
	var d Draft
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return d, httperror.BadRequest("Invalid catalogue draft JSON")
	}
	if dec.Decode(new(any)) != io.EOF {
		return d, httperror.BadRequest("Invalid catalogue draft JSON")
	}
	return d, nil
}

// Convert validates again at apply time. Unknown prices stay null in drafts and must be corrected before apply.
func (d *Draft) Convert(role authz.Role, defaultCurrency string, apply bool) (core.MerchantImportInput, error) {
	out := core.MerchantImportInput{}
	bad := func(msg string) (core.MerchantImportInput, error) { return out, httperror.BadRequest(msg) }
	d.Currency = strings.ToUpper(strings.TrimSpace(d.Currency))
	if d.Currency == "" {
		d.Currency = strings.ToUpper(defaultCurrency)
	}
	if !currencyPattern.MatchString(d.Currency) {
		return bad("Currency must be a three-letter ISO code")
	}
	if len(d.Categories) == 0 || len(d.Categories) > 100 || len(d.Products) == 0 || len(d.Products) > 1000 {
		return bad("Draft requires 1-100 categories and 1-1000 products")
	}
	cats := map[string]string{}
	catSlugs := map[string]bool{}
	for i, c := range d.Categories {
		if strings.TrimSpace(c.Name) == "" || len(c.Name) > 200 {
			return bad("Invalid category name")
		}
		key := c.Key
		if key == "" {
			key = slug(c.Name)
			d.Categories[i].Key = key
		}
		stable := slug(c.Name)
		if key == "" || len(key) > 200 || stable == "" || len(stable) > 200 || cats[key] != "" || catSlugs[stable] {
			return bad("Duplicate or invalid category key/name")
		}
		cats[key] = stable
		catSlugs[stable] = true
		out.Categories = append(out.Categories, core.CategoryImportInput{ExternalKey: stable, Name: c.Name, Slug: stable, SortOrder: i, Status: "active"})
	}
	products := map[string]string{}
	variants := map[string]string{}
	used := map[string]bool{}
	for i, p := range d.Products {
		if strings.TrimSpace(p.Name) == "" || len(p.Name) > 200 || len(p.Description) > 10000 || len(p.Note) > 2000 || len(p.PhotoRef) > 200 || strings.Contains(p.PhotoRef, "data:") {
			return bad("Invalid product fields")
		}
		if p.Confidence != "high" && p.Confidence != "low" {
			return bad("Confidence must be high or low")
		}
		if cats[p.CategoryKey] == "" {
			return bad("Product category_key must reference a draft category")
		}
		key := p.Key
		if key == "" {
			key = slug(p.Name)
			d.Products[i].Key = key
		}
		stable := cats[p.CategoryKey] + "-" + slug(p.Name)
		if slug(p.Name) == "" || len(stable) > 200 || key == "" || len(key) > 200 || products[key] != "" || used[stable] {
			return bad("Duplicate or invalid product key/name")
		}
		products[key] = stable
		used[stable] = true
		if len(p.Variants) == 0 || len(p.Variants) > 50 {
			return bad("Each product requires 1-50 variants")
		}
		product := core.ProductImportInput{ExternalKey: stable, CategoryExternalKey: cats[p.CategoryKey], Name: p.Name, Slug: stable, Description: p.Description, Status: "active"}
		for j, v := range p.Variants {
			if strings.TrimSpace(v.Name) == "" || len(v.Name) > 100 || slug(v.Name) == "" {
				return bad("Invalid variant name")
			}
			vk := stable + "-" + slug(v.Name)
			lookup := key + "\x00" + v.Name
			if used[vk] || variants[lookup] != "" {
				return bad("Duplicate variant name")
			}
			used[vk] = true
			variants[lookup] = vk
			if v.PriceMinor == nil {
				if apply {
					return bad("Correct all missing prices before applying")
				}
				if p.Confidence != "low" {
					return bad("Missing prices require low confidence")
				}
			} else if *v.PriceMinor < 0 || *v.PriceMinor > 1000000000000 {
				return bad("Price must be non-negative minor units within range")
			}
			currency := strings.ToUpper(strings.TrimSpace(v.Currency))
			if currency == "" {
				currency = d.Currency
				d.Products[i].Variants[j].Currency = currency
			}
			if !currencyPattern.MatchString(currency) {
				return bad("Invalid variant currency")
			}
			price := int64(0)
			if v.PriceMinor != nil {
				price = *v.PriceMinor
			}
			product.Variants = append(product.Variants, core.VariantImportInput{ExternalKey: vk, SKU: strings.ToUpper(vk), Name: v.Name, PriceMinor: price, Currency: currency, Status: "active"})
		}
		out.Products = append(out.Products, product)
	}
	if len(d.Inventory) > 5000 {
		return bad("Too many inventory rows")
	}
	if len(d.Inventory) > 0 && !role.HasPermission(authz.PermissionInventoryAdjust) {
		return out, httperror.Forbidden("Inventory adjustment permission is required")
	}
	rows := map[string]bool{}
	for _, r := range d.Inventory {
		vk := variants[r.ProductKey+"\x00"+r.VariantName]
		if r.StoreID == "" || vk == "" || r.OnHand == nil || *r.OnHand < 0 || *r.OnHand > 1000000000 {
			return bad("Invalid inventory references or quantity")
		}
		rk := r.StoreID + ":" + vk
		if rows[rk] {
			return bad("Duplicate inventory row")
		}
		rows[rk] = true
		out.Inventory = append(out.Inventory, core.InventoryImportInput{StoreExternalKey: r.StoreID, VariantExternalKey: vk, OnHand: *r.OnHand})
	}
	return out, nil
}
func MockDraft(currency string) Draft {
	price := int64(250000)
	return Draft{Currency: currency, Categories: []DraftCategory{{"mains", "Mains"}}, Products: []DraftProduct{{Key: "jollof-rice", CategoryKey: "mains", Name: "Jollof rice", Description: "Demo catalogue item", Variants: []DraftVariant{{Name: "Regular", PriceMinor: &price, Currency: currency}}, Confidence: "high", Note: "Demo draft: mock mode is enabled; source content was not extracted."}}}
}
func object(props map[string]any, required ...string) map[string]any {
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}
func array(items any, max int) map[string]any {
	return map[string]any{"type": "array", "items": items, "maxItems": max}
}
func DraftSchema(inventory bool) map[string]any {
	str := map[string]any{"type": "string"}
	variant := object(map[string]any{"name": str, "price": map[string]any{"type": []string{"number", "null"}, "minimum": 0, "description": "Price in major currency units exactly as written, e.g. 3500 for NGN 3,500 or 12.5 for USD 12.50"}, "currency": str}, "name", "price", "currency")
	product := object(map[string]any{"key": str, "category_key": str, "name": str, "description": str, "variants": array(variant, 50), "confidence": map[string]any{"type": "string", "enum": []string{"high", "low"}}, "note": str, "photo_ref": str}, "key", "category_key", "name", "description", "variants", "confidence", "note")
	props := map[string]any{"currency": str, "categories": array(object(map[string]any{"key": str, "name": str}, "key", "name"), 100), "products": array(product, 1000)}
	if inventory {
		props["inventory"] = array(object(map[string]any{"store_id": str, "product_key": str, "variant_name": str, "on_hand": map[string]any{"type": "integer", "minimum": 0}}, "store_id", "product_key", "variant_name", "on_hand"), 5000)
	}
	return object(props, "currency", "categories", "products")
}
func summary(d Draft) string {
	return fmt.Sprintf("Review %d categories and %d products before applying. Photos are reference-only.", len(d.Categories), len(d.Products))
}

// minorUnitDigits returns the ISO 4217 minor-unit exponent for common currencies.
func minorUnitDigits(currency string) int {
	switch strings.ToUpper(currency) {
	case "JPY", "KRW", "VND", "UGX", "XAF", "XOF", "RWF", "CLP", "ISK":
		return 0
	case "BHD", "KWD", "OMR", "JOD", "TND":
		return 3
	}
	return 2
}

// NormalizePrices converts model-supplied major-unit prices into minor units.
func (d *Draft) NormalizePrices(defaultCurrency string) {
	for pi := range d.Products {
		for vi := range d.Products[pi].Variants {
			v := &d.Products[pi].Variants[vi]
			if v.Price != nil {
				currency := v.Currency
				if currency == "" {
					currency = d.Currency
				}
				if currency == "" {
					currency = defaultCurrency
				}
				minor := int64(math.Round(*v.Price * math.Pow10(minorUnitDigits(currency))))
				v.PriceMinor = &minor
				v.Price = nil
			}
		}
	}
}

// EnsureCategories adds any category a product references but the model forgot
// to list, and files products without a category under "Other".
func (d *Draft) EnsureCategories() {
	known := map[string]bool{}
	for _, c := range d.Categories {
		known[c.Key] = true
	}
	for i := range d.Products {
		key := strings.TrimSpace(d.Products[i].CategoryKey)
		if key == "" {
			key = "other"
			d.Products[i].CategoryKey = key
		}
		if !known[key] {
			name := strings.ReplaceAll(key, "-", " ")
			name = strings.ReplaceAll(name, "_", " ")
			if name != "" {
				name = strings.ToUpper(name[:1]) + name[1:]
			}
			d.Categories = append(d.Categories, DraftCategory{key, name})
			known[key] = true
		}
	}
}
