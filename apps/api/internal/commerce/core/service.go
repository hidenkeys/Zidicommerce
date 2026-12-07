package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/email"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/jobs"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/organization"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type PaymentProvider interface {
	Name() string
	Initialize(ctx context.Context, req PaymentInitializeRequest) (PaymentInitializeResponse, error)
	Verify(ctx context.Context, reference string) (PaymentVerification, error)
}

type PaymentInitializeRequest struct {
	Reference   string
	Email       string
	AmountMinor int64
	Currency    string
	CallbackURL string
	Metadata    map[string]string
}

type PaymentInitializeResponse struct {
	Reference        string
	AuthorizationURL string
	ProviderMetadata string
}

type PaymentVerification struct {
	Reference        string
	Paid             bool
	Status           string
	AmountMinor      int64
	Currency         string
	ProviderMetadata string
}

type Service struct {
	organizationHardDeleteOperator bool
	organizationHardDeleteEnabled  bool
	appEnv                         string
	db                             *gorm.DB
	paymentProvider                PaymentProvider
	paymentSecretStore             PaymentProviderSecretStore
	paystackProviderFactory        func(secret string) PaymentProvider
	paystackReturnURL              string
	paystackSecret                 string
	controlledBeta                 bool
	mailer                         email.Sender
	appBaseURL                     string
	log                            *slog.Logger
	jobs                           *jobs.Service
	afterPaymentPaid               []AfterPaymentPaid
	now                            func() time.Time
}

type AfterPaymentPaid func(ctx context.Context, organizationID, orderID uuid.UUID, metadata string) error

func NewService(db *gorm.DB, provider PaymentProvider) *Service {
	return &Service{db: db, paymentProvider: provider, paystackProviderFactory: func(secret string) PaymentProvider { return NewPaystackProvider(secret) }, now: func() time.Time { return time.Now().UTC() }}
}

func (s *Service) ConfigurePaystackReturnURL(returnURL string) { s.paystackReturnURL = returnURL }

func (s *Service) ConfigureNotifications(mailer email.Sender, appBaseURL string, logger *slog.Logger) {
	s.mailer = mailer
	s.appBaseURL = strings.TrimRight(appBaseURL, "/")
	s.log = logger
}

func (s *Service) EnableControlledBeta() {
	s.controlledBeta = true
}

func (s *Service) ConfigurePaymentWebhooks(paystackSecret string) {
	s.paystackSecret = strings.TrimSpace(paystackSecret)
}

func (s *Service) ConfigurePaymentSecretStore(store PaymentProviderSecretStore) {
	s.paymentSecretStore = store
}

func (s *Service) ConfigureJobs(jobService *jobs.Service) {
	s.jobs = jobService
}

func (s *Service) ConfigureAfterPaymentPaid(handler AfterPaymentPaid) {
	if handler != nil {
		s.afterPaymentPaid = append(s.afterPaymentPaid, handler)
	}
}

func (s *Service) fireAfterPaymentPaid(ctx context.Context, organizationID, orderID uuid.UUID) {
	if len(s.afterPaymentPaid) == 0 || orderID == uuid.Nil {
		return
	}
	var order Order
	if err := s.db.WithContext(ctx).Select("id, metadata").Where("organization_id = ? AND id = ?", organizationID, orderID).First(&order).Error; err != nil {
		return
	}
	for _, handler := range s.afterPaymentPaid {
		if err := handler(ctx, organizationID, orderID, order.Metadata); err != nil && s.log != nil {
			s.log.Error("after payment paid hook failed", "error", err)
		}
	}
}

func (s *Service) CreateOrganization(ctx context.Context, actor auth.CurrentUser, input OrganizationInput) (organization.Organization, error) {
	if actor.Role != authz.PlatformAdmin {
		return organization.Organization{}, httperror.Forbidden("Only platform administrators can create organizations")
	}
	input.normalize()
	if err := validateOrganization(input); err != nil {
		return organization.Organization{}, err
	}
	if input.Name == "" || input.Slug == "" {
		return organization.Organization{}, httperror.BadRequest("Organization name and workspace address are required")
	}

	org := organization.Organization{
		ID:              uuid.New(),
		Name:            input.Name,
		Slug:            input.Slug,
		Description:     input.Description,
		LogoURL:         input.LogoURL,
		Country:         input.Country,
		ContactName:     input.ContactName,
		ContactEmail:    input.ContactEmail,
		ContactPhone:    input.ContactPhone,
		OnboardingState: jsonObject(input.OnboardingState),
		Currency:        defaultString(input.Currency, "NGN"),
		Timezone:        defaultString(input.Timezone, "Africa/Lagos"),
		Status:          defaultString(input.Status, "active"),
		Metadata:        jsonObject(input.Metadata),
	}
	if err := s.db.WithContext(ctx).Create(&org).Error; err != nil {
		return organization.Organization{}, err
	}
	return org, nil
}

func (s *Service) ListOrganizations(ctx context.Context, actor auth.CurrentUser) ([]organization.Organization, error) {
	if actor.Role != authz.PlatformAdmin {
		return nil, httperror.Forbidden("Only platform administrators can list organizations")
	}
	var orgs []organization.Organization
	err := s.db.WithContext(ctx).Order("created_at DESC").Find(&orgs).Error
	return orgs, err
}

func (s *Service) GetOrganization(ctx context.Context, actor auth.CurrentUser, id uuid.UUID) (organization.Organization, error) {
	if id == uuid.Nil {
		return organization.Organization{}, httperror.BadRequest("Organization ID is required")
	}
	if actor.Role != authz.PlatformAdmin && actor.OrganizationID != id {
		return organization.Organization{}, httperror.Forbidden("You cannot access this organization")
	}
	var org organization.Organization
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&org).Error
	return org, mapNotFound(err, "Organization not found")
}

func (s *Service) UpdateOrganization(ctx context.Context, actor auth.CurrentUser, id uuid.UUID, input OrganizationInput) (organization.Organization, error) {
	if actor.Role != authz.PlatformAdmin && actor.OrganizationID != id {
		return organization.Organization{}, httperror.Forbidden("You cannot update this organization")
	}
	org, err := s.GetOrganization(ctx, actor, id)
	if err != nil {
		return organization.Organization{}, err
	}
	input.normalize()
	if err := validateOrganization(input); err != nil {
		return organization.Organization{}, err
	}
	updates := map[string]any{
		"updated_at": s.now(),
	}
	if input.Name != "" {
		updates["name"] = input.Name
	}
	if input.Slug != "" {
		updates["slug"] = input.Slug
	}
	if input.Description != "" {
		updates["description"] = input.Description
	}
	if input.LogoURL != "" {
		updates["logo_url"] = input.LogoURL
	}
	if input.Country != "" {
		updates["country"] = input.Country
	}
	if input.Currency != "" {
		updates["currency"] = input.Currency
	}
	if input.Timezone != "" {
		updates["timezone"] = input.Timezone
	}
	if input.ContactName != "" {
		updates["contact_name"] = input.ContactName
	}
	if input.ContactEmail != "" {
		updates["contact_email"] = input.ContactEmail
	}
	if input.ContactPhone != "" {
		updates["contact_phone"] = input.ContactPhone
	}
	if input.OnboardingState != "" {
		updates["onboarding_state"] = jsonObject(input.OnboardingState)
	}
	if input.Status != "" {
		updates["status"] = input.Status
	}
	if input.Metadata != "" {
		updates["metadata"] = jsonObject(input.Metadata)
	}
	if err := s.db.WithContext(ctx).Model(&org).Updates(updates).Error; err != nil {
		return organization.Organization{}, err
	}
	_ = s.auditTx(s.db.WithContext(ctx), &id, &actor.ID, "organization", &id, "organization_updated", "{}")
	return s.GetOrganization(ctx, actor, id)
}

func (s *Service) CreateStore(ctx context.Context, actor auth.CurrentUser, input StoreInput) (Store, error) {
	if err := s.authorize(ctx, actor, authz.PermissionStoresCreate, "store", nil); err != nil {
		return Store{}, mapWriteError(err)
	}
	input.normalize()
	if input.Code != "" {
		if err := s.checkDuplicate(ctx, &Store{}, actor.OrganizationID, uuid.Nil, "code", input.Code, "A store with this code already exists"); err != nil {
			return Store{}, err
		}
	}
	if err := validateStore(input); err != nil {
		return Store{}, mapWriteError(err)
	}
	if input.Name == "" || input.Code == "" {
		return Store{}, httperror.BadRequest("Store name and code are required")
	}
	store := Store{
		ID:             uuid.New(),
		OrganizationID: actor.OrganizationID,
		Name:           input.Name,
		Code:           input.Code,
		Status:         defaultString(input.Status, StatusActive),
		Address:        input.Address,
		City:           input.City,
		Country:        input.Country,
		Latitude:       input.Latitude,
		Longitude:      input.Longitude,
		Metadata:       jsonObject(input.Metadata),
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&store).Error; err != nil {
			return err
		}
		return s.replaceStoreConfig(tx, actor.OrganizationID, store.ID, input.Hours, input.FulfilmentModes)
	})
	if err != nil {
		return Store{}, mapWriteError(err)
	}
	return s.GetStore(ctx, actor, store.ID)
}

func (s *Service) ListStores(ctx context.Context, actor auth.CurrentUser) ([]Store, error) {
	var stores []Store
	query := s.storeQuery(s.db.WithContext(ctx), actor).Preload("Hours").Preload("FulfilmentModes").Order("stores.created_at DESC")
	return stores, query.Find(&stores).Error
}

func (s *Service) GetStore(ctx context.Context, actor auth.CurrentUser, storeID uuid.UUID) (Store, error) {
	var store Store
	err := s.storeQuery(s.db.WithContext(ctx), actor).
		Preload("Hours").
		Preload("FulfilmentModes").
		Where("stores.id = ?", storeID).
		First(&store).Error
	return store, mapNotFound(err, "Store not found")
}

func (s *Service) UpdateStore(ctx context.Context, actor auth.CurrentUser, storeID uuid.UUID, input StoreInput) (Store, error) {
	if err := s.ensureStoreAccessible(ctx, actor, storeID, authz.PermissionStoresUpdate); err != nil {
		return Store{}, mapWriteError(err)
	}
	store, err := s.GetStore(ctx, actor, storeID)
	if err != nil {
		return Store{}, mapWriteError(err)
	}
	input.normalize()
	if input.has("code", input.Code != "") {
		if err := s.checkDuplicate(ctx, &Store{}, actor.OrganizationID, storeID, "code", input.Code, "A store with this code already exists"); err != nil {
			return Store{}, err
		}
	}
	if err := validateStore(input); err != nil {
		return Store{}, mapWriteError(err)
	}
	if (input.has("name", false) && input.Name == "") || (input.has("code", false) && input.Code == "") {
		return Store{}, httperror.BadRequest("Store name and code cannot be blank")
	}
	updates := map[string]any{"updated_at": s.now()}
	if input.has("name", input.Name != "") {
		updates["name"] = input.Name
	}
	if input.has("code", input.Code != "") {
		updates["code"] = input.Code
	}
	if input.has("status", input.Status != "") {
		updates["status"] = input.Status
	}
	if input.has("address", input.Address != "") {
		updates["address"] = input.Address
	}
	if input.has("city", input.City != "") {
		updates["city"] = input.City
	}
	if input.has("country", input.Country != "") {
		updates["country"] = input.Country
	}
	if input.has("latitude", input.Latitude != nil) {
		updates["latitude"] = input.Latitude
	}
	if input.has("longitude", input.Longitude != nil) {
		updates["longitude"] = input.Longitude
	}
	if input.has("metadata", input.Metadata != "") {
		updates["metadata"] = jsonObject(input.Metadata)
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&store).Updates(updates).Error; err != nil {
			return err
		}
		if input.Hours != nil || input.FulfilmentModes != nil {
			return s.replaceStoreConfig(tx, actor.OrganizationID, store.ID, input.Hours, input.FulfilmentModes)
		}
		return nil
	})
	if err != nil {
		return Store{}, mapWriteError(err)
	}
	return s.GetStore(ctx, actor, storeID)
}

func (s *Service) SetStoreStatus(ctx context.Context, actor auth.CurrentUser, storeID uuid.UUID, status string) (Store, error) {
	if err := validateStore(StoreInput{Status: status}); err != nil {
		return Store{}, mapWriteError(err)
	}
	if err := s.ensureStoreAccessible(ctx, actor, storeID, authz.PermissionStoresUpdate); err != nil {
		return Store{}, mapWriteError(err)
	}
	if err := s.db.WithContext(ctx).Model(&Store{}).Where("organization_id = ? AND id = ?", actor.OrganizationID, storeID).Update("status", status).Error; err != nil {
		return Store{}, mapWriteError(err)
	}
	return s.GetStore(ctx, actor, storeID)
}

func (s *Service) CreateCategory(ctx context.Context, actor auth.CurrentUser, input CategoryInput) (Category, error) {
	if err := s.authorize(ctx, actor, authz.PermissionCatalogueManage, "catalogue_category", nil); err != nil {
		return Category{}, mapWriteError(err)
	}
	input.normalize()
	if input.Slug != "" {
		if err := s.checkDuplicate(ctx, &Category{}, actor.OrganizationID, uuid.Nil, "slug", input.Slug, "A category with this slug already exists"); err != nil {
			return Category{}, err
		}
	}
	if input.Name == "" || input.Slug == "" {
		return Category{}, httperror.BadRequest("Category name and slug are required")
	}
	category := Category{ID: uuid.New(), OrganizationID: actor.OrganizationID, Name: input.Name, Slug: input.Slug, SortOrder: input.SortOrder, Status: defaultString(input.Status, StatusActive)}
	return category, mapWriteError(s.db.WithContext(ctx).Create(&category).Error)
}

