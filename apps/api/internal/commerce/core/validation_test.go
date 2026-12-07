package core

import (
	"errors"
	"testing"

	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
)

func TestMapWriteErrorKeepsApplicationErrors(t *testing.T) {
	err := mapWriteError(validateStore(StoreInput{Hours: []StoreHourInput{{DayOfWeek: 9, OpensAt: "09:00", ClosesAt: "10:00"}}}))
	var apiErr httperror.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 400 {
		t.Fatalf("validation error must stay 400, got %#v", err)
	}
	dup := mapWriteError(httperror.BadRequest("Variant names must be unique within a product"))
	if !errors.As(dup, &apiErr) || apiErr.StatusCode != 400 {
		t.Fatalf("message containing 'unique' must stay 400, got %#v", dup)
	}
	db := mapWriteError(errors.New(`ERROR: duplicate key value violates unique constraint "stores_organization_id_code_key"`))
	if !errors.As(db, &apiErr) || apiErr.StatusCode != 409 {
		t.Fatalf("database unique violation must be 409, got %#v", db)
	}
}
