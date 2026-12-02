package core

import (
	"context"
	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"gorm.io/gorm"
)

// ImportAssistantCatalogue reuses merchant upserts/jobs while resolving inventory
// against existing, authorized stores without replacing their configuration.
// Catalogue records are organization-wide; store-scoped actors cannot mutate them.
func (s *Service) ImportAssistantCatalogue(ctx context.Context, actor auth.CurrentUser, input MerchantImportInput) (MerchantImportResult, error) {
	if !actor.Role.HasPermission(authz.PermissionCatalogueManage) || !actor.Role.CanManageOrganization() {
		return MerchantImportResult{}, httperror.Forbidden("An organization administrator must apply shared catalogue changes")
	}
	if len(input.Stores) > 0 || len(input.Channels) > 0 {
		return MerchantImportResult{}, httperror.BadRequest("Assistant imports cannot change stores or channels")
	}
	inventory := input.Inventory
	input.Inventory = nil
	if len(inventory) > 0 && !actor.Role.HasPermission(authz.PermissionInventoryAdjust) {
		return MerchantImportResult{}, httperror.Forbidden("Inventory adjustment permission is required")
	}
	var result MerchantImportResult
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scoped := NewService(tx, s.paymentProvider)
		for _, row := range inventory {
			id, err := uuid.Parse(row.StoreExternalKey)
			if err != nil {
				return httperror.BadRequest("Invalid inventory store ID")
			}
			if err := scoped.ensureStoreAccessibleWithDB(tx, actor, id, authz.PermissionInventoryAdjust); err != nil {
				return err
			}
			if row.OnHand < 0 {
				return httperror.BadRequest("Invalid inventory quantity")
			}
		}
		var err error
		result, err = scoped.ImportMerchantConfiguration(ctx, actor, input)
		if err != nil {
			return err
		}
		for _, row := range inventory {
			id, _ := uuid.Parse(row.StoreExternalKey)
			variantID := result.Variants[row.VariantExternalKey]
			if variantID == uuid.Nil {
				return httperror.BadRequest("Invalid inventory variant")
			}
			if _, err := scoped.upsertImportedInventory(tx, actor.OrganizationID, id, variantID, row); err != nil {
				return err
			}
		}
		return nil
	})
	return result, err
}
