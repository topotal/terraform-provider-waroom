package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/topotal/terraform-provider-waroom/internal/utils"
)

// resolveEndpoint picks the Waroom API endpoint from the provider attribute, then the
// WAROOM_API_ENDPOINT env var, then the default endpoint.
// An unknown attribute yields "" so that Configure reports it instead of silently using another endpoint.
func resolveEndpoint(configured types.String, env string) string {
	if configured.IsUnknown() {
		return ""
	}
	if v := configured.ValueString(); v != "" {
		return v
	}
	if env != "" {
		return env
	}
	return utils.WaroomAPIDefaultEndpoint
}
