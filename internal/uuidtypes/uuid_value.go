package uuidtypes

import (
	"context"
	"fmt"
	"regexp"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/attr/xattr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

var (
	_ basetypes.StringValuable                   = (*UUID)(nil)
	_ basetypes.StringValuableWithSemanticEquals = (*UUID)(nil)
	_ xattr.ValidateableAttribute                = (*UUID)(nil)
)

// uuidRegex matches a UUID in the 8-4-4-4-12 hex form, case-insensitive. Any version and variant is
// accepted (e.g. v7 from RFC 9562, the nil and max UUIDs). Other spellings that uuid.Parse accepts
// ({...}, urn:uuid:..., no hyphens) are rejected so that configurations use the form the API returns.
var uuidRegex = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// UUID is a string value that holds a UUID.
type UUID struct {
	basetypes.StringValue
}

// Type returns UUIDType.
func (v UUID) Type(_ context.Context) attr.Type {
	return UUIDType{}
}

// Equal reports whether o is a UUID with exactly the same string.
// Spellings that differ only in case are equal under StringSemanticEquals instead.
func (v UUID) Equal(o attr.Value) bool {
	other, ok := o.(UUID)
	if !ok {
		return false
	}
	return v.StringValue.Equal(other.StringValue)
}

// StringSemanticEquals reports whether both values are the same UUID, ignoring case.
func (v UUID) StringSemanticEquals(_ context.Context, newValuable basetypes.StringValuable) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics

	newValue, ok := newValuable.(UUID)
	if !ok {
		diags.AddError(
			"Semantic Equality Check Error",
			"An unexpected value type was received while performing semantic equality checks. "+
				"Please report this to the provider developers.\n\n"+
				"Expected Value Type: "+fmt.Sprintf("%T", v)+"\n"+
				"Got Value Type: "+fmt.Sprintf("%T", newValuable),
		)
		return false, diags
	}

	oldID, err := uuid.Parse(v.ValueString())
	if err != nil {
		return false, diags
	}
	newID, err := uuid.Parse(newValue.ValueString())
	if err != nil {
		return false, diags
	}
	return oldID == newID, diags
}

// ValidateAttribute checks that a known value is a UUID in the 8-4-4-4-12 hex form.
func (v UUID) ValidateAttribute(_ context.Context, req xattr.ValidateAttributeRequest, resp *xattr.ValidateAttributeResponse) {
	if v.IsNull() || v.IsUnknown() {
		return
	}
	if !uuidRegex.MatchString(v.ValueString()) {
		resp.Diagnostics.AddAttributeError(
			req.Path,
			"Invalid UUID",
			fmt.Sprintf("Attribute %s must be a valid UUID (8-4-4-4-12 hex format), got: %s", req.Path, v.ValueString()),
		)
	}
}

// ValueUUID returns the value as a uuid.UUID. It returns an error diagnostic when the value is
// null, unknown or not a UUID.
func (v UUID) ValueUUID() (uuid.UUID, diag.Diagnostics) {
	var diags diag.Diagnostics
	switch {
	case v.IsNull():
		diags.AddError("Invalid UUID", "The UUID value is null. Please report this to the provider developers.")
		return uuid.Nil, diags
	case v.IsUnknown():
		diags.AddError("Invalid UUID", "The UUID value is unknown. Please report this to the provider developers.")
		return uuid.Nil, diags
	}
	id, err := uuid.Parse(v.ValueString())
	if err != nil {
		diags.AddError("Invalid UUID", fmt.Sprintf("%q is not a valid UUID: %s", v.ValueString(), err))
		return uuid.Nil, diags
	}
	return id, diags
}

// NewUUIDNull returns a null UUID value.
func NewUUIDNull() UUID {
	return UUID{StringValue: basetypes.NewStringNull()}
}

// NewUUIDUnknown returns an unknown UUID value.
func NewUUIDUnknown() UUID {
	return UUID{StringValue: basetypes.NewStringUnknown()}
}

// NewUUIDValue returns a known UUID value in canonical form (lowercase, hyphenated), as the API returns it.
func NewUUIDValue(id uuid.UUID) UUID {
	return UUID{StringValue: basetypes.NewStringValue(id.String())}
}