func (s *Service) ListCategories(ctx context.Context, actor auth.CurrentUser) ([]Category, error) {
	if err := s.authorize(ctx, actor, authz.PermissionCatalogueView, "catalogue_category", nil); err != nil {
		return nil, err
	}
	var categories []Category
	err := s.db.WithContext(ctx).Where("organization_id = ?", actor.OrganizationID).Order("sort_order ASC, name ASC").Find(&categories).Error
	return categories, err
}

func (s *Service) CreateProduct(ctx context.Context, actor auth.CurrentUser, input ProductInput) (Product, error) {
	if err := s.authorize(ctx, actor, authz.PermissionCatalogueManage, "product", nil); err != nil {
		return Product{}, mapWriteError(err)
	}
	input.normalize()
	if input.Slug != "" {
		if err := s.checkDuplicate(ctx, &Product{}, actor.OrganizationID, uuid.Nil, "slug", input.Slug, "A product with this slug already exists"); err != nil {
			return Product{}, err
		}
	}
	if err := s.validateProduct(ctx, actor.OrganizationID, input); err != nil {
		return Product{}, mapWriteError(err)
	}
	if input.Name == "" || input.Slug == "" {
		return Product{}, httperror.BadRequest("Product name and slug are required")
	}
	product := Product{
		ID:             uuid.New(),
		OrganizationID: actor.OrganizationID,
		CategoryID:     input.CategoryID,
		Name:           input.Name,
		Slug:           input.Slug,
		Description:    input.Description,
		Status:         defaultString(input.Status, "draft"),
		Metadata:       jsonObject(input.Metadata),
	}
	names := map[string]bool{}
	for index := range input.Variants {
		v := &input.Variants[index]
		if err := s.validateVariant(ctx, actor.OrganizationID, product.ID, uuid.Nil, v); err != nil {
			return Product{}, err
		}
		key := strings.ToLower(v.Name)
		if names[key] {
			return Product{}, httperror.BadRequest("Variant names must be unique within a product")
		}
		names[key] = true
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&product).Error; err != nil {
			return err
		}
		for _, variantInput := range input.Variants {
			variantInput.normalize()
			if variantInput.SKU == "" || variantInput.Name == "" || variantInput.PriceMinor < 0 {
				return httperror.BadRequest("Each variant requires sku, name, and a non-negative price")
			}
			variant := Variant{
				ID:             uuid.New(),
				OrganizationID: actor.OrganizationID,
				ProductID:      product.ID,
				SKU:            variantInput.SKU,
				Name:           variantInput.Name,
				PriceMinor:     variantInput.PriceMinor,
				Currency:       defaultString(variantInput.Currency, "NGN"),
				Status:         defaultString(variantInput.Status, StatusActive),
				Metadata:       jsonObject(variantInput.Metadata),
			}
			if err := tx.Create(&variant).Error; err != nil {
				return err
			}
		}
		for _, imageInput := range input.Images {
			imageInput.normalize()
			if imageInput.URL == "" {
				return httperror.BadRequest("Product image URL is required")
			}
			image := ProductImage{ID: uuid.New(), OrganizationID: actor.OrganizationID, ProductID: product.ID, URL: imageInput.URL, AltText: imageInput.AltText, SortOrder: imageInput.SortOrder}
			if err := tx.Create(&image).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Product{}, mapWriteError(err)
	}
	return s.GetProduct(ctx, actor, product.ID)
}

func (s *Service) ListProducts(ctx context.Context, actor auth.CurrentUser) ([]Product, error) {
	if err := s.authorize(ctx, actor, authz.PermissionCatalogueView, "product", nil); err != nil {
		return nil, err
	}
	var products []Product
	err := s.db.WithContext(ctx).
		Where("organization_id = ?", actor.OrganizationID).
		Preload("Variants").
		Preload("Images").
		Order("created_at DESC").
		Find(&products).Error
	return products, err
}

func (s *Service) GetProduct(ctx context.Context, actor auth.CurrentUser, productID uuid.UUID) (Product, error) {
	if err := s.authorize(ctx, actor, authz.PermissionCatalogueView, "product", &productID); err != nil {
		return Product{}, mapWriteError(err)
	}
	var product Product
	err := s.db.WithContext(ctx).
		Where("organization_id = ? AND id = ?", actor.OrganizationID, productID).
		Preload("Variants").
		Preload("Images").
		First(&product).Error
	return product, mapNotFound(err, "Product not found")
}

func (s *Service) GetVariant(ctx context.Context, actor auth.CurrentUser, variantID uuid.UUID) (Variant, error) {
	if err := s.authorize(ctx, actor, authz.PermissionCatalogueView, "variant", &variantID); err != nil {
		return Variant{}, mapWriteError(err)
	}
	var variant Variant
	err := s.db.WithContext(ctx).
		Where("product_variants.organization_id = ? AND product_variants.id = ?", actor.OrganizationID, variantID).
		Preload("Product").
		First(&variant).Error
	return variant, mapNotFound(err, "Variant not found")
}

func (s *Service) UpdateProduct(ctx context.Context, actor auth.CurrentUser, productID uuid.UUID, input ProductInput) (Product, error) {
	if err := s.authorize(ctx, actor, authz.PermissionCatalogueManage, "product", &productID); err != nil {
		return Product{}, mapWriteError(err)
	}
	product, err := s.GetProduct(ctx, actor, productID)
	if err != nil {
		return Product{}, mapWriteError(err)
	}
	input.normalize()
	if input.Slug != "" {
		if err := s.checkDuplicate(ctx, &Product{}, actor.OrganizationID, productID, "slug", input.Slug, "A product with this slug already exists"); err != nil {
			return Product{}, err
		}
	}
	if err := s.validateProduct(ctx, actor.OrganizationID, input); err != nil {
		return Product{}, mapWriteError(err)
	}
	updates := map[string]any{"updated_at": s.now()}
	if input.Name != "" {
		updates["name"] = input.Name
	}
	if input.Slug != "" {
		updates["slug"] = input.Slug
	}
	if input.CategoryID != nil {
		updates["category_id"] = input.CategoryID
	}
	if input.DescriptionValue != nil {
		updates["description"] = *input.DescriptionValue
	} else if input.Description != "" {
		updates["description"] = input.Description
	}
	if input.Status != "" {
		updates["status"] = input.Status
	}
	if input.Metadata != "" {
		updates["metadata"] = jsonObject(input.Metadata)
	}
	if err := s.db.WithContext(ctx).Model(&product).Updates(updates).Error; err != nil {
		return Product{}, mapWriteError(err)
	}
	return s.GetProduct(ctx, actor, productID)
}

func (s *Service) CreateVariant(ctx context.Context, actor auth.CurrentUser, productID uuid.UUID, input VariantInput) (Variant, error) {
	if err := s.authorize(ctx, actor, authz.PermissionCatalogueManage, "product", &productID); err != nil {
		return Variant{}, mapWriteError(err)
	}
	if _, err := s.GetProduct(ctx, actor, productID); err != nil {
		return Variant{}, mapWriteError(err)
	}
	if err := s.validateVariant(ctx, actor.OrganizationID, productID, uuid.Nil, &input); err != nil {
		return Variant{}, mapWriteError(err)
	}
	input.normalize()
	if input.SKU == "" || input.Name == "" || input.PriceMinor < 0 {
		return Variant{}, httperror.BadRequest("Variant sku, name, and non-negative price are required")
	}
	variant := Variant{ID: uuid.New(), OrganizationID: actor.OrganizationID, ProductID: productID, SKU: input.SKU, Name: input.Name, PriceMinor: input.PriceMinor, Currency: defaultString(input.Currency, "NGN"), Status: defaultString(input.Status, StatusActive), Metadata: jsonObject(input.Metadata)}
	return variant, mapWriteError(s.db.WithContext(ctx).Create(&variant).Error)
}

func (s *Service) UpdateVariant(ctx context.Context, actor auth.CurrentUser, variantID uuid.UUID, input VariantUpdateInput) (Variant, error) {
	if err := s.authorize(ctx, actor, authz.PermissionCatalogueManage, "variant", &variantID); err != nil {
		return Variant{}, mapWriteError(err)
	}
	var variant Variant
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", actor.OrganizationID, variantID).First(&variant).Error; err != nil {
		return Variant{}, mapNotFound(err, "Variant not found")
	}
	updates := map[string]any{"updated_at": s.now()}
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" {
			return Variant{}, httperror.BadRequest("Variant name is required")
		}
		var n int64
		if err := s.db.WithContext(ctx).Model(&Variant{}).Where("organization_id = ? AND product_id = ? AND id <> ? AND lower(name) = ?", actor.OrganizationID, variant.ProductID, variantID, strings.ToLower(name)).Count(&n).Error; err != nil {
			return Variant{}, mapWriteError(err)
		}
		if n > 0 {
			return Variant{}, httperror.BadRequest("Variant names must be unique within a product")
		}
		updates["name"] = name
	}
	if input.PriceMinor != nil {
		if *input.PriceMinor < 0 || *input.PriceMinor > 1e12 {
			return Variant{}, httperror.BadRequest("Variant price cannot be negative")
		}
		updates["price_minor"] = *input.PriceMinor
	}
	if input.Status != nil {
		status := strings.ToLower(strings.TrimSpace(*input.Status))
		if !validStatus(status) || status == "" {
			return Variant{}, httperror.BadRequest("Variant status is not valid")
		}
		updates["status"] = status
	}
	if err := s.db.WithContext(ctx).Model(&variant).Updates(updates).Error; err != nil {
		return Variant{}, mapWriteError(err)
	}
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", actor.OrganizationID, variantID).First(&variant).Error; err != nil {
		return Variant{}, mapWriteError(err)
	}
	return variant, nil
}

func (s *Service) CreateProductImage(ctx context.Context, actor auth.CurrentUser, productID uuid.UUID, input ProductImageInput) (ProductImage, error) {
	if err := s.authorize(ctx, actor, authz.PermissionCatalogueManage, "product", &productID); err != nil {
		return ProductImage{}, err
	}
	if _, err := s.GetProduct(ctx, actor, productID); err != nil {
		return ProductImage{}, err
	}
	input.normalize()
	if input.URL == "" {
		return ProductImage{}, httperror.BadRequest("Image URL is required")
	}
	image := ProductImage{ID: uuid.New(), OrganizationID: actor.OrganizationID, ProductID: productID, URL: input.URL, AltText: input.AltText, SortOrder: input.SortOrder}
	return image, s.db.WithContext(ctx).Create(&image).Error
}

func (s *Service) ListInventory(ctx context.Context, actor auth.CurrentUser, storeID *uuid.UUID) ([]InventoryLevel, error) {
	if err := s.authorize(ctx, actor, authz.PermissionInventoryView, "inventory", nil); err != nil {
		return nil, err
	}
	var rows []InventoryLevel
	query := s.db.WithContext(ctx).Where("inventory_levels.organization_id = ?", actor.OrganizationID).Preload("Variant").Preload("Variant.Product")
	if storeID != nil {
		if _, err := s.GetStore(ctx, actor, *storeID); err != nil {
			return nil, err
		}
		query = query.Where("store_id = ?", *storeID)
	} else if actor.Role.RequiresStoreScope() {
		query = query.Joins("JOIN store_user_assignments sua ON sua.organization_id = inventory_levels.organization_id AND sua.store_id = inventory_levels.store_id AND sua.user_id = ?", actor.ID)
	}
	err := query.Order("updated_at DESC").Find(&rows).Error
	return rows, err
}

func (s *Service) CheckInventory(ctx context.Context, actor auth.CurrentUser, storeID, variantID uuid.UUID, quantity int) (InventoryLevel, error) {
	if err := s.ensureStoreAccessible(ctx, actor, storeID, authz.PermissionInventoryView); err != nil {
		return InventoryLevel{}, err
	}
	if quantity <= 0 {
		return InventoryLevel{}, httperror.BadRequest("Quantity must be greater than zero")
	}
	var level InventoryLevel
	err := s.db.WithContext(ctx).
		Where("organization_id = ? AND store_id = ? AND variant_id = ?", actor.OrganizationID, storeID, variantID).
		Preload("Variant").
		Preload("Variant.Product").
		First(&level).Error
	if err != nil {
		return InventoryLevel{}, mapNotFound(err, "Inventory level not found")
	}
	if level.Available() < quantity {
		return InventoryLevel{}, httperror.BadRequest("Insufficient inventory")
	}
	return level, nil
}

