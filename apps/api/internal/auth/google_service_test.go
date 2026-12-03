package auth

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/config"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type googleStub struct{ err error }

func (g googleStub) Verify(context.Context, string) (GoogleClaims, error) {
	return GoogleClaims{Email: "ada@example.com", Name: "Ada Lovelace"}, g.err
}

type googleUsers struct {
	fakeUserReader
	writes int
	input  RegisterInput
	hash   string
}

func (u *googleUsers) CreateUser(_ context.Context, input RegisterInput, hash string) (UserIdentity, error) {
	u.writes++
	u.input, u.hash = input, hash
	return UserIdentity{ID: uuid.New(), Email: input.Email, Role: authz.Viewer, Status: "active"}, nil
}
func TestLoginWithGoogle(t *testing.T) {
	for _, test := range []struct {
		name              string
		lookup            error
		status            string
		disabled, invalid bool
		wantStatus        int
		created           bool
	}{
		{name: "existing", status: "active"},
		{name: "new", lookup: fmt.Errorf("lookup: %w", gorm.ErrRecordNotFound), created: true},
		{name: "inactive", status: "disabled", wantStatus: 403},
		{name: "membership restricted", lookup: httperror.Forbidden("User has no active organization membership"), wantStatus: 403},
		{name: "lookup failure", lookup: errors.New("database unavailable"), wantStatus: 500},
		{name: "disabled", disabled: true, wantStatus: 400},
		{name: "invalid", invalid: true, wantStatus: 401},
	} {
		t.Run(test.name, func(t *testing.T) {
			users := &googleUsers{fakeUserReader: fakeUserReader{user: UserIdentity{ID: uuid.New(), OrganizationID: uuid.New(), Role: authz.MerchantAdmin, Status: test.status}, err: test.lookup}}
			service := NewService(users, NewTokenManager(config.JWTConfig{Secret: "test", Issuer: "test", TTLMinutes: 5}))
			if !test.disabled {
				verifier := googleStub{}
				if test.invalid {
					verifier.err = errors.New("expired")
				}
				service.WithGoogleVerifier(verifier)
			}
			token, user, created, err := service.LoginWithGoogle(context.Background(), "credential")
			if test.wantStatus != 0 {
				if err == nil {
					t.Fatal("expected error")
				}
				var apiErr httperror.APIError
				if test.wantStatus != 500 && (!errors.As(err, &apiErr) || apiErr.StatusCode != test.wantStatus) {
					t.Fatalf("unexpected error %v", err)
				}
				if users.writes != 0 {
					t.Fatal("unexpected creation")
				}
				return
			}
			if err != nil || token == "" || created != test.created {
				t.Fatalf("token=%q created=%v err=%v", token, created, err)
			}
			if created {
				if users.writes != 1 || user.Role != authz.Viewer || user.OrganizationID != uuid.Nil || users.input.FirstName != "Ada" || users.input.LastName != "Lovelace" || users.input.Email != "ada@example.com" {
					t.Fatalf("unexpected new user %+v %+v", user, users.input)
				}
				if _, err := bcrypt.Cost([]byte(users.hash)); err != nil || users.input.Password != "" {
					t.Fatal("invalid random password hash")
				}
			} else if user.Role != authz.MerchantAdmin || user.OrganizationID == uuid.Nil {
				t.Fatal("existing identity changed")
			}
		})
	}
}
