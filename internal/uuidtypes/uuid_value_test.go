package uuidtypes

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework/attr/xattr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

const canonical = "550e8400-e29b-41d4-a716-446655440000"

func stringUUID(s string) UUID {
	return UUID{StringValue: basetypes.NewStringValue(s)}
}

func TestUUID_ValidateAttribute(t *testing.T) {
	valid := []UUID{
		stringUUID(canonical),
		stringUUID("550E8400-E29B-41D4-A716-446655440000"),
		stringUUID("01890a5d-ac96-774b-bcce-b302099a8057"), // v7 (RFC 9562)
		stringUUID("00000000-0000-0000-0000-000000000000"), // nil UUID
		stringUUID("ffffffff-ffff-ffff-ffff-ffffffffffff"), // max UUID
		NewUUIDNull(),
		NewUUIDUnknown(),
	}
	for _, v := range valid {
		resp := xattr.ValidateAttributeResponse{}
		v.ValidateAttribute(context.Background(), xattr.ValidateAttributeRequest{Path: path.Root("uuid")}, &resp)
		if resp.Diagnostics.HasError() {
			t.Errorf("ValidateAttribute(%s): unexpected error: %v", v, resp.Diagnostics)
		}
	}

	invalid := []string{
		"",
		"not-a-uuid",
		"550e8400e29b41d4a716446655440000",              // no hyphens
		"{550e8400-e29b-41d4-a716-446655440000}",        // braces
		"urn:uuid:550e8400-e29b-41d4-a716-446655440000", // URN
		"550e8400-e29b-41d4-a716-44665544000g",
	}
	for _, s := range invalid {
		resp := xattr.ValidateAttributeResponse{}
		stringUUID(s).ValidateAttribute(context.Background(), xattr.ValidateAttributeRequest{Path: path.Root("uuid")}, &resp)
		if !resp.Diagnostics.HasError() {
			t.Errorf("ValidateAttribute(%q): want an error", s)
		}
	}
}

func TestUUID_StringSemanticEquals(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{canonical, canonical, true},
		{canonical, "550E8400-E29B-41D4-A716-446655440000", true},
		{canonical, "550e8400-e29b-41d4-a716-446655440001", false},
		{canonical, "not-a-uuid", false},
	}
	for _, tt := range tests {
		got, diags := stringUUID(tt.a).StringSemanticEquals(context.Background(), stringUUID(tt.b))
		if diags.HasError() {
			t.Fatalf("StringSemanticEquals(%q, %q): %v", tt.a, tt.b, diags)
		}
		if got != tt.want {
			t.Errorf("StringSemanticEquals(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}

	if _, diags := stringUUID(canonical).StringSemanticEquals(context.Background(), basetypes.NewStringValue(canonical)); !diags.HasError() {
		t.Error("StringSemanticEquals with a non-UUID value: want an error")
	}
}

func TestUUID_ValueUUID(t *testing.T) {
	want := uuid.MustParse(canonical)

	got, diags := stringUUID("550E8400-E29B-41D4-A716-446655440000").ValueUUID()
	if diags.HasError() || got != want {
		t.Errorf("ValueUUID() = (%s, %v), want (%s, no error)", got, diags, want)
	}

	for name, v := range map[string]UUID{
		"null":    NewUUIDNull(),
		"unknown": NewUUIDUnknown(),
		"invalid": stringUUID("not-a-uuid"),
	} {
		if _, diags := v.ValueUUID(); !diags.HasError() {
			t.Errorf("ValueUUID() of a %s value: want an error", name)
		}
	}
}

func TestNewUUIDValue(t *testing.T) {
	v := NewUUIDValue(uuid.MustParse("550E8400-E29B-41D4-A716-446655440000"))
	if v.ValueString() != canonical {
		t.Errorf("NewUUIDValue() = %q, want %q", v.ValueString(), canonical)
	}
}

func TestUUIDType_ValueFromTerraform(t *testing.T) {
	ctx := context.Background()
	got, err := UUIDType{}.ValueFromTerraform(ctx, tftypes.NewValue(tftypes.String, canonical))
	if err != nil {
		t.Fatalf("ValueFromTerraform: %s", err)
	}
	if !got.Equal(stringUUID(canonical)) {
		t.Errorf("ValueFromTerraform = %v, want %s", got, canonical)
	}
	if !got.Type(ctx).Equal(UUIDType{}) {
		t.Errorf("Type() = %v, want UUIDType", got.Type(ctx))
	}
}