func (s *Service) UpdateInventory(ctx context.Context, actor auth.CurrentUser, inventoryID uuid.UUID, input InventoryInput) (InventoryLevel, error) {
	if err := s.authorize(ctx, actor, authz.PermissionInventoryAdjust, "inventory", &inventoryID); err != nil {
		return InventoryLevel{}, err
	}
	var level InventoryLevel
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND id = ?", actor.OrganizationID, inventoryID).First(&level).Error; err != nil {
			return mapNotFound(err, "Inventory level not found")
		}
		if _, err := s.GetStore(ctx, actor, level.StoreID); err != nil {
			return err
		}
		updates := map[string]any{"updated_at": s.now(), "on_hand": level.OnHand}
		if input.SetOnHand != nil {
			if *input.SetOnHand < level.Reserved {
				return httperror.BadRequest("On-hand stock cannot be lower than reserved quantity")
			}
			updates["on_hand"] = *input.SetOnHand
		}
		if input.Adjustment != nil {
			next := level.OnHand + *input.Adjustment
			if next < level.Reserved {
				return httperror.BadRequest("Inventory adjustment would make stock unavailable")
			}
			updates["on_hand"] = next
		}
		if input.ReorderThreshold != nil {
			if *input.ReorderThreshold < 0 {
				return httperror.BadRequest("Reorder threshold cannot be negative")
			}
			updates["reorder_threshold"] = *input.ReorderThreshold
		}
		previousOnHand := level.OnHand
		if err := tx.Model(&level).Updates(updates).Error; err != nil {
			return err
		}
		metadata, err := json.Marshal(map[string]any{"store_id": level.StoreID, "variant_id": level.VariantID, "reason": input.Reason, "from": previousOnHand, "to": updates["on_hand"]})
		if err != nil {
			return err
		}
		if err := s.auditTx(tx, &actor.OrganizationID, &actor.ID, "inventory", &level.ID, "inventory_updated", string(metadata)); err != nil {
			return err
		}
		return tx.Where("organization_id = ? AND id = ?", actor.OrganizationID, inventoryID).First(&level).Error
	})
	return level, err
}

func (s *Service) UpsertInventory(ctx context.Context, actor auth.CurrentUser, input InventoryCreateInput) (InventoryLevel, error) {
	if err := s.ensureStoreAccessible(ctx, actor, input.StoreID, authz.PermissionInventoryAdjust); err != nil {
		return InventoryLevel{}, err
	}
	if input.StoreID == uuid.Nil || input.VariantID == uuid.Nil || input.OnHand < 0 || input.ReorderThreshold < 0 {
		return InventoryLevel{}, httperror.BadRequest("Store, variant, on-hand stock, and reorder threshold are required")
	}
	var variant Variant
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", actor.OrganizationID, input.VariantID).First(&variant).Error; err != nil {
		return InventoryLevel{}, mapNotFound(err, "Variant not found")
	}
	var level InventoryLevel
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND store_id = ? AND variant_id = ?", actor.OrganizationID, input.StoreID, input.VariantID).First(&level).Error
		if err == nil {
			if err := tx.Model(&level).Updates(map[string]any{"on_hand": input.OnHand, "reorder_threshold": input.ReorderThreshold, "updated_at": s.now()}).Error; err != nil {
				return err
			}
			return s.auditTx(tx, &actor.OrganizationID, &actor.ID, "inventory", &level.ID, "inventory_upserted", fmt.Sprintf(`{"store_id":%q,"variant_id":%q}`, level.StoreID, level.VariantID))
		}
		if err != gorm.ErrRecordNotFound {
			return err
		}
		level = InventoryLevel{ID: uuid.New(), OrganizationID: actor.OrganizationID, StoreID: input.StoreID, VariantID: input.VariantID, OnHand: input.OnHand, ReorderThreshold: input.ReorderThreshold}
		if err := tx.Create(&level).Error; err != nil {
			return err
		}
		return s.auditTx(tx, &actor.OrganizationID, &actor.ID, "inventory", &level.ID, "inventory_created", fmt.Sprintf(`{"store_id":%q,"variant_id":%q}`, level.StoreID, level.VariantID))
	})
	return level, err
}

func (s *Service) CreateCustomer(ctx context.Context, actor auth.CurrentUser, input CustomerInput) (Customer, error) {
	if err := s.authorize(ctx, actor, authz.PermissionCustomersManage, "customer", nil); err != nil {
		return Customer{}, err
	}
	input.normalize()
	if input.Name == "" && input.Phone == "" && input.Email == "" {
		return Customer{}, httperror.BadRequest("Customer name, phone, or email is required")
	}
	customer := Customer{ID: uuid.New(), OrganizationID: actor.OrganizationID, Name: input.Name, Phone: input.Phone, Email: input.Email, DefaultAddress: input.DefaultAddress, Metadata: jsonObject(input.Metadata)}
	return customer, s.db.WithContext(ctx).Create(&customer).Error
}

func (s *Service) FindOrCreateCustomer(ctx context.Context, actor auth.CurrentUser, input CustomerInput) (Customer, error) {
	input.normalize()
	if input.Phone == "" && input.Email == "" && input.Name == "" {
		return Customer{}, httperror.BadRequest("Customer name, phone, or email is required")
	}
	var customer Customer
	query := s.db.WithContext(ctx).Where("organization_id = ?", actor.OrganizationID)
	if input.Phone != "" {
		err := query.Where("phone = ?", input.Phone).First(&customer).Error
		if err == nil {
			return s.updateCustomerMissingFields(ctx, customer, input)
		}
		if err != gorm.ErrRecordNotFound {
			return Customer{}, err
		}
	}
	if input.Email != "" {
		err := s.db.WithContext(ctx).Where("organization_id = ? AND email = ?", actor.OrganizationID, input.Email).First(&customer).Error
		if err == nil {
			return s.updateCustomerMissingFields(ctx, customer, input)
		}
		if err != gorm.ErrRecordNotFound {
			return Customer{}, err
		}
	}
	return s.CreateCustomer(ctx, actor, input)
}

func (s *Service) updateCustomerMissingFields(ctx context.Context, customer Customer, input CustomerInput) (Customer, error) {
	updates := map[string]any{"updated_at": s.now()}
	if customer.Name == "" && input.Name != "" {
		updates["name"] = input.Name
	}
	if customer.Phone == "" && input.Phone != "" {
		updates["phone"] = input.Phone
	}
	if customer.Email == "" && input.Email != "" {
		updates["email"] = input.Email
	}
	if customer.DefaultAddress == "" && input.DefaultAddress != "" {
		updates["default_address"] = input.DefaultAddress
	}
	if len(updates) > 1 {
		if err := s.db.WithContext(ctx).Model(&customer).Updates(updates).Error; err != nil {
			return Customer{}, err
		}
		if err := s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", customer.OrganizationID, customer.ID).First(&customer).Error; err != nil {
			return Customer{}, err
		}
	}
	return customer, nil
}

func (s *Service) ListCustomers(ctx context.Context, actor auth.CurrentUser) ([]Customer, error) {
	if err := s.authorize(ctx, actor, authz.PermissionCustomersView, "customer", nil); err != nil {
		return nil, err
	}
	var customers []Customer
	err := s.db.WithContext(ctx).Where("organization_id = ?", actor.OrganizationID).Order("updated_at DESC").Find(&customers).Error
	return customers, err
}

func (s *Service) CreateCart(ctx context.Context, actor auth.CurrentUser, input CartInput) (Cart, error) {
	if input.CustomerID == uuid.Nil || input.StoreID == uuid.Nil {
		return Cart{}, httperror.BadRequest("Customer and store are required")
	}
	if _, err := s.GetStore(ctx, actor, input.StoreID); err != nil {
		return Cart{}, err
	}
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", actor.OrganizationID, input.CustomerID).First(&Customer{}).Error; err != nil {
		return Cart{}, mapNotFound(err, "Customer not found")
	}
	cart := Cart{ID: uuid.New(), OrganizationID: actor.OrganizationID, CustomerID: input.CustomerID, StoreID: input.StoreID, Status: "active", Currency: defaultString(input.Currency, "NGN")}
	return cart, s.db.WithContext(ctx).Create(&cart).Error
}

func (s *Service) GetOrCreateActiveCart(ctx context.Context, actor auth.CurrentUser, input CartInput) (Cart, error) {
	if input.CustomerID == uuid.Nil || input.StoreID == uuid.Nil {
		return Cart{}, httperror.BadRequest("Customer and store are required")
	}
	var cart Cart
	err := s.db.WithContext(ctx).Where("organization_id = ? AND customer_id = ? AND store_id = ? AND status = ?", actor.OrganizationID, input.CustomerID, input.StoreID, "active").Order("created_at DESC").First(&cart).Error
	if err == nil {
		return cart, nil
	}
	if err != gorm.ErrRecordNotFound {
		return Cart{}, err
	}
	return s.CreateCart(ctx, actor, input)
}

func (s *Service) GetCart(ctx context.Context, actor auth.CurrentUser, cartID uuid.UUID) (CartSummary, error) {
	cart, err := s.loadCart(ctx, actor, cartID)
	if err != nil {
		return CartSummary{}, err
	}
	return s.calculateCart(cart)
}

func (s *Service) AddCartItem(ctx context.Context, actor auth.CurrentUser, cartID uuid.UUID, input CartItemInput) (CartSummary, error) {
	if input.VariantID == uuid.Nil || input.Quantity <= 0 || input.Quantity > 100 {
		return CartSummary{}, httperror.BadRequest("Variant and quantity from 1 to 100 are required")
	}
	cart, err := s.loadCart(ctx, actor, cartID)
	if err != nil {
		return CartSummary{}, err
	}
	if cart.Status != "active" {
		return CartSummary{}, httperror.BadRequest("Cart is not active")
	}
	if err := s.ensureVariantAvailable(ctx, actor.OrganizationID, cart.StoreID, input.VariantID, input.Quantity); err != nil {
		return CartSummary{}, err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var item CartItem
		err := tx.Where("organization_id = ? AND cart_id = ? AND variant_id = ?", actor.OrganizationID, cartID, input.VariantID).First(&item).Error
		if err == nil {
			next := item.Quantity + input.Quantity
			if err := s.ensureVariantAvailableTx(tx, actor.OrganizationID, cart.StoreID, input.VariantID, next); err != nil {
				return err
			}
			return tx.Model(&item).Updates(map[string]any{"quantity": next, "updated_at": s.now()}).Error
		}
		if err != gorm.ErrRecordNotFound {
			return err
		}
		item = CartItem{ID: uuid.New(), OrganizationID: actor.OrganizationID, CartID: cartID, VariantID: input.VariantID, Quantity: input.Quantity}
		return tx.Create(&item).Error
	})
	if err != nil {
		return CartSummary{}, err
	}
	return s.GetCart(ctx, actor, cartID)
}

func (s *Service) UpdateCartItem(ctx context.Context, actor auth.CurrentUser, cartID, itemID uuid.UUID, input CartItemInput) (CartSummary, error) {
	if input.Quantity <= 0 || input.Quantity > 100 {
		return CartSummary{}, httperror.BadRequest("Quantity from 1 to 100 is required")
	}
	cart, err := s.loadCart(ctx, actor, cartID)
	if err != nil {
		return CartSummary{}, err
	}
	var item CartItem
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND cart_id = ? AND id = ?", actor.OrganizationID, cartID, itemID).First(&item).Error; err != nil {
		return CartSummary{}, mapNotFound(err, "Cart item not found")
	}
	if err := s.ensureVariantAvailable(ctx, actor.OrganizationID, cart.StoreID, item.VariantID, input.Quantity); err != nil {
		return CartSummary{}, err
	}
	if err := s.db.WithContext(ctx).Model(&item).Updates(map[string]any{"quantity": input.Quantity, "updated_at": s.now()}).Error; err != nil {
		return CartSummary{}, err
	}
	return s.GetCart(ctx, actor, cartID)
}

func (s *Service) RemoveCartItem(ctx context.Context, actor auth.CurrentUser, cartID, itemID uuid.UUID) (CartSummary, error) {
	if _, err := s.loadCart(ctx, actor, cartID); err != nil {
		return CartSummary{}, err
	}
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND cart_id = ? AND id = ?", actor.OrganizationID, cartID, itemID).Delete(&CartItem{}).Error; err != nil {
		return CartSummary{}, err
	}
	return s.GetCart(ctx, actor, cartID)
}

func (s *Service) ClearCart(ctx context.Context, actor auth.CurrentUser, cartID uuid.UUID) (CartSummary, error) {
	if _, err := s.loadCart(ctx, actor, cartID); err != nil {
		return CartSummary{}, err
	}
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND cart_id = ?", actor.OrganizationID, cartID).Delete(&CartItem{}).Error; err != nil {
		return CartSummary{}, err
	}
	return s.GetCart(ctx, actor, cartID)
}

