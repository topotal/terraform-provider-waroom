// Package uuidtypes provides a Terraform Plugin Framework custom string type for UUIDs.
//
// Terraform has no UUID type, so UUIDs are strings in configuration and state. Using UUIDType as
// an attribute's CustomType validates the value, converts it to and from uuid.UUID, and treats
// spellings of the same UUID that differ only in case as equal.
package uuidtypes

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

var _ basetypes.StringTypable = (*UUIDType)(nil)

// UUIDType is the attribute type of UUID values.
type UUIDType struct {
	basetypes.StringType
}

// String returns a human readable name of the type.
func (t UUIDType) String() string {
	return "uuidtypes.UUIDType"
}

// ValueType returns the value type of this type.
func (t UUIDType) ValueType(_ context.Context) attr.Value {
	return UUID{}
}

// Equal reports whether o is also a UUIDType.
func (t UUIDType) Equal(o attr.Type) bool {
	other, ok := o.(UUIDType)
	if !ok {
		return false
	}
	return t.StringType.Equal(other.StringType)
}

// ValueFromString wraps a string value in a UUID value.
func (t UUIDType) ValueFromString(_ context.Context, in basetypes.StringValue) (basetypes.StringValuable, diag.Diagnostics) {
	return UUID{StringValue: in}, nil
}

// ValueFromTerraform converts a Terraform value into a UUID value.
func (t UUIDType) ValueFromTerraform(ctx context.Context, in tftypes.Value) (attr.Value, error) {
	attrValue, err := t.StringType.ValueFromTerraform(ctx, in)
	if err != nil {
		return nil, err
	}
	stringValue, ok := attrValue.(basetypes.StringValue)
	if !ok {
		return nil, fmt.Errorf("unexpected value type of %T", attrValue)
	}
	stringValuable, diags := t.ValueFromString(ctx, stringValue)
	if diags.HasError() {
		return nil, fmt.Errorf("unexpected error converting StringValue to StringValuable: %v", diags)
	}
	return stringValuable, nil
}
