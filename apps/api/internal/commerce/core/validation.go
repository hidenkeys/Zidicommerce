package core

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/organization"
	"gorm.io/gorm"
	"math"
	"net/mail"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"
)

func validateOrganization(i OrganizationInput) error {
	bad := httperror.BadRequest
	if utf8.RuneCountInString(i.Name) > 200 {
		return bad("Business name must be at most 200 characters")
	}
	if i.Slug != "" {
		if len(i.Slug) < 3 || len(i.Slug) > 63 || !organizationSlugPattern.MatchString(i.Slug) {
			return bad("Workspace address must be 3–63 characters using letters, numbers, and single hyphens")
		}
		if strings.Contains(" admin api app www support help login register setup staging zidi root system ", " "+i.Slug+" ") {
			return bad("That workspace address is reserved")
		}
	}
	if i.Country != "" && !regexp.MustCompile(`^[A-Z]{2}$`).MatchString(i.Country) {
		return bad("Country must be a two-letter country code")
	}
	if i.Currency != "" && !strings.Contains(" AED AFN ALL AMD ANG AOA ARS AUD AWG AZN BAM BBD BDT BGN BHD BIF BMD BND BOB BOV BRL BSD BTN BWP BYN BZD CAD CDF CHE CHF CHW CLF CLP CNY COP COU CRC CUP CVE CZK DJF DKK DOP DZD EGP ERN ETB EUR FJD FKP GBP GEL GHS GIP GMD GNF GTQ GYD HKD HNL HTG HUF IDR ILS INR IQD IRR ISK JMD JOD JPY KES KGS KHR KMF KPW KRW KWD KYD KZT LAK LBP LKR LRD LSL LYD MAD MDL MGA MKD MMK MNT MOP MRU MUR MVR MWK MXN MXV MYR MZN NAD NGN NIO NOK NPR NZD OMR PAB PEN PGK PHP PKR PLN PYG QAR RON RSD RUB RWF SAR SBD SCR SDG SEK SGD SHP SLE SOS SRD SSP STN SVC SYP SZL THB TJS TMT TND TOP TRY TTD TWD TZS UAH UGX USD USN UYI UYU UYW UZS VED VES VND VUV WST XAF XAG XAU XBA XBB XBC XBD XCD XDR XOF XPD XPF XPT XSU XTS XUA XXX YER ZAR ZMW ZWG ", " "+i.Currency+" ") {
		return bad("Currency must be a supported ISO 4217 code")
	}
	if i.Timezone != "" {
		if _, err := time.LoadLocation(i.Timezone); err != nil {
			return bad("Timezone is not valid")
		}
	}
	if i.ContactEmail != "" {
		a, e := mail.ParseAddress(i.ContactEmail)
		if e != nil || a.Address != i.ContactEmail {
			return bad("Contact email is not valid")
		}
	}
	if i.ContactPhone != "" {
		digits := 0
		for _, r := range i.ContactPhone {
			if r >= '0' && r <= '9' {
				digits++
			} else if !strings.ContainsRune(" +-()", r) {
				return bad("Contact phone is not valid")
			}
		}
		if digits < 7 || digits > 20 {
			return bad("Contact phone must contain 7–20 digits")
		}
	}
	return nil
}
func validStatus(s string) bool { return s == "" || s == "draft" || s == "active" || s == "inactive" }
func validateStore(i StoreInput) error {
	if i.has("status", i.Status != "") && i.Status != "active" && i.Status != "inactive" {
		return httperror.BadRequest("Store status must be active or inactive")
	}
	if i.Latitude != nil && (math.IsNaN(*i.Latitude) || *i.Latitude < -90 || *i.Latitude > 90) {
		return httperror.BadRequest("Latitude must be between -90 and 90")
	}
	if i.Longitude != nil && (math.IsNaN(*i.Longitude) || *i.Longitude < -180 || *i.Longitude > 180) {
		return httperror.BadRequest("Longitude must be between -180 and 180")
	}
	days := map[int]bool{}
	clock := regexp.MustCompile(`^(?:[01][0-9]|2[0-3]):[0-5][0-9]$`)
	for _, h := range i.Hours {
		if h.DayOfWeek < 0 || h.DayOfWeek > 6 || days[h.DayOfWeek] {
			return httperror.BadRequest("Store hours require unique days from 0 to 6")
		}
		days[h.DayOfWeek] = true
		if !h.IsClosed && (!clock.MatchString(h.OpensAt) || !clock.MatchString(h.ClosesAt) || h.ClosesAt <= h.OpensAt) {
			return httperror.BadRequest("Store hours require valid opening and later closing times")
		}
	}
	modes := map[string]bool{}
	for _, m := range i.FulfilmentModes {
		if modes[m.Mode] || !isFulfilmentMode(m.Mode) || m.DeliveryFeeMinor < 0 || m.DeliveryFeeMinor > 1e12 {
			return httperror.BadRequest("Fulfilment modes and delivery fees are not valid")
		}
		modes[m.Mode] = true
	}
	return nil
}
func (s *Service) validateProduct(ctx context.Context, org uuid.UUID, i ProductInput) error {
	if !validStatus(i.Status) {
		return httperror.BadRequest("Product status is not valid")
	}
	if i.CategoryID != nil {
		var n int64
		if err := s.db.WithContext(ctx).Model(&Category{}).Where("organization_id = ? AND id = ?", org, *i.CategoryID).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return httperror.BadRequest("Category not found")
		}
	}
	return nil
}
func (s *Service) validateVariant(ctx context.Context, org, product, exclude uuid.UUID, i *VariantInput) error {
	i.normalize()
	if !validStatus(i.Status) || i.PriceMinor < 0 || i.PriceMinor > 1e12 {
		return httperror.BadRequest("Variant status or price is not valid")
	}
	var o organization.Organization
	if err := s.db.WithContext(ctx).Where("id = ?", org).First(&o).Error; err != nil {
		return err
	}
	currency := defaultString(o.Currency, "NGN")
	if i.Currency == "" {
		i.Currency = currency
	}
	if i.Currency != currency {
		return httperror.BadRequest("Variant currency must match the organization currency")
	}
	var n int64
	if err := s.db.WithContext(ctx).Model(&Variant{}).Where("organization_id = ? AND product_id = ? AND lower(name) = ? AND id <> ?", org, product, strings.ToLower(i.Name), exclude).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return httperror.BadRequest("Variant names must be unique within a product")
	}
	return nil
}

func (s *Service) checkDuplicate(ctx context.Context, model any, org, exclude uuid.UUID, field, value, message string) error {
	var n int64
	if err := s.db.WithContext(ctx).Model(model).Where("organization_id = ? AND id <> ? AND "+field+" = ?", org, exclude, value).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return httperror.Conflict(message)
	}
	return nil
}
func mapWriteError(err error) error {
	if err == nil {
		return nil
	}
	// Application errors already carry the right status and message.
	var apiErr httperror.APIError
	if errors.As(err, &apiErr) {
		return err
	}
	m := strings.ToLower(err.Error())
	if err == gorm.ErrDuplicatedKey || strings.Contains(m, "unique") || strings.Contains(m, "duplicate key") {
		message := "A record with these values already exists"
		if strings.Contains(m, "stores") {
			message = "A store with this code already exists"
		}
		if strings.Contains(m, "categor") {
			message = "A category with this slug already exists"
		}
		if strings.Contains(m, "products") {
			message = "A product with this slug already exists"
		}
		return httperror.Conflict(message)
	}
	if err == gorm.ErrForeignKeyViolated || strings.Contains(m, "foreign key") || strings.Contains(m, "check constraint") {
		return httperror.BadRequest("Invalid field value")
	}
	return err
}