func (s *Service) CreateOrder(ctx context.Context, actor auth.CurrentUser, input OrderInput) (Order, error) {
	if err := s.ensureStoreAccessible(ctx, actor, input.StoreID, authz.PermissionOrdersManage); err != nil {
		return Order{}, err
	}
	input.normalize()
	if input.StoreID == uuid.Nil || input.CustomerID == uuid.Nil {
		return Order{}, httperror.BadRequest("Store and customer are required")
	}
	if !isFulfilmentMode(input.FulfilmentType) {
		return Order{}, httperror.BadRequest("Unsupported fulfilment mode")
	}
	var created Order
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if input.IdempotencyKey != "" {
			var existing Order
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND idempotency_key = ?", actor.OrganizationID, input.IdempotencyKey).First(&existing).Error
			if err == nil {
				created = existing
				return nil
			}
			if err != gorm.ErrRecordNotFound {
				return err
			}
		}
		if err := s.ensureStoreAccessibleTx(tx, actor, input.StoreID); err != nil {
			return err
		}
		if err := tx.Where("organization_id = ? AND id = ?", actor.OrganizationID, input.CustomerID).First(&Customer{}).Error; err != nil {
			return mapNotFound(err, "Customer not found")
		}
		items := input.Items
		if input.CartID != nil {
			var cart Cart
			if err := tx.Where("organization_id = ? AND id = ? AND status = ?", actor.OrganizationID, *input.CartID, "active").First(&cart).Error; err != nil {
				return mapNotFound(err, "Active cart not found")
			}
			if cart.CustomerID != input.CustomerID || cart.StoreID != input.StoreID {
				return httperror.BadRequest("Cart customer/store does not match order")
			}
			var cartItems []CartItem
			if err := tx.Where("organization_id = ? AND cart_id = ?", actor.OrganizationID, cart.ID).Find(&cartItems).Error; err != nil {
				return err
			}
			for _, item := range cartItems {
				items = append(items, OrderItemInput{VariantID: item.VariantID, Quantity: item.Quantity})
			}
		}
		if len(items) == 0 {
			return httperror.BadRequest("Order requires at least one item")
		}
		mode, err := s.resolveStoreFulfilmentModeTx(tx, actor.OrganizationID, input.StoreID, input.FulfilmentType)
		if err != nil {
			return err
		}
		order := Order{
			ID:               uuid.New(),
			OrganizationID:   actor.OrganizationID,
			StoreID:          input.StoreID,
			CustomerID:       input.CustomerID,
			OrderNumber:      orderNumber(s.now()),
			Status:           OrderAwaitingPayment,
			FulfilmentType:   input.FulfilmentType,
			IdempotencyKey:   input.IdempotencyKey,
			DeliveryFeeMinor: mode.DeliveryFeeMinor,
			Currency:         defaultString(input.Currency, "NGN"),
			Metadata:         jsonObject(input.Metadata),
		}
		if err := tx.Create(&order).Error; err != nil {
			return err
		}
		for _, item := range items {
			if item.VariantID == uuid.Nil || item.Quantity <= 0 || item.Quantity > 100 {
				return httperror.BadRequest("Each order item requires variant and quantity from 1 to 100")
			}
			var variant Variant
			if err := tx.Preload("Product").Where("product_variants.organization_id = ? AND product_variants.id = ? AND product_variants.status = ?", actor.OrganizationID, item.VariantID, StatusActive).First(&variant).Error; err != nil {
				return mapNotFound(err, "Variant not found")
			}
			if variant.Product.Status != StatusActive {
				return httperror.BadRequest("Product is not active")
			}
			var inv InventoryLevel
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("organization_id = ? AND store_id = ? AND variant_id = ?", actor.OrganizationID, input.StoreID, item.VariantID).
				First(&inv).Error
			if err != nil {
				return mapNotFound(err, "Inventory level not found")
			}
			if inv.Available() < item.Quantity {
				return httperror.BadRequest("Insufficient inventory")
			}
			result := tx.Model(&InventoryLevel{}).
				Where("organization_id = ? AND store_id = ? AND variant_id = ? AND on_hand - reserved >= ?", actor.OrganizationID, input.StoreID, item.VariantID, item.Quantity).
				Updates(map[string]any{"on_hand": gorm.Expr("on_hand - ?", item.Quantity), "updated_at": s.now()})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return httperror.BadRequest("Insufficient inventory")
			}
			if err := tx.Where("organization_id = ? AND store_id = ? AND variant_id = ?", actor.OrganizationID, input.StoreID, item.VariantID).First(&inv).Error; err != nil {
				return err
			}
			price := variant.PriceMinor
			lineTotal, err := multiplyPrice(price, item.Quantity)
			if err != nil {
				return err
			}
			order.SubtotalMinor += lineTotal
			if order.SubtotalMinor < 0 || order.SubtotalMinor > math.MaxInt64-order.DeliveryFeeMinor {
				return httperror.BadRequest("Order total overflow")
			}
			orderItem := OrderItem{ID: uuid.New(), OrganizationID: actor.OrganizationID, OrderID: order.ID, VariantID: variant.ID, ProductName: variant.Product.Name, VariantName: variant.Name, Quantity: item.Quantity, UnitPriceMinor: price, TotalMinor: lineTotal}
			if err := tx.Create(&orderItem).Error; err != nil {
				return err
			}
		}
		order.TotalMinor = order.SubtotalMinor + order.DeliveryFeeMinor
		if err := tx.Model(&order).Updates(map[string]any{"subtotal_minor": order.SubtotalMinor, "total_minor": order.TotalMinor}).Error; err != nil {
			return err
		}
		fulfilment := Fulfilment{ID: uuid.New(), OrganizationID: actor.OrganizationID, OrderID: order.ID, Type: order.FulfilmentType, Status: "pending", RecipientName: input.RecipientName, RecipientPhone: input.RecipientPhone, DeliveryAddress: input.DeliveryAddress, Metadata: jsonObject(input.FulfilmentMetadata)}
		if err := tx.Create(&fulfilment).Error; err != nil {
			return err
		}
		if input.CartID != nil {
			if err := tx.Model(&Cart{}).Where("organization_id = ? AND id = ?", actor.OrganizationID, *input.CartID).Updates(map[string]any{"status": "converted", "updated_at": s.now()}).Error; err != nil {
				return err
			}
		}
		if err := s.recordOrderEventTx(tx, actor, order.ID, "", order.Status, "order_created", input.IdempotencyKey, ""); err != nil {
			return err
		}
		orderID := order.ID
		if err := s.recordCommerceEventTx(tx, actor, commerceEventRecord{
			EventType:      CommerceEventOrderCreated,
			Source:         input.Source,
			ResourceType:   "order",
			ResourceID:     order.ID,
			OrderID:        &orderID,
			IdempotencyKey: "order.created:" + order.ID.String(),
			Metadata:       map[string]any{"status": order.Status, "store_id": order.StoreID.String(), "customer_id": order.CustomerID.String()},
		}); err != nil {
			return err
		}
		fulfilmentID := fulfilment.ID
		if err := s.recordCommerceEventTx(tx, actor, commerceEventRecord{
			EventType:      CommerceEventFulfilmentCreated,
			Source:         input.Source,
			ResourceType:   "fulfilment",
			ResourceID:     fulfilment.ID,
			OrderID:        &orderID,
			FulfilmentID:   &fulfilmentID,
			IdempotencyKey: "fulfilment.created:" + order.ID.String(),
			Metadata:       map[string]any{"status": fulfilment.Status, "type": fulfilment.Type},
		}); err != nil {
			return err
		}
		created = order
		return nil
	})
	if err != nil {
		if input.IdempotencyKey != "" {
			var existing Order
			if findErr := s.db.WithContext(ctx).Where("organization_id = ? AND idempotency_key = ?", actor.OrganizationID, input.IdempotencyKey).First(&existing).Error; findErr == nil {
				return s.GetOrder(ctx, actor, existing.ID)
			}
		}
		return Order{}, err
	}
	return s.GetOrder(ctx, actor, created.ID)
}

func (s *Service) ListOrders(ctx context.Context, actor auth.CurrentUser, filter OrderFilter) ([]Order, error) {
	var orders []Order
	query := s.db.WithContext(ctx).Where("orders.organization_id = ?", actor.OrganizationID).Preload("Items").Preload("Customer").Preload("Store").Order("orders.created_at DESC")
	if filter.StoreID != nil {
		if _, err := s.GetStore(ctx, actor, *filter.StoreID); err != nil {
			return nil, err
		}
		query = query.Where("orders.store_id = ?", *filter.StoreID)
	} else if actor.Role.RequiresStoreScope() {
		query = query.Joins("JOIN store_user_assignments sua ON sua.organization_id = orders.organization_id AND sua.store_id = orders.store_id AND sua.user_id = ?", actor.ID)
	}
	if filter.Status != "" {
		query = query.Where("orders.status = ?", strings.TrimSpace(filter.Status))
	}
	return orders, query.Find(&orders).Error
}

func (s *Service) ListCustomerOrders(ctx context.Context, actor auth.CurrentUser, customerID uuid.UUID) ([]Order, error) {
	if err := s.authorize(ctx, actor, authz.PermissionOrdersView, "order", nil); err != nil {
		return nil, err
	}
	if customerID == uuid.Nil {
		return nil, httperror.BadRequest("Customer is required")
	}
	var orders []Order
	query := s.db.WithContext(ctx).
		Where("orders.organization_id = ? AND orders.customer_id = ?", actor.OrganizationID, customerID).
		Preload("Items").
		Preload("Customer").
		Preload("Store").
		Order("orders.created_at DESC").
		Limit(20)
	if actor.Role.RequiresStoreScope() {
		query = query.Joins("JOIN store_user_assignments sua ON sua.organization_id = orders.organization_id AND sua.store_id = orders.store_id AND sua.user_id = ?", actor.ID)
	}
	err := query.Find(&orders).Error
	return orders, err
}

func (s *Service) GetOrder(ctx context.Context, actor auth.CurrentUser, orderID uuid.UUID) (Order, error) {
	if err := s.authorize(ctx, actor, authz.PermissionOrdersView, "order", &orderID); err != nil {
		return Order{}, err
	}
	var order Order
	query := s.db.WithContext(ctx).Where("orders.organization_id = ? AND orders.id = ?", actor.OrganizationID, orderID).Preload("Items").Preload("Customer").Preload("Store")
	if actor.Role.RequiresStoreScope() {
		query = query.Joins("JOIN store_user_assignments sua ON sua.organization_id = orders.organization_id AND sua.store_id = orders.store_id AND sua.user_id = ?", actor.ID)
	}
	err := query.First(&order).Error
	return order, mapNotFound(err, "Order not found")
}

func (s *Service) TransitionOrder(ctx context.Context, actor auth.CurrentUser, orderID uuid.UUID, input TransitionInput) (Order, error) {
	permission := authz.PermissionOrdersManage
	if input.Status == OrderCancelled {
		permission = authz.PermissionOrdersCancel
	}
	if err := s.authorize(ctx, actor, permission, "order", &orderID); err != nil {
		return Order{}, err
	}
	input.Status = strings.TrimSpace(input.Status)
	if input.Status == "" {
		return Order{}, httperror.BadRequest("Target status is required")
	}
	if s.controlledBeta && input.Status == OrderPaid {
		return Order{}, httperror.BadRequest("Only provider verification can mark an order paid")
	}

	var order Order
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("orders.organization_id = ? AND orders.id = ?", actor.OrganizationID, orderID)
		if actor.Role.RequiresStoreScope() {
			query = query.Joins("JOIN store_user_assignments sua ON sua.organization_id = orders.organization_id AND sua.store_id = orders.store_id AND sua.user_id = ?", actor.ID)
		}
		if err := query.First(&order).Error; err != nil {
			return mapNotFound(err, "Order not found")
		}
		if input.IdempotencyKey != "" {
			var existing OrderEvent
			err := tx.Where("organization_id = ? AND order_id = ? AND idempotency_key = ?", actor.OrganizationID, order.ID, input.IdempotencyKey).First(&existing).Error
			if err == nil {
				return nil
			}
			if err != gorm.ErrRecordNotFound {
				return err
			}
		}
		if order.Status == input.Status {
			return nil
		}
		if input.Status == OrderCancelled && order.Status != OrderAwaitingPayment {
			return httperror.BadRequest("Paid or fulfilled orders require manual review before cancellation")
		}
		if !canTransition(order.Status, input.Status) {
			return httperror.BadRequest("Invalid order status transition")
		}
		from := order.Status
		if err := tx.Model(&order).Updates(map[string]any{"status": input.Status, "updated_at": s.now()}).Error; err != nil {
			return err
		}
		if err := s.syncFulfilmentForOrderTransitionTx(tx, actor, order.ID, input.Status, input.IdempotencyKey, input.Source); err != nil {
			return err
		}
		if input.Status == OrderCancelled {
			if err := s.restoreInventoryForOrderTx(tx, actor.OrganizationID, order.ID); err != nil {
				return err
			}
		}
		if err := s.recordOrderEventTx(tx, actor, order.ID, from, input.Status, "order_transition", input.IdempotencyKey, input.Reason); err != nil {
			return err
		}
		orderID := order.ID
		if err := s.recordCommerceEventTx(tx, actor, commerceEventRecord{
			EventType:      commerceOrderTransitionEventType(input.Status),
			Source:         input.Source,
			ResourceType:   "order",
			ResourceID:     order.ID,
			OrderID:        &orderID,
			IdempotencyKey: "order.transition:" + order.ID.String() + ":" + input.Status + ":" + input.IdempotencyKey,
			Metadata:       map[string]any{"from": from, "to": input.Status, "reason": input.Reason},
		}); err != nil {
			return err
		}
		if err := s.auditTx(tx, &actor.OrganizationID, &actor.ID, "order", &order.ID, "order_transition", fmt.Sprintf(`{"from":%q,"to":%q}`, from, input.Status)); err != nil {
			return err
		}
		return s.recordOrderNotificationTx(tx, actor.OrganizationID, order.ID, "order_"+input.Status, s.orderTransitionNotificationMessageTx(tx, actor.OrganizationID, order.ID, input.Status))
	})
	if err != nil {
		return Order{}, err
	}
	return s.GetOrder(ctx, actor, orderID)
}

