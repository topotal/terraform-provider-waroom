package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/topotal/waroom-client-go/waroom"
)

var (
	_ resource.Resource                = &ServiceResource{}
	_ resource.ResourceWithConfigure   = &ServiceResource{}
	_ resource.ResourceWithImportState = &ServiceResource{}
)

// NewServiceResource is a helper to simplify provider implementation.
func NewServiceResource() resource.Resource {
	return &ServiceResource{}
}

// ServiceResource is the resource implementation.
type ServiceResource struct {
	client *waroom.Client
}

// ServiceResourceModel describes the resource data model.
type ServiceResourceModel struct {
	Id                 types.String `tfsdk:"id"`
	Name               types.String `tfsdk:"name"`
	DeletionProtection types.Bool   `tfsdk:"deletion_protection"`
}

// Metadata returns the resource type name.
func (r *ServiceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service"
}

func (r *ServiceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*waroom.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}
	r.client = client
}

// Schema defines the schema for the resource.
func (r *ServiceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Waroom service. A service is the unit that incidents, labels and other settings belong to.\n\n" +
			"~> **Warning:** Deleting a service also deletes its incidents and the other resources that belong to it. " +
			"To protect against accidental deletion, `deletion_protection` defaults to `true`: while it is `true`, " +
			"destroying this resource fails and the service is kept. This also blocks the replacement caused by changing `name`, " +
			"since the Waroom API cannot rename a service. To delete or replace the service, set `deletion_protection = false` and apply first.",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Service ID. This is an alias for `name`, which identifies a service in Waroom.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the service. Letters, digits, underscores, hyphens, Hiragana, Katakana and Kanji are allowed. " +
					"Changing this forces a new resource to be created, which deletes the existing service and requires `deletion_protection = false`.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"deletion_protection": schema.BoolAttribute{
				MarkdownDescription: "Whether Terraform is prevented from deleting the service. While this is `true`, destroying or replacing " +
					"this resource fails. This setting exists only in the Terraform state; the Waroom API does not know about it. " +
					"Imported services, and services created by provider versions without this attribute, get `true`. Defaults to `true`.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
			},
		},
	}
}

// deletionProtected reports whether deletion_protection blocks deleting the service.
// A null or unknown value counts as protected, so that state written before the attribute existed never deletes a service.
func deletionProtected(v types.Bool) bool {
	return v.IsNull() || v.IsUnknown() || v.ValueBool()
}

// Create creates the resource and sets the initial Terraform state.
func (r *ServiceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ServiceResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	if resp.Diagnostics.HasError() {
		return
	}

	created, err := r.client.Services.Create(ctx, waroom.CreateServiceReq{
		Name: plan.Name.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("CreateService, got error: %s", err))
		return
	}

	var state ServiceResourceModel
	state.Id = types.StringValue(created.Name)
	state.Name = types.StringValue(created.Name)
	state.DeletionProtection = plan.DeletionProtection

	tflog.Info(ctx, "created service", map[string]interface{}{
		"id":   state.Id.ValueString(),
		"name": state.Name.ValueString(),
	})

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Read refreshes the Terraform state with the latest data.
//
// There is no API to get a single service, so the service is looked up by name in the list.
// deletion_protection is kept from the state; a null value (state written by a provider version
// without the attribute) becomes true.
func (r *ServiceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ServiceResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	services, err := r.client.Services.List(ctx, waroom.ListServicesParams{})
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("ListServices, got error: %s", err))
		return
	}

	var found bool
	for _, service := range services {
		if service.Name == data.Name.ValueString() {
			data.Id = types.StringValue(service.Name)
			data.Name = types.StringValue(service.Name)
			found = true
			break
		}
	}

	if !found {
		resp.State.RemoveResource(ctx)
		return
	}

	if data.DeletionProtection.IsNull() || data.DeletionProtection.IsUnknown() {
		data.DeletionProtection = types.BoolValue(true)
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// Update updates deletion_protection, the only attribute that can change in place.
// It exists only in the Terraform state, so no API is called.
func (r *ServiceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan ServiceResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete deletes the service unless deletion_protection is enabled.
//
// The Waroom API also deletes the incidents and other resources that belong to the service.
func (r *ServiceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ServiceResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)

	if resp.Diagnostics.HasError() {
		return
	}

	if deletionProtected(state.DeletionProtection) {
		resp.Diagnostics.AddError(
			"Service Deletion Protected",
			fmt.Sprintf("Cannot delete service %q because deletion_protection is true. "+
				"Deleting a service also deletes its incidents and other resources. "+
				"To delete it, set deletion_protection = false and apply, then destroy or replace it.", state.Name.ValueString()),
		)
		return
	}

	err := r.client.Services.Delete(ctx, waroom.DeleteServiceParams{Name: state.Name.ValueString()})
	if err != nil {
		var apiErr *waroom.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			return
		}
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("DeleteService, got error: %s", err))
		return
	}

	tflog.Info(ctx, "deleted service", map[string]interface{}{
		"name": state.Name.ValueString(),
	})
}

// ImportState imports an existing service into Terraform state.
//
// The import ID is the name of the service. deletion_protection is set to true.
//
// Example:
//
//	terraform import waroom_service.example my-service
func (r *ServiceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("deletion_protection"), true)...)
}
