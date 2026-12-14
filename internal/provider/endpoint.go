package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/topotal/waroom-client-go/waroom"
)

// resolveEndpoint picks the Waroom API endpoint from the provider attribute, then the
// WAROOM_API_ENDPOINT env var, then waroom.DefaultBaseURL.
// It always resolves a value because waroom.WithBaseURL("") would overwrite the SDK default with "".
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
	return waroom.DefaultBaseURL
}