func (s *Service) InitializePayment(ctx context.Context, actor auth.CurrentUser, input PaymentInput) (Payment, error) {
	if input.OrderID == uuid.Nil || input.IdempotencyKey == "" {
		return Payment{}, httperror.BadRequest("Order and idempotency key are required")
	}
	order, err := s.GetOrder(ctx, actor, input.OrderID)
	if err != nil {
		return Payment{}, err
	}
	if order.Status != OrderAwaitingPayment {
		return Payment{}, httperror.BadRequest("Payment can only be initialized for orders awaiting payment")
	}
	providerName := defaultString(strings.ToLower(strings.TrimSpace(input.Provider)), s.paymentProvider.Name())
	provider, err := s.resolveUsablePaymentProvider(ctx, actor.OrganizationID, providerName)
	if err != nil {
		return Payment{}, err
	}
	if provider == nil {
		return Payment{}, httperror.BadRequest("Payment provider is not configured")
	}
	var payment Payment
	reserved := false
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND id = ?", actor.OrganizationID, order.ID).First(&current).Error; err != nil {
			return err
		}
		if current.Status != OrderAwaitingPayment {
			return httperror.BadRequest("Payment can only be initialized for orders awaiting payment")
		}
		query := tx.Where("organization_id = ? AND order_id = ? AND provider = ?", actor.OrganizationID, current.ID, providerName)
		// A beta order has one Paystack checkout, even if a caller changes its retry key.
		if !s.controlledBeta {
			query = query.Where("idempotency_key = ?", input.IdempotencyKey)
		}
		if err := query.First(&payment).Error; err == nil {
			return nil
		} else if err != gorm.ErrRecordNotFound {
			return err
		}
		payment = Payment{ID: uuid.New(), OrganizationID: actor.OrganizationID, OrderID: current.ID, Provider: providerName, Reference: "zc_" + uuid.NewString(), Status: PaymentPending, AmountMinor: current.TotalMinor, Currency: current.Currency, IdempotencyKey: input.IdempotencyKey, Metadata: "{}"}
		reserved = true
		return tx.Create(&payment).Error
	})
	if err != nil {
		return Payment{}, err
	}
	if !reserved {
		if s.controlledBeta && jsonMap(payment.Metadata)["paystack_test_mode"] != true {
			return Payment{}, httperror.Conflict("Existing checkout has no test-mode attestation")
		}

		if payment.AuthorizationURL == "" {
			return Payment{}, httperror.Conflict("Checkout initialization is pending or needs reconciliation")
		}
		return payment, nil
	}
	if providerName == "paystack" && s.paystackReturnURL != "" {
		input.CallbackURL = s.paystackReturnURL
	}
	init, err := provider.Initialize(ctx, PaymentInitializeRequest{Reference: payment.Reference, Email: input.Email, AmountMinor: payment.AmountMinor, Currency: payment.Currency, CallbackURL: input.CallbackURL, Metadata: map[string]string{"organization_id": actor.OrganizationID.String(), "order_id": order.ID.String(), "order_number": order.OrderNumber, "customer_id": order.CustomerID.String()}})
	if errors.Is(err, errPaystackCheckoutRejected) {
		// Delete only this attempt's unused reservation so a corrected request
		// can initialize a checkout with the same idempotency key.
		release := s.db.WithContext(context.WithoutCancel(ctx)).Where(
			"organization_id = ? AND id = ? AND status = ? AND authorization_url = ?",
			payment.OrganizationID, payment.ID, PaymentPending, "",
		).Delete(&Payment{})
		if release.Error != nil {
			return Payment{}, release.Error
		}
		if release.RowsAffected != 0 {
			if errors.Is(err, errPaystackEmailRejected) {
				return Payment{}, httperror.New(400, CheckoutEmailRejected, "Paystack rejected the receipt email address.")
			}
			return Payment{}, httperror.BadRequest("Paystack rejected the checkout details. Check them and retry.")
		}
	}
	if err != nil || init.Reference != payment.Reference || strings.TrimSpace(init.AuthorizationURL) == "" {
		// Keep the reservation when the provider outcome is uncertain. A retry
		// must never open a second remote checkout.
		return Payment{}, httperror.New(502, "CHECKOUT_UNCONFIRMED", "Checkout could not be confirmed and needs reconciliation")
	}
	metadata := jsonObject(init.ProviderMetadata)
	if s.controlledBeta {
		// Paystack does not currently return metadata on initialization.
		metadata = `{"paystack_test_mode":true}`
	}
	err = s.db.WithContext(ctx).Model(&Payment{}).Where("organization_id = ? AND id = ?", payment.OrganizationID, payment.ID).
		Updates(map[string]any{"authorization_url": init.AuthorizationURL, "metadata": metadata}).Error
	if err != nil {
		return Payment{}, err
	}
	err = s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", payment.OrganizationID, payment.ID).First(&payment).Error
	return payment, err
}

func (s *Service) VerifyPayment(ctx context.Context, actor auth.CurrentUser, input PaymentVerifyInput) (Payment, error) {
	if input.Reference == "" {
		return Payment{}, httperror.BadRequest("Payment reference is required")
	}
	var payment Payment
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND reference = ?", actor.OrganizationID, input.Reference).First(&payment).Error; err != nil {
			return mapNotFound(err, "Payment not found")
		}
		if actor.Role.RequiresStoreScope() {
			var count int64
			query := s.storeScopedQuery(tx.Table("orders"), actor, "orders", "store_id")
			if err := query.Where("orders.organization_id = ? AND orders.id = ?", actor.OrganizationID, payment.OrderID).Count(&count).Error; err != nil {
				return err
			}
			if count != 1 {
				return httperror.NotFound("Payment not found")
			}
		}

		if payment.Status == PaymentPaid {
			return nil
		}
		provider, err := s.resolveUsablePaymentProvider(ctx, actor.OrganizationID, payment.Provider)
		if err != nil {
			return err
		}
		if provider == nil {
			return httperror.BadRequest("Payment provider is not configured")
		}
		verification, err := provider.Verify(ctx, payment.Reference)
		if err != nil {
			return err
		}
		if !verification.Paid {
			return httperror.BadRequest("Payment is not paid")
		}
		if err := verifyPaymentMatches(payment, verification); err != nil {
			return err
		}
		now := s.now()
		if err := tx.Model(&payment).Updates(map[string]any{"status": PaymentPaid, "verified_at": &now, "updated_at": now}).Error; err != nil {
			return err
		}
		var order Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND id = ?", actor.OrganizationID, payment.OrderID).First(&order).Error; err != nil {
			return err
		}
		if order.Status == OrderAwaitingPayment {
			if err := tx.Model(&order).Updates(map[string]any{"status": OrderPaid, "updated_at": now}).Error; err != nil {
				return err
			}
			if err := s.recordOrderEventTx(tx, actor, order.ID, OrderAwaitingPayment, OrderPaid, "payment_verified", "payment:"+payment.Reference, ""); err != nil {
				return err
			}
			orderID := order.ID
			paymentID := payment.ID
			if err := s.recordCommerceEventTx(tx, actor, commerceEventRecord{
				EventType:      CommerceEventPaymentConfirmed,
				Source:         input.Source,
				ResourceType:   "payment",
				ResourceID:     payment.ID,
				OrderID:        &orderID,
				PaymentID:      &paymentID,
				IdempotencyKey: "payment.confirmed:" + payment.Reference,
				Metadata:       map[string]any{"reference": payment.Reference, "provider": payment.Provider, "order_status": OrderPaid},
			}); err != nil {
				return err
			}
			if err := s.recordOrderNotificationTx(tx, actor.OrganizationID, order.ID, "payment_confirmed", s.paymentConfirmedNotificationMessageTx(tx, actor.OrganizationID, order.ID)); err != nil {
				return err
			}
		}
		return tx.Where("organization_id = ? AND id = ?", actor.OrganizationID, payment.ID).First(&payment).Error
	})
	if err == nil {
		s.fireAfterPaymentPaid(ctx, actor.OrganizationID, payment.OrderID)
	}
	return payment, err
}

func (s *Service) ReconcilePayment(ctx context.Context, actor auth.CurrentUser, paymentID uuid.UUID) (PaymentReconciliation, error) {
	if paymentID == uuid.Nil {
		return PaymentReconciliation{}, httperror.BadRequest("Payment is required")
	}
	var reconciliation PaymentReconciliation
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var payment Payment
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND id = ?", actor.OrganizationID, paymentID).First(&payment).Error; err != nil {
			return mapNotFound(err, "Payment not found")
		}
		provider, err := s.resolveUsablePaymentProvider(ctx, actor.OrganizationID, payment.Provider)
		if err != nil {
			return err
		}
		if provider == nil {
			return httperror.BadRequest("Payment provider is not configured")
		}
		verification, err := provider.Verify(ctx, payment.Reference)
		if err != nil {
			return err
		}
		status := "matched"
		action := "none"
		discrepancy := ""
		if err := verifyPaymentMatches(payment, verification); err != nil {
			status = "review_required"
			discrepancy = err.Error()
		} else if payment.Status != PaymentPaid && verification.Paid {
			now := s.now()
			if err := tx.Model(&payment).Updates(map[string]any{"status": PaymentPaid, "verified_at": &now, "updated_at": now}).Error; err != nil {
				return err
			}
			var order Order
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND id = ?", payment.OrganizationID, payment.OrderID).First(&order).Error; err != nil {
				return err
			}
			if order.Status == OrderAwaitingPayment {
				if err := tx.Model(&order).Updates(map[string]any{"status": OrderPaid, "updated_at": now}).Error; err != nil {
					return err
				}
				if err := s.recordOrderEventTx(tx, actor, order.ID, OrderAwaitingPayment, OrderPaid, "payment_reconciled", "payment-reconcile:"+payment.Reference, ""); err != nil {
					return err
				}
				orderID := order.ID
				paymentID := payment.ID
				if err := s.recordCommerceEventTx(tx, actor, commerceEventRecord{
					EventType:      CommerceEventPaymentConfirmed,
					Source:         CommerceEventSourceSystem,
					ResourceType:   "payment",
					ResourceID:     payment.ID,
					OrderID:        &orderID,
					PaymentID:      &paymentID,
					IdempotencyKey: "payment.confirmed:" + payment.Reference,
					Metadata:       map[string]any{"reference": payment.Reference, "provider": payment.Provider, "order_status": OrderPaid, "reconciliation": true},
				}); err != nil {
					return err
				}
				if err := s.recordOrderNotificationTx(tx, actor.OrganizationID, order.ID, "payment_confirmed", s.paymentConfirmedNotificationMessageTx(tx, actor.OrganizationID, order.ID)); err != nil {
					return err
				}
			}
			status = "auto_reconciled"
			action = "marked_paid"
		} else if payment.Status == PaymentPaid && !verification.Paid {
			status = "review_required"
			discrepancy = "internal payment is paid but provider is not paid"
		}
		reconciliation = PaymentReconciliation{ID: uuid.New(), OrganizationID: actor.OrganizationID, PaymentID: payment.ID, Provider: payment.Provider, Reference: payment.Reference, InternalStatus: payment.Status, ProviderStatus: defaultString(verification.Status, boolPaymentStatus(verification.Paid)), Status: status, ActionTaken: action, Discrepancy: discrepancy, Metadata: jsonObject(verification.ProviderMetadata)}
		if err := tx.Create(&reconciliation).Error; err != nil {
			return err
		}
		return s.auditTx(tx, &actor.OrganizationID, &actor.ID, "payment", &payment.ID, "payment_reconciled", fmt.Sprintf(`{"status":%q,"action":%q}`, status, action))
	})
	return reconciliation, err
}

func (s *Service) ListPayments(ctx context.Context, actor auth.CurrentUser) ([]Payment, error) {
	if err := s.authorize(ctx, actor, authz.PermissionPaymentsView, "payment", nil); err != nil {
		return nil, err
	}
	var payments []Payment
	err := s.db.WithContext(ctx).Where("organization_id = ?", actor.OrganizationID).Order("created_at DESC").Find(&payments).Error
	return payments, err
}

func (s *Service) GetPaymentByReference(ctx context.Context, actor auth.CurrentUser, reference string) (Payment, error) {
	if err := s.authorize(ctx, actor, authz.PermissionPaymentsView, "payment", nil); err != nil {
		return Payment{}, err
	}
	var payment Payment
	err := s.db.WithContext(ctx).Where("organization_id = ? AND reference = ?", actor.OrganizationID, strings.TrimSpace(reference)).First(&payment).Error
	return payment, mapNotFound(err, "Payment not found")
}

func (s *Service) resolvePaymentProvider(ctx context.Context, organizationID uuid.UUID, providerName string) (PaymentProvider, error) {
	providerName = strings.ToLower(strings.TrimSpace(providerName))
	if providerName == "paystack" && s.paymentSecretStore != nil {
		secret, err := s.paymentSecretStore.GetSecret(ctx, organizationID, "paystack", "secret_key")
		if err == nil && strings.TrimSpace(secret) != "" {
			return s.paystackProviderFactory(secret), nil
		}
		if err != nil && err != gorm.ErrRecordNotFound {
			return nil, err
		}
	}
	if s.paymentProvider != nil && providerName == s.paymentProvider.Name() {
		return s.paymentProvider, nil
	}
	return nil, nil
}

func (s *Service) resolveUsablePaymentProvider(ctx context.Context, organizationID uuid.UUID, providerName string) (PaymentProvider, error) {
	provider, err := s.resolvePaymentProvider(ctx, organizationID, providerName)
	if err != nil || provider == nil {
		return provider, err
	}
	if s.controlledBeta {
		paystack, ok := provider.(*PaystackProvider)
		if !ok || !strings.HasPrefix(strings.TrimSpace(paystack.secretKey), "sk_test_") {
			return nil, httperror.BadRequest("The controlled beta requires a Paystack test-mode credential")
		}
	}

	if paystack, ok := provider.(*PaystackProvider); ok && strings.TrimSpace(paystack.secretKey) == "" {
		return nil, nil
	}
	return provider, nil
}

