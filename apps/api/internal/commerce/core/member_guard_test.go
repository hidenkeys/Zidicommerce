package core

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/organization"
)

func addMember(t *testing.T, fx commerceFixture, userID uuid.UUID, email, first, last string, role authz.Role, owner bool) organization.OrganizationMembership {
	t.Helper()
	user := organization.User{ID: userID, Email: email, FirstName: first, LastName: last, PasswordHash: "x", Role: role, Status: "active", OrganizationID: &fx.actor.OrganizationID}
	if err := fx.db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	m := organization.OrganizationMembership{ID: uuid.New(), OrganizationID: fx.actor.OrganizationID, UserID: userID, Role: role, Status: "active", IsOwner: owner}
	if err := fx.db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	return m
}

func statusOf(err error) int {
	var api httperror.APIError
	if errors.As(err, &api) {
		return api.StatusCode
	}
	return 0
}

func TestMemberCannotChangeOwnRoleOrRemoveSelf(t *testing.T) {
	fx := newCommerceFixture(t, 5)
	ctx := context.Background()
	self := addMember(t, fx, fx.actor.ID, "me@example.test", "Ada", "Obi", authz.MerchantAdmin, false)
	addMember(t, fx, uuid.New(), "other@example.test", "Bola", "Ade", authz.MerchantAdmin, false)
	if _, err := fx.service.UpdateMember(ctx, fx.actor, self.ID, MemberUpdateInput{Role: "viewer"}); statusOf(err) != 403 {
		t.Fatalf("self role change: %v", err)
	}
	if _, err := fx.service.UpdateMember(ctx, fx.actor, self.ID, MemberUpdateInput{Status: "disabled"}); statusOf(err) != 403 {
		t.Fatalf("self disable: %v", err)
	}
	if _, err := fx.service.RemoveMember(ctx, fx.actor, self.ID); statusOf(err) != 403 {
		t.Fatalf("self remove: %v", err)
	}
	// Store assignment changes for yourself remain allowed.
	if _, err := fx.service.UpdateMember(ctx, fx.actor, self.ID, MemberUpdateInput{StoreIDs: []uuid.UUID{}}); err != nil {
		t.Fatalf("self store update: %v", err)
	}
}

func TestOwnerIsProtectedAndLastAdminKept(t *testing.T) {
	fx := newCommerceFixture(t, 5)
	ctx := context.Background()
	addMember(t, fx, fx.actor.ID, "me@example.test", "Ada", "Obi", authz.MerchantAdmin, false)
	owner := addMember(t, fx, uuid.New(), "owner@example.test", "Chi", "Eze", authz.MerchantAdmin, true)
	if _, err := fx.service.UpdateMember(ctx, fx.actor, owner.ID, MemberUpdateInput{Role: "viewer"}); statusOf(err) != 403 {
		t.Fatalf("owner role change: %v", err)
	}
	if _, err := fx.service.RemoveMember(ctx, fx.actor, owner.ID); statusOf(err) != 403 {
		t.Fatalf("owner remove: %v", err)
	}
	// Demoting the only other admin is blocked when no other active admin would remain.
	fx2 := newCommerceFixture(t, 5)
	addMember(t, fx2, fx2.actor.ID, "me2@example.test", "Ada", "Obi", authz.StoreManager, false)
	only := addMember(t, fx2, uuid.New(), "only@example.test", "Dayo", "Ola", authz.MerchantAdmin, false)
	if _, err := fx2.service.UpdateMember(ctx, fx2.actor, only.ID, MemberUpdateInput{Role: "viewer"}); statusOf(err) != 409 {
		t.Fatalf("last admin demote: %v", err)
	}
}

func TestRemoveMemberRevokesAccessAndAllowsReinvite(t *testing.T) {
	fx := newCommerceFixture(t, 5)
	ctx := context.Background()
	addMember(t, fx, fx.actor.ID, "me@example.test", "Ada", "Obi", authz.MerchantAdmin, false)
	staff := addMember(t, fx, uuid.New(), "staff@example.test", "Efe", "Ugo", authz.StoreStaff, false)
	removed, err := fx.service.RemoveMember(ctx, fx.actor, staff.ID)
	if err != nil || removed.Status != MemberStatusRemoved {
		t.Fatalf("remove: %v %v", removed.Status, err)
	}
	members, err := fx.service.ListMembers(ctx, fx.actor)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if m.ID == staff.ID {
			t.Fatal("removed member still listed")
		}
	}
	var user organization.User
	fx.db.First(&user, "id = ?", staff.UserID)
	if user.OrganizationID != nil {
		t.Fatal("user still points at the workspace")
	}
	if _, err := fx.service.RemoveMember(ctx, fx.actor, staff.ID); statusOf(err) != 404 {
		t.Fatalf("second remove: %v", err)
	}
	if _, _, err := fx.service.InviteMember(ctx, fx.actor, InviteInput{Email: "staff@example.test", Role: "viewer", FirstName: "Efe", LastName: "Ugo"}); err != nil {
		t.Fatalf("reinvite: %v", err)
	}
	viewer := fx.actor
	viewer.Role = authz.Viewer
	if _, err := fx.service.RemoveMember(ctx, viewer, staff.ID); statusOf(err) != 403 {
		t.Fatalf("viewer remove: %v", err)
	}
}

func TestInviteRejectsDuplicateNames(t *testing.T) {
	fx := newCommerceFixture(t, 5)
	ctx := context.Background()
	addMember(t, fx, fx.actor.ID, "me@example.test", "Ada", "Obi", authz.MerchantAdmin, false)
	if _, _, err := fx.service.InviteMember(ctx, fx.actor, InviteInput{Email: "ada2@example.test", Role: "viewer", FirstName: " ada ", LastName: "OBI"}); statusOf(err) != 409 {
		t.Fatalf("duplicate member name: %v", err)
	}
	if _, _, err := fx.service.InviteMember(ctx, fx.actor, InviteInput{Email: "tola@example.test", Role: "viewer", FirstName: "Tola", LastName: "Bello"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fx.service.InviteMember(ctx, fx.actor, InviteInput{Email: "tola2@example.test", Role: "viewer", FirstName: "Tola", LastName: "Bello"}); statusOf(err) != 409 {
		t.Fatalf("duplicate invite name: %v", err)
	}
	// Re-sending to the same email with the same name is fine.
	if _, _, err := fx.service.InviteMember(ctx, fx.actor, InviteInput{Email: "tola@example.test", Role: "store_staff", FirstName: "Tola", LastName: "Bello"}); err != nil {
		t.Fatalf("same invite resend: %v", err)
	}
	if _, _, err := fx.service.InviteMember(ctx, fx.actor, InviteInput{Email: "not an email", Role: "viewer"}); statusOf(err) != 400 {
		t.Fatalf("bad email: %v", err)
	}
}