// The controlled Meta Flow pilot must never initialize a live transaction.
// Resolve the tenant credential through the same boundary as normal payments.
func (s *Service) RequireSandboxPaymentProvider(ctx context.Context, organizationID uuid.UUID, providerName string) error {
	provider, err := s.resolveUsablePaymentProvider(ctx, organizationID, providerName)
	if err != nil || provider == nil {
		return httperror.BadRequest("A test payment provider is required for the Flow pilot")
	}
	if paystack, ok := provider.(*PaystackProvider); ok && !strings.HasPrefix(paystack.secretKey, "sk_test_") {
		return httperror.BadRequest("The Flow pilot requires a Paystack test-mode credential")
	}
	return nil
}

func (s *Service) GetFulfilment(ctx context.Context, actor auth.CurrentUser, orderID uuid.UUID) (Fulfilment, error) {
	if _, err := s.GetOrder(ctx, actor, orderID); err != nil {
		return Fulfilment{}, err
	}
	var fulfilment Fulfilment
	err := s.db.WithContext(ctx).Where("organization_id = ? AND order_id = ?", actor.OrganizationID, orderID).First(&fulfilment).Error
	return fulfilment, mapNotFound(err, "Fulfilment not found")
}

func (s *Service) UpdateFulfilment(ctx context.Context, actor auth.CurrentUser, orderID uuid.UUID, input FulfilmentInput) (Fulfilment, error) {
	if err := s.authorize(ctx, actor, authz.PermissionOrdersManage, "order", &orderID); err != nil {
		return Fulfilment{}, err
	}
	order, err := s.GetOrder(ctx, actor, orderID)
	if err != nil {
		return Fulfilment{}, err
	}
	fulfilment, err := s.GetFulfilment(ctx, actor, orderID)
	if err != nil {
		return Fulfilment{}, err
	}
	if input.Status != "" && input.Status != fulfilment.Status && !canFulfilmentTransition(fulfilment.Type, fulfilment.Status, input.Status) {
		return Fulfilment{}, httperror.BadRequest("Invalid fulfilment status transition")
	}
	if input.Status != "" && input.Status != fulfilment.Status {
		targetOrderStatus := orderStatusForFulfilmentStatus(input.Status)
		if targetOrderStatus == "" {
			return Fulfilment{}, httperror.BadRequest("Invalid fulfilment status transition")
		}
		if order.Status != targetOrderStatus {
			idempotencyKey := strings.TrimSpace(input.IdempotencyKey)
			if idempotencyKey == "" {
				idempotencyKey = "fulfilment:" + fulfilment.ID.String() + ":" + input.Status
			}
			if _, err := s.TransitionOrder(ctx, actor, orderID, TransitionInput{Status: targetOrderStatus, IdempotencyKey: idempotencyKey, Source: input.Source}); err != nil {
				return Fulfilment{}, err
			}
			fulfilment, err = s.GetFulfilment(ctx, actor, orderID)
			if err != nil {
				return Fulfilment{}, err
			}
		}
	}
	previousStatus := fulfilment.Status
	updates := map[string]any{"updated_at": s.now()}
	if input.Status != "" {
		updates["status"] = input.Status
	}
	if input.RecipientName != "" {
		updates["recipient_name"] = input.RecipientName
	}
	if input.RecipientPhone != "" {
		updates["recipient_phone"] = input.RecipientPhone
	}
	if input.DeliveryAddress != "" {
		updates["delivery_address"] = input.DeliveryAddress
	}
	if input.Metadata != "" {
		updates["metadata"] = jsonObject(input.Metadata)
	}
	if err := s.db.WithContext(ctx).Model(&fulfilment).Updates(updates).Error; err != nil {
		return Fulfilment{}, err
	}
	if input.Status != "" && input.Status != previousStatus {
		_ = s.auditTx(s.db.WithContext(ctx), &actor.OrganizationID, &actor.ID, "fulfilment", &fulfilment.ID, "fulfilment_transition", fmt.Sprintf(`{"from":%q,"to":%q}`, previousStatus, input.Status))
		linkedOrderID := orderID
		fulfilmentID := fulfilment.ID
		if err := s.recordCommerceEventTx(s.db.WithContext(ctx), actor, commerceEventRecord{
			EventType:      CommerceEventFulfilmentStatusChanged,
			Source:         input.Source,
			ResourceType:   "fulfilment",
			ResourceID:     fulfilment.ID,
			OrderID:        &linkedOrderID,
			FulfilmentID:   &fulfilmentID,
			IdempotencyKey: "fulfilment.transition:" + fulfilment.ID.String() + ":" + input.IdempotencyKey + ":" + input.Status,
			Metadata:       map[string]any{"from": previousStatus, "to": input.Status},
		}); err != nil {
			return Fulfilment{}, err
		}
	}
	return s.GetFulfilment(ctx, actor, orderID)
}

func (s *Service) CreateChannel(ctx context.Context, actor auth.CurrentUser, input ChannelInput) (Channel, error) {
	if err := s.authorize(ctx, actor, authz.PermissionChannelsManage, "channel", nil); err != nil {
		return Channel{}, err
	}
	input.normalize()
	if s.controlledBeta && input.Provider != "whatsapp" {
		return Channel{}, httperror.Forbidden("Only WhatsApp is enabled in the controlled beta")
	}

	if input.Provider == "" || input.DisplayName == "" {
		return Channel{}, httperror.BadRequest("Channel provider and display name are required")
	}
	channel := Channel{ID: uuid.New(), OrganizationID: actor.OrganizationID, Provider: input.Provider, DisplayName: input.DisplayName, PhoneNumberID: input.PhoneNumberID, DisplayNumber: input.DisplayNumber, Status: defaultString(input.Status, "draft"), Config: jsonObject(input.Config), SecretConfig: jsonObject(input.SecretConfig)}
	err := mapChannelNumberConflict(s.db.WithContext(ctx).Create(&channel).Error)
	if err == nil {
		_ = s.auditTx(s.db.WithContext(ctx), &actor.OrganizationID, &actor.ID, "channel", &channel.ID, "channel_created", fmt.Sprintf(`{"provider":%q}`, channel.Provider))
	}
	return channel, err
}

func (s *Service) ListChannels(ctx context.Context, actor auth.CurrentUser) ([]Channel, error) {
	if err := s.authorize(ctx, actor, authz.PermissionChannelsView, "channel", nil); err != nil {
		return nil, err
	}
	var channels []Channel
	err := s.db.WithContext(ctx).Where("organization_id = ?", actor.OrganizationID).Order("created_at DESC").Find(&channels).Error
	return channels, err
}

func (s *Service) UpdateChannel(ctx context.Context, actor auth.CurrentUser, channelID uuid.UUID, input ChannelInput) (Channel, error) {
	if err := s.authorize(ctx, actor, authz.PermissionChannelsManage, "channel", &channelID); err != nil {
		return Channel{}, err
	}
	var channel Channel
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", actor.OrganizationID, channelID).First(&channel).Error; err != nil {
		return Channel{}, mapNotFound(err, "Channel not found")
	}
	input.normalize()
	updates := map[string]any{"updated_at": s.now()}
	if input.DisplayName != "" {
		updates["display_name"] = input.DisplayName
	}
	if input.PhoneNumberID != "" {
		updates["phone_number_id"] = input.PhoneNumberID
	}
	if input.DisplayNumber != "" {
		updates["display_number"] = input.DisplayNumber
	}
	if input.Status != "" {
		updates["status"] = input.Status
	}
	if input.Config != "" {
		updates["config"] = jsonObject(input.Config)
	}
	if strings.TrimSpace(input.SecretConfig) != "" {
		secrets := jsonMap(channel.SecretConfig)
		for key, value := range jsonMap(input.SecretConfig) {
			// Secret updates are partial. Empty form fields mean "keep the
			// existing value", so rotating one credential cannot erase another.
			if stringFromAny(value) != "" {
				secrets[key] = value
			}
		}
		updates["secret_config"] = jsonValue(secrets)
	}
	if err := s.db.WithContext(ctx).Model(&channel).Updates(updates).Error; err != nil {
		return Channel{}, mapChannelNumberConflict(err)
	}
	_ = s.auditTx(s.db.WithContext(ctx), &actor.OrganizationID, &actor.ID, "channel", &channel.ID, "channel_updated", fmt.Sprintf(`{"provider":%q}`, channel.Provider))
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", actor.OrganizationID, channelID).First(&channel).Error; err != nil {
		return Channel{}, err
	}
	return channel, nil
}

func (s *Service) TestChannel(ctx context.Context, actor auth.CurrentUser, channelID uuid.UUID) (map[string]any, error) {
	if err := s.authorize(ctx, actor, authz.PermissionChannelsManage, "channel", &channelID); err != nil {
		return nil, err
	}
	var channel Channel
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", actor.OrganizationID, channelID).First(&channel).Error; err != nil {
		return nil, mapNotFound(err, "Channel not found")
	}
	issues := []string{}
	if channel.Provider != "whatsapp" {
		issues = append(issues, "Only WhatsApp channel testing is currently supported.")
	}
	if strings.TrimSpace(channel.PhoneNumberID) == "" {
		issues = append(issues, "Phone number ID is missing.")
	}
	if strings.TrimSpace(channel.DisplayNumber) == "" {
		issues = append(issues, "Display number is missing.")
	}
	config := jsonMap(channel.Config)
	secrets := jsonMap(channel.SecretConfig)
	if stringFromAny(config["verify_token"]) == "" && stringFromAny(secrets["verify_token"]) == "" {
		issues = append(issues, "Webhook verify token is missing.")
	}
	if stringFromAny(config["bot_id"]) == "" {
		issues = append(issues, "Published bot association is missing.")
	}
	if stringFromAny(secrets["access_token"]) == "" {
		issues = append(issues, "WhatsApp access token is missing.")
	}
	if stringFromAny(secrets["app_secret"]) == "" {
		issues = append(issues, "Meta app secret is missing.")
	}
	status := "ok"
	if len(issues) > 0 {
		status = "needs_attention"
	}
	_ = s.auditTx(s.db.WithContext(ctx), &actor.OrganizationID, &actor.ID, "channel", &channel.ID, "channel_tested", fmt.Sprintf(`{"status":%q}`, status))
	return map[string]any{"status": status, "issues": issues, "provider": channel.Provider, "display_number": channel.DisplayNumber}, nil
}

// DisconnectChannel takes a channel offline and releases its provider phone
// number. The number is globally unique across workspaces, so holding on to it
// after disconnecting would permanently block reconnecting it anywhere else.
func (s *Service) DisconnectChannel(ctx context.Context, actor auth.CurrentUser, channelID uuid.UUID) (Channel, error) {
	if !actor.Role.CanManageOrganization() {
		return Channel{}, httperror.Forbidden("You cannot manage channels")
	}
	var channel Channel
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", actor.OrganizationID, channelID).First(&channel).Error; err != nil {
		return Channel{}, mapNotFound(err, "Channel not found")
	}
	if err := s.db.WithContext(ctx).Model(&channel).Updates(map[string]any{
		"status": ChannelStatusDisabled, "phone_number_id": "", "updated_at": s.now(),
	}).Error; err != nil {
		return Channel{}, err
	}
	_ = s.auditTx(s.db.WithContext(ctx), &actor.OrganizationID, &actor.ID, "channel", &channel.ID, "channel_disconnected", fmt.Sprintf(`{"provider":%q}`, channel.Provider))
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", actor.OrganizationID, channelID).First(&channel).Error; err != nil {
		return Channel{}, err
	}
	return channel, nil
}

// mapChannelNumberConflict turns the global (provider, phone_number_id) unique
// violation into an actionable message. Without this the owner UI reports an
// opaque failure and the credentials look like they saved when they did not.
func mapChannelNumberConflict(err error) error {
	if err == nil {
		return nil
	}
	text := strings.ToLower(err.Error())
	if strings.Contains(text, "idx_channels_provider_phone") ||
		(strings.Contains(text, "phone_number_id") && (strings.Contains(text, "duplicate key") || strings.Contains(text, "unique constraint"))) {
		return httperror.Conflict("That WhatsApp number is already connected to another workspace. Disconnect it there first, then connect it here.")
	}
	return err
}

func (s *Service) ListPaymentConfigurations(ctx context.Context, actor auth.CurrentUser) ([]PaymentConfiguration, error) {
	if err := s.authorize(ctx, actor, authz.PermissionPaymentsView, "payment_configuration", nil); err != nil {
		return nil, err
	}
	var configs []PaymentConfiguration
	if err := s.db.WithContext(ctx).Where("organization_id = ?", actor.OrganizationID).Order("provider ASC").Find(&configs).Error; err != nil {
		return nil, err
	}
	return s.annotatePaymentConfigurations(ctx, configs), nil
}

func (s *Service) UpsertPaymentConfiguration(ctx context.Context, actor auth.CurrentUser, input PaymentConfigurationInput) (PaymentConfiguration, error) {
	if err := s.authorize(ctx, actor, authz.PermissionPaymentsManage, "payment_configuration", nil); err != nil {
		return PaymentConfiguration{}, err
	}
	input.normalize()
	if input.Provider == "" {
		return PaymentConfiguration{}, httperror.BadRequest("Payment provider is required")
	}
	secretConfig := jsonMap(input.SecretConfig)
	if rawSecret := stringFromAny(secretConfig["secret_key"]); rawSecret != "" {
		if s.controlledBeta && (input.Provider != "paystack" || !strings.HasPrefix(strings.TrimSpace(rawSecret), "sk_test_")) {
			return PaymentConfiguration{}, httperror.BadRequest("The controlled beta requires a Paystack test-mode credential")
		}

		if s.paymentSecretStore == nil {
			return PaymentConfiguration{}, httperror.BadRequest("Secure payment secret storage is not configured")
		}
		if err := s.paymentSecretStore.SaveSecret(ctx, actor.OrganizationID, input.Provider, "secret_key", rawSecret); err != nil {
			return PaymentConfiguration{}, err
		}
		if input.SecretSource == "" {
			input.SecretSource = "merchant_secret"
		}
	}
	config := PaymentConfiguration{ID: uuid.New(), OrganizationID: actor.OrganizationID, Provider: input.Provider, DisplayName: defaultString(input.DisplayName, input.Provider), Status: defaultString(input.Status, "draft"), Enabled: input.Enabled, PublicConfig: jsonObject(input.PublicConfig), SecretSource: defaultString(input.SecretSource, "environment"), Metadata: jsonObject(input.Metadata)}
	err := s.db.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "organization_id"}, {Name: "provider"}}, DoUpdates: clause.Assignments(map[string]any{"display_name": config.DisplayName, "status": config.Status, "enabled": config.Enabled, "public_config": config.PublicConfig, "secret_source": config.SecretSource, "metadata": config.Metadata, "updated_at": s.now()})}).Create(&config).Error
	if err != nil {
		return PaymentConfiguration{}, err
	}
	var saved PaymentConfiguration
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND provider = ?", actor.OrganizationID, input.Provider).First(&saved).Error; err != nil {
		return PaymentConfiguration{}, err
	}
	s.annotatePaymentConfiguration(ctx, &saved)
	_ = s.auditTx(s.db.WithContext(ctx), &actor.OrganizationID, &actor.ID, "payment_configuration", &saved.ID, "payment_configuration_saved", fmt.Sprintf(`{"provider":%q,"enabled":%t}`, input.Provider, input.Enabled))
	return saved, nil
}

func (s *Service) TestPaymentConfiguration(ctx context.Context, actor auth.CurrentUser, provider string) (PaymentConfiguration, error) {
	if err := s.authorize(ctx, actor, authz.PermissionPaymentsManage, "payment_configuration", nil); err != nil {
		return PaymentConfiguration{}, err
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	var config PaymentConfiguration
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND provider = ?", actor.OrganizationID, provider).First(&config).Error; err != nil {
		return PaymentConfiguration{}, mapNotFound(err, "Payment configuration not found")
	}
	s.annotatePaymentConfiguration(ctx, &config)
	status := "needs_attention"
	resolved, err := s.resolveUsablePaymentProvider(ctx, actor.OrganizationID, provider)
	if err != nil {
		return PaymentConfiguration{}, err
	}
	if resolved != nil {
		status = StatusActive
	}
	now := s.now()
	if err := s.db.WithContext(ctx).Model(&config).Updates(map[string]any{"status": status, "tested_at": &now, "updated_at": now}).Error; err != nil {
		return PaymentConfiguration{}, err
	}
	_ = s.auditTx(s.db.WithContext(ctx), &actor.OrganizationID, &actor.ID, "payment_configuration", &config.ID, "payment_configuration_tested", fmt.Sprintf(`{"provider":%q,"status":%q}`, provider, status))
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND provider = ?", actor.OrganizationID, provider).First(&config).Error; err != nil {
		return PaymentConfiguration{}, err
	}
	s.annotatePaymentConfiguration(ctx, &config)
	return config, nil
}

func (s *Service) annotatePaymentConfigurations(ctx context.Context, configs []PaymentConfiguration) []PaymentConfiguration {
	for index := range configs {
		s.annotatePaymentConfiguration(ctx, &configs[index])
	}
	return configs
}

func (s *Service) annotatePaymentConfiguration(ctx context.Context, config *PaymentConfiguration) {
	if config == nil || s.paymentSecretStore == nil {
		return
	}
	hasSecret, err := s.paymentSecretStore.HasSecret(ctx, config.OrganizationID, config.Provider, "secret_key")
	if err == nil {
		config.HasSecret = hasSecret
	}
}

func (s *Service) RecordNotification(ctx context.Context, actor auth.CurrentUser, input NotificationInput) (CommerceNotification, error) {
	if strings.TrimSpace(input.Type) == "" {
		return CommerceNotification{}, httperror.BadRequest("Notification type is required")
	}
	notification := CommerceNotification{
		ID:               uuid.New(),
		OrganizationID:   actor.OrganizationID,
		OrderID:          input.OrderID,
		CustomerID:       input.CustomerID,
		ChannelID:        input.ChannelID,
		NotificationType: strings.TrimSpace(input.Type),
		Recipient:        strings.TrimSpace(input.Recipient),
		Status:           defaultString(strings.TrimSpace(input.Status), "queued"),
		Payload:          jsonObject(input.Payload),
	}
	if notification.Status == "queued" {
		switch {
		case notification.ChannelID == nil || notification.Recipient == "":
			notification.Status, notification.ErrorMessage = "skipped", "notification has no channel or recipient"
		case s.jobs == nil:
			notification.Status, notification.ErrorMessage = "skipped", "notification delivery is not configured"
		}
	}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&notification).Error; err != nil {
			return err
		}
		if notification.Status == "queued" {
			return s.enqueueNotificationJobTx(tx, notification)
		}
		return nil
	}); err != nil {
		return CommerceNotification{}, err
	}
	return notification, nil
}

// SkipUndeliverableNotifications closes notifications that can never be sent.
// It is scoped to one tenant and never touches notifications with a channel
// and recipient, so it cannot suppress real outbound work.
func (s *Service) SkipUndeliverableNotifications(ctx context.Context, organizationID uuid.UUID) (int64, error) {
	if organizationID == uuid.Nil {
		return 0, httperror.BadRequest("Organization is required")
	}
	now := s.now()
	result := s.db.WithContext(ctx).Model(&CommerceNotification{}).
		Where("organization_id = ? AND status IN ? AND (channel_id IS NULL OR recipient = '')", organizationID, []string{"queued", "retry_pending", "failed"}).
		Updates(map[string]any{"status": "skipped", "error_message": "notification has no channel or recipient", "next_attempt_at": nil, "updated_at": now})
	return result.RowsAffected, result.Error
}

func (s *Service) storeQuery(db *gorm.DB, actor auth.CurrentUser) *gorm.DB {
	query := db.Model(&Store{}).Where("stores.organization_id = ?", actor.OrganizationID)
	if actor.Role.RequiresStoreScope() {
		query = query.Joins("JOIN store_user_assignments sua ON sua.organization_id = stores.organization_id AND sua.store_id = stores.id AND sua.user_id = ?", actor.ID)
	}
	return query
}

func (s *Service) replaceStoreConfig(tx *gorm.DB, organizationID, storeID uuid.UUID, hours []StoreHourInput, modes []StoreFulfilmentModeInput) error {
	if hours != nil {
		if err := tx.Where("organization_id = ? AND store_id = ?", organizationID, storeID).Delete(&StoreHour{}).Error; err != nil {
			return err
		}
		for _, input := range hours {
			hour := StoreHour{ID: uuid.New(), OrganizationID: organizationID, StoreID: storeID, DayOfWeek: input.DayOfWeek, OpensAt: input.OpensAt, ClosesAt: input.ClosesAt, IsClosed: input.IsClosed}
			if err := tx.Create(&hour).Error; err != nil {
				return err
			}
		}
	}
	if modes != nil {
		if err := tx.Where("organization_id = ? AND store_id = ?", organizationID, storeID).Delete(&StoreFulfilmentMode{}).Error; err != nil {
			return err
		}
		for _, input := range modes {
			if !isFulfilmentMode(input.Mode) {
				return httperror.BadRequest("Unsupported fulfilment mode")
			}
			mode := StoreFulfilmentMode{ID: uuid.New(), OrganizationID: organizationID, StoreID: storeID, Mode: input.Mode, Enabled: input.Enabled, DeliveryFeeMinor: input.DeliveryFeeMinor, Metadata: jsonObject(input.Metadata)}
			if err := tx.Create(&mode).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) loadCart(ctx context.Context, actor auth.CurrentUser, cartID uuid.UUID) (Cart, error) {
	var cart Cart
	err := s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", actor.OrganizationID, cartID).Preload("Items").Preload("Items.Variant").Preload("Items.Variant.Product").First(&cart).Error
	if err != nil {
		return Cart{}, mapNotFound(err, "Cart not found")
	}
	if _, err := s.GetStore(ctx, actor, cart.StoreID); err != nil {
		return Cart{}, err
	}
	return cart, nil
}

func (s *Service) calculateCart(cart Cart) (CartSummary, error) {
	summary := CartSummary{Cart: cart, Items: make([]CartSummaryItem, 0, len(cart.Items)), Currency: cart.Currency}
	for _, item := range cart.Items {
		lineTotal, err := multiplyPrice(item.Variant.PriceMinor, item.Quantity)
		if err != nil {
			return CartSummary{}, err
		}
		summary.SubtotalMinor += lineTotal
		summary.Items = append(summary.Items, CartSummaryItem{Item: item, ProductName: item.Variant.Product.Name, VariantName: item.Variant.Name, UnitPriceMinor: item.Variant.PriceMinor, TotalMinor: lineTotal})
	}
	summary.TotalMinor = summary.SubtotalMinor
	return summary, nil
}

func (s *Service) ensureVariantAvailable(ctx context.Context, organizationID, storeID, variantID uuid.UUID, quantity int) error {
	return s.ensureVariantAvailableTx(s.db.WithContext(ctx), organizationID, storeID, variantID, quantity)
}

func (s *Service) ensureVariantAvailableTx(tx *gorm.DB, organizationID, storeID, variantID uuid.UUID, quantity int) error {
	var inv InventoryLevel
	if err := tx.Where("organization_id = ? AND store_id = ? AND variant_id = ?", organizationID, storeID, variantID).First(&inv).Error; err != nil {
		return mapNotFound(err, "Inventory level not found")
	}
	if inv.Available() < quantity {
		return httperror.BadRequest("Insufficient inventory")
	}
	return nil
}

func (s *Service) ensureStoreAccessibleTx(tx *gorm.DB, actor auth.CurrentUser, storeID uuid.UUID) error {
	var count int64
	query := tx.Table("stores").Where("stores.organization_id = ? AND stores.id = ? AND stores.status = ?", actor.OrganizationID, storeID, StatusActive)
	if actor.Role.RequiresStoreScope() {
		query = query.Joins("JOIN store_user_assignments sua ON sua.organization_id = stores.organization_id AND sua.store_id = stores.id AND sua.user_id = ?", actor.ID)
	}
	if err := query.Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return httperror.NotFound("Store not found")
	}
	return nil
}

func (s *Service) resolveStoreFulfilmentModeTx(tx *gorm.DB, organizationID, storeID uuid.UUID, mode string) (StoreFulfilmentMode, error) {
	var fulfilmentMode StoreFulfilmentMode
	err := tx.Where("organization_id = ? AND store_id = ? AND mode = ? AND enabled = ?", organizationID, storeID, mode, true).First(&fulfilmentMode).Error
	return fulfilmentMode, mapNotFound(err, "Fulfilment mode is not enabled for this store")
}

func (s *Service) recordOrderEventTx(tx *gorm.DB, actor auth.CurrentUser, orderID uuid.UUID, from, to, eventType, idempotencyKey, reason string) error {
	if idempotencyKey == "" {
		idempotencyKey = fmt.Sprintf("%s:%s:%d", eventType, to, time.Now().UnixNano())
	}
	var actorUserID *uuid.UUID
	if actor.ID != uuid.Nil {
		actorUserID = &actor.ID
	}
	event := OrderEvent{ID: uuid.New(), OrganizationID: actor.OrganizationID, OrderID: orderID, FromStatus: from, ToStatus: to, EventType: eventType, ActorUserID: actorUserID, IdempotencyKey: idempotencyKey, Reason: reason, Metadata: "{}"}
	return tx.Create(&event).Error
}

type commerceEventRecord struct {
	EventType      string
	Source         string
	ResourceType   string
	ResourceID     uuid.UUID
	OrderID        *uuid.UUID
	PaymentID      *uuid.UUID
	FulfilmentID   *uuid.UUID
	IdempotencyKey string
	Metadata       map[string]any
}

func (s *Service) recordCommerceEventTx(tx *gorm.DB, actor auth.CurrentUser, record commerceEventRecord) error {
	eventType := strings.TrimSpace(record.EventType)
	resourceType := strings.TrimSpace(record.ResourceType)
	if eventType == "" || resourceType == "" || record.ResourceID == uuid.Nil {
		return httperror.BadRequest("Commerce event requires type and resource")
	}
	idempotencyKey := strings.TrimSpace(record.IdempotencyKey)
	if idempotencyKey != "" {
		var existing CommerceEvent
		err := tx.Where("organization_id = ? AND event_type = ? AND idempotency_key = ?", actor.OrganizationID, eventType, idempotencyKey).First(&existing).Error
		if err == nil {
			return nil
		}
		if err != gorm.ErrRecordNotFound {
			return err
		}
	} else {
		idempotencyKey = fmt.Sprintf("%s:%s:%d", eventType, record.ResourceID.String(), time.Now().UnixNano())
	}
	var actorUserID *uuid.UUID
	if actor.ID != uuid.Nil {
		actorUserID = &actor.ID
	}
	event := CommerceEvent{
		ID:             uuid.New(),
		OrganizationID: actor.OrganizationID,
		EventType:      eventType,
		Source:         commerceEventSource(actor, record.Source),
		ResourceType:   resourceType,
		ResourceID:     record.ResourceID,
		OrderID:        record.OrderID,
		PaymentID:      record.PaymentID,
		FulfilmentID:   record.FulfilmentID,
		ActorUserID:    actorUserID,
		IdempotencyKey: idempotencyKey,
		Metadata:       jsonValue(record.Metadata),
	}
	return tx.Create(&event).Error
}

func commerceEventSource(actor auth.CurrentUser, requested string) string {
	source := strings.ToLower(strings.TrimSpace(requested))
	switch source {
	case CommerceEventSourceHuman, CommerceEventSourceSystem, CommerceEventSourceRuntime, CommerceEventSourceExternalEvent:
		return source
	}
	if actor.ID == uuid.Nil {
		return CommerceEventSourceSystem
	}
	return CommerceEventSourceHuman
}

func commerceOrderTransitionEventType(status string) string {
	switch status {
	case OrderCancelled:
		return CommerceEventOrderCancelled
	case OrderCompleted:
		return CommerceEventOrderCompleted
	default:
		return CommerceEventOrderStatusChanged
	}
}

func (s *Service) recordOrderNotificationTx(tx *gorm.DB, organizationID, orderID uuid.UUID, notificationType, message string) error {
	var order Order
	if err := tx.Where("organization_id = ? AND id = ?", organizationID, orderID).Preload("Customer").First(&order).Error; err != nil {
		return err
	}
	channelID, err := orderNotificationChannel(tx, order)
	if err != nil {
		return err
	}
	customerID := order.CustomerID
	notification := CommerceNotification{ID: uuid.New(), OrganizationID: organizationID, OrderID: &order.ID, CustomerID: &customerID, ChannelID: channelID, NotificationType: notificationType, Recipient: order.Customer.Phone, Status: "queued", Payload: jsonValue(map[string]any{"message": message, "order_id": order.ID.String(), "order_number": order.OrderNumber, "status": order.Status})}
	if err := tx.Create(&notification).Error; err != nil {
		return err
	}
	return s.enqueueNotificationJobTx(tx, notification)
}

// Use the checkout conversation's sender so the notification uses the same
// WhatsApp identity and consent window as the order conversation.
func orderNotificationChannel(tx *gorm.DB, order Order) (*uuid.UUID, error) {
	usableStatuses := []string{StatusActive, "connected", "healthy", "degraded", "requires_attention"}
	query := tx.Model(&Channel{}).
		Where("channels.organization_id = ? AND channels.provider = ? AND channels.status IN ?", order.OrganizationID, "whatsapp", usableStatuses)

	var link ConversationOrderLink
	err := tx.Where("organization_id = ? AND order_id = ? AND customer_id = ? AND store_id = ?",
		order.OrganizationID, order.ID, order.CustomerID, order.StoreID).
		Order("created_at ASC, id ASC").First(&link).Error
	switch {
	case err == nil:
		query = query.Joins("JOIN conversation_sessions AS checkout ON checkout.organization_id = channels.organization_id AND checkout.channel_id = channels.id").
			Where("checkout.id = ? AND checkout.customer_id = ?", link.ConversationSessionID, order.CustomerID)
	case errors.Is(err, gorm.ErrRecordNotFound):
		// Orders created in the admin interface have no checkout conversation.
		query = query.Order("channels.created_at ASC, channels.id ASC")
	default:
		return nil, err
	}

	var channel Channel
	err = query.First(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &channel.ID, nil
}

func (s *Service) paymentConfirmedNotificationMessageTx(tx *gorm.DB, organizationID, orderID uuid.UUID) string {
	var order Order
	if err := tx.Where("organization_id = ? AND id = ?", organizationID, orderID).Preload("Store").First(&order).Error; err != nil {
		return "Payment confirmed for order " + orderID.String() + "."
	}
	lines := []string{"Payment confirmed for order " + order.OrderNumber + "."}
	if order.Store.Name != "" {
		lines = append(lines, "Store: "+order.Store.Name)
	}
	if code := s.ensureHandoverCodeTx(tx, organizationID, order.ID); code != "" {
		lines = append(lines, "Pickup code: "+code)
		lines = append(lines, "Share this code only when the order is being collected.")
	}
	return strings.Join(lines, "\n")
}

func (s *Service) orderTransitionNotificationMessageTx(tx *gorm.DB, organizationID, orderID uuid.UUID, status string) string {
	var order Order
	if err := tx.Where("organization_id = ? AND id = ?", organizationID, orderID).First(&order).Error; err != nil {
		return "Order " + orderID.String() + " is now " + status + "."
	}
	lines := []string{"Order " + order.OrderNumber + " is now " + status + "."}
	if status == OrderReady {
		if code := s.ensureHandoverCodeTx(tx, organizationID, order.ID); code != "" {
			lines = append(lines, "Pickup code: "+code)
			lines = append(lines, "Give this code to the store team when collecting the order.")
		}
	}
	return strings.Join(lines, "\n")
}

func (s *Service) ensureHandoverCodeTx(tx *gorm.DB, organizationID, orderID uuid.UUID) string {
	var fulfilment Fulfilment
	if err := tx.Where("organization_id = ? AND order_id = ?", organizationID, orderID).First(&fulfilment).Error; err != nil {
		return ""
	}
	if fulfilment.Type != FulfilmentPickup && fulfilment.Type != FulfilmentCustomerRider {
		return ""
	}
	metadata := jsonMap(fulfilment.Metadata)
	if code := stringFromAny(metadata["handover_code"]); code != "" {
		return code
	}
	code := handoverCode()
	metadata["handover_code"] = code
	metadata["handover_code_status"] = "active"
	_ = tx.Model(&fulfilment).Updates(map[string]any{"metadata": jsonValue(metadata), "updated_at": s.now()}).Error
	return code
}

func (s *Service) syncFulfilmentForOrderTransitionTx(tx *gorm.DB, actor auth.CurrentUser, orderID uuid.UUID, orderStatus, idempotencyKey, source string) error {
	targetStatus := fulfilmentStatusForOrderStatus(orderStatus)
	if targetStatus == "" {
		return nil
	}
	var fulfilment Fulfilment
	if err := tx.Where("organization_id = ? AND order_id = ?", actor.OrganizationID, orderID).First(&fulfilment).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil
		}
		return err
	}
	if fulfilment.Status == targetStatus {
		return nil
	}
	if !canFulfilmentTransition(fulfilment.Type, fulfilment.Status, targetStatus) {
		return nil
	}
	previousStatus := fulfilment.Status
	updates := map[string]any{"status": targetStatus, "updated_at": s.now()}
	if targetStatus == "ready" {
		metadata := jsonMap(fulfilment.Metadata)
		if fulfilment.Type == FulfilmentPickup || fulfilment.Type == FulfilmentCustomerRider {
			if stringFromAny(metadata["handover_code"]) == "" {
				metadata["handover_code"] = handoverCode()
				metadata["handover_code_status"] = "active"
			}
		}
		updates["metadata"] = jsonValue(metadata)
	}
	if err := tx.Model(&fulfilment).Updates(updates).Error; err != nil {
		return err
	}
	fulfilmentID := fulfilment.ID
	linkedOrderID := orderID
	return s.recordCommerceEventTx(tx, actor, commerceEventRecord{
		EventType:      CommerceEventFulfilmentStatusChanged,
		Source:         source,
		ResourceType:   "fulfilment",
		ResourceID:     fulfilment.ID,
		OrderID:        &linkedOrderID,
		FulfilmentID:   &fulfilmentID,
		IdempotencyKey: "fulfilment.sync:" + fulfilment.ID.String() + ":" + orderStatus + ":" + idempotencyKey,
		Metadata:       map[string]any{"from": previousStatus, "to": targetStatus, "order_status": orderStatus},
	})
}

func fulfilmentStatusForOrderStatus(orderStatus string) string {
	switch orderStatus {
	case OrderReady:
		return "ready"
	case OrderOutForDelivery:
		return "out_for_delivery"
	case OrderCompleted:
		return "completed"
	case OrderCancelled:
		return "cancelled"
	default:
		return ""
	}
}

func orderStatusForFulfilmentStatus(fulfilmentStatus string) string {
	switch fulfilmentStatus {
	case "ready":
		return OrderReady
	case "out_for_delivery":
		return OrderOutForDelivery
	case "completed":
		return OrderCompleted
	case "cancelled":
		return OrderCancelled
	default:
		return ""
	}
}

func handoverCode() string {
	id := uuid.New()
	value := int(id[0])<<16 | int(id[1])<<8 | int(id[2])
	return fmt.Sprintf("%06d", value%1000000)
}

func (s *Service) restoreInventoryForOrderTx(tx *gorm.DB, organizationID, orderID uuid.UUID) error {
	var order Order
	if err := tx.Where("organization_id = ? AND id = ?", organizationID, orderID).First(&order).Error; err != nil {
		return err
	}
	var items []OrderItem
	if err := tx.Where("organization_id = ? AND order_id = ?", organizationID, orderID).Find(&items).Error; err != nil {
		return err
	}
	for _, item := range items {
		var level InventoryLevel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("organization_id = ? AND store_id = ? AND variant_id = ?", organizationID, order.StoreID, item.VariantID).
			First(&level).Error; err != nil {
			return err
		}
		if err := tx.Model(&level).Updates(map[string]any{"on_hand": gorm.Expr("on_hand + ?", item.Quantity), "updated_at": s.now()}).Error; err != nil {
			return err
		}
	}
	return nil
}

func mapNotFound(err error, message string) error {
	if err == nil {
		return nil
	}
	if err == gorm.ErrRecordNotFound {
		return httperror.NotFound(message)
	}
	return err
}

func canTransition(from, to string) bool {
	allowed := map[string][]string{
		OrderAwaitingPayment: {OrderPaid, OrderCancelled},
		OrderPaid:            {OrderProcessing},
		OrderProcessing:      {OrderReady},
		OrderReady:           {OrderOutForDelivery, OrderCompleted},
		OrderOutForDelivery:  {OrderCompleted},
	}
	for _, candidate := range allowed[from] {
		if candidate == to {
			return true
		}
	}
	return false
}

func canFulfilmentTransition(fulfilmentType, from, to string) bool {
	allowed := map[string][]string{
		"pending":          {"ready", "cancelled"},
		"ready":            {"completed", "cancelled"},
		"out_for_delivery": {"completed", "cancelled"},
	}
	if fulfilmentType == FulfilmentMerchantRider {
		allowed["ready"] = []string{"out_for_delivery", "completed", "cancelled"}
	}
	for _, candidate := range allowed[from] {
		if candidate == to {
			return true
		}
	}
	return false
}

func isFulfilmentMode(mode string) bool {
	return mode == FulfilmentPickup || mode == FulfilmentCustomerRider || mode == FulfilmentMerchantRider
}

func verifyPaymentMatches(payment Payment, verification PaymentVerification) error {
	if payment.Provider == "paystack" && (verification.Reference == "" || verification.AmountMinor <= 0 || strings.TrimSpace(verification.Currency) == "") {
		return httperror.BadRequest("Paystack verification is missing payment details")
	}

	if verification.Reference != "" && verification.Reference != payment.Reference {
		return httperror.BadRequest("Payment reference mismatch")
	}
	if verification.AmountMinor > 0 && verification.AmountMinor != payment.AmountMinor {
		return httperror.BadRequest("Payment amount mismatch")
	}
	if verification.Currency != "" && strings.ToUpper(verification.Currency) != strings.ToUpper(payment.Currency) {
		return httperror.BadRequest("Payment currency mismatch")
	}
	return nil
}

func boolPaymentStatus(paid bool) string {
	if paid {
		return "success"
	}
	return "not_paid"
}

func (s *Service) enqueueNotificationJobTx(tx *gorm.DB, notification CommerceNotification) error {
	if s.jobs == nil {
		return nil
	}
	now := s.now()
	organizationID := notification.OrganizationID
	job := jobs.Job{ID: uuid.New(), OrganizationID: &organizationID, JobType: jobs.JobTypeNotificationDelivery, Status: jobs.StatusQueued, Payload: jsonValue(map[string]any{"notification_id": notification.ID.String()}), IdempotencyKey: "notification:" + notification.ID.String(), CorrelationID: notification.ID.String(), MaxAttempts: 5, AvailableAt: now}
	return tx.Create(&job).Error
}

func multiplyPrice(price int64, quantity int) (int64, error) {
	if price < 0 || quantity <= 0 {
		return 0, httperror.BadRequest("Invalid price or quantity")
	}
	if price > math.MaxInt64/int64(quantity) {
		return 0, httperror.BadRequest("Line total overflow")
	}
	return price * int64(quantity), nil
}

func orderNumber(now time.Time) string {
	return fmt.Sprintf("ZC-%s-%s", now.UTC().Format("20060102"), strings.ToUpper(uuid.NewString()[:8]))
}

func jsonObject(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "{}"
	}
	return raw
}

func jsonValue(value any) string {
	if value == nil {
		return "{}"
	}
	body, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(body)
}

func jsonMap(raw string) map[string]any {
	result := map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return result
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return map[string]any{}
	}
	return result
}

func stringFromAny(value any) string {
	if value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	default:
		return strings.TrimSpace(fmt.Sprint(value))
	}
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return strings.TrimSpace(value)
}
