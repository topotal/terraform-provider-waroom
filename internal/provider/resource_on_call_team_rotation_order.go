package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/topotal/waroom-client-go/waroom"

	"github.com/topotal/terraform-provider-waroom/internal/uuidtypes"
)

var (
	_ resource.Resource                = &OnCallTeamRotationOrderResource{}
	_ resource.ResourceWithConfigure   = &OnCallTeamRotationOrderResource{}
	_ resource.ResourceWithImportState = &OnCallTeamRotationOrderResource{}
)

// NewOnCallTeamRotationOrderResource is a helper to simplify provider implementation.
func NewOnCallTeamRotationOrderResource() resource.Resource {
	return &OnCallTeamRotationOrderResource{}
}

// OnCallTeamRotationOrderResource is the resource implementation.
type OnCallTeamRotationOrderResource struct {
	client *waroom.Client
}

// OnCallTeamRotationOrderResourceModel describes the resource data model.
type OnCallTeamRotationOrderResourceModel struct {
	Id            types.String   `tfsdk:"id"`
	TeamUUID      uuidtypes.UUID `tfsdk:"team_uuid"`
	RotationUUIDs types.List     `tfsdk:"rotation_uuids"`
}

// Metadata returns the resource type name.
func (r *OnCallTeamRotationOrderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_on_call_team_rotation_order"
}

func (r *OnCallTeamRotationOrderResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
func (r *OnCallTeamRotationOrderResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the order of the rotations of a Waroom on-call team. " +
			"The order is the priority: when the active times of rotations overlap, the on-duty participant of the earlier rotation is called.\n\n" +
			"The rotations in `rotation_uuids` are placed first, in that order. Rotations of the team that are not listed " +
			"(e.g. one being deleted in the same apply) are placed after them, keeping their current order. " +
			"Destroying this resource only removes it from the state; the order in Waroom is kept.",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The UUID of the on-call team. This is an alias for `team_uuid`.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"team_uuid": schema.StringAttribute{
				CustomType:          uuidtypes.UUIDType{},
				MarkdownDescription: "The UUID of the on-call team. Changing this forces a new resource to be created.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"rotation_uuids": schema.ListAttribute{
				MarkdownDescription: "The UUIDs of the team's rotations, in priority order (e.g. `waroom_on_call_rotation.example.uuid`). " +
					"Every UUID must be a rotation of the team.",
				ElementType: uuidtypes.UUIDType{},
				Required:    true,
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1),
					listvalidator.UniqueValues(),
				},
			},
		},
	}
}

// Create creates the resource and sets the initial Terraform state.
func (r *OnCallTeamRotationOrderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan OnCallTeamRotationOrderResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(ctx, plan, &resp.State, &resp.Diagnostics)
}

// Read refreshes the Terraform state with the latest data.
func (r *OnCallTeamRotationOrderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data OnCallTeamRotationOrderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	teamID, diags := data.TeamUUID.ValueUUID()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	team, err := r.client.OnCallTeams.Get(ctx, waroom.GetOnCallTeamParams{UUID: teamID})
	if err != nil {
		var apiErr *waroom.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("GetOnCallTeam, got error: %s", err))
		return
	}

	// After import, nothing is listed yet, so the whole order is read.
	var listed []uuid.UUID
	if !data.RotationUUIDs.IsNull() && !data.RotationUUIDs.IsUnknown() {
		listed, diags = onCallRotationOrderUUIDs(ctx, data.RotationUUIDs)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	state, diags := onCallTeamRotationOrderState(ctx, teamID, onCallTeamRotationUUIDs(team), listed)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update updates the resource and sets the updated Terraform state on success.
func (r *OnCallTeamRotationOrderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan OnCallTeamRotationOrderResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(ctx, plan, &resp.State, &resp.Diagnostics)
}

// write sets the order in Waroom (listed rotations first, then the others) and stores it.
func (r *OnCallTeamRotationOrderResource) write(ctx context.Context, plan OnCallTeamRotationOrderResourceModel, state interface {
	Set(context.Context, interface{}) diag.Diagnostics
}, diags *diag.Diagnostics) {
	teamID, d := plan.TeamUUID.ValueUUID()
	diags.Append(d...)
	listed, d := onCallRotationOrderUUIDs(ctx, plan.RotationUUIDs)
	diags.Append(d...)
	if diags.HasError() {
		return
	}

	team, err := r.client.OnCallTeams.Get(ctx, waroom.GetOnCallTeamParams{UUID: teamID})
	if err != nil {
		diags.AddError("Client Error", fmt.Sprintf("GetOnCallTeam, got error: %s", err))
		return
	}

	order := onCallRotationFullOrder(listed, onCallTeamRotationUUIDs(team))
	reordered, err := r.client.OnCallTeams.UpdateRotationOrder(ctx,
		waroom.UpdateOnCallRotationOrderReq{RotationUuids: order},
		waroom.UpdateOnCallRotationOrderParams{UUID: teamID})
	if err != nil {
		diags.AddError("Client Error", fmt.Sprintf("UpdateOnCallRotationOrder, got error: %s", err))
		return
	}

	actual := make([]onCallPositionedRotation, 0, len(reordered.Rotations))
	for _, rot := range reordered.Rotations {
		actual = append(actual, onCallPositionedRotation{UUID: rot.UUID, Position: rot.Position})
	}
	newState, d := onCallTeamRotationOrderState(ctx, teamID, sortedRotationUUIDs(actual), listed)
	diags.Append(d...)
	if diags.HasError() {
		return
	}

	tflog.Info(ctx, "updated on-call team rotation order", map[string]interface{}{
		"team_uuid": teamID.String(),
		"rotations": len(order),
	})

	diags.Append(state.Set(ctx, &newState)...)
}

// Delete only removes the resource from the state: an order cannot be deleted, and the current one is kept.
func (r *OnCallTeamRotationOrderResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

// ImportState imports the rotation order of an existing on-call team into Terraform state.
//
// The import ID is the UUID of the on-call team. After import, rotation_uuids lists every rotation of the team.
//
// Example:
//
//	terraform import waroom_on_call_team_rotation_order.example 123e4567-e89b-12d3-a456-426614174000
func (r *OnCallTeamRotationOrderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, err := parseUUIDImportID(req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid Import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("team_uuid"), id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

type onCallPositionedRotation struct {
	UUID     uuid.UUID
	Position int
}

// onCallTeamRotationUUIDs returns the UUIDs of the team's rotations in position order.
func onCallTeamRotationUUIDs(team *waroom.OnCallTeam) []uuid.UUID {
	rotations := make([]onCallPositionedRotation, 0, len(team.Rotations))
	for _, rot := range team.Rotations {
		rotations = append(rotations, onCallPositionedRotation{UUID: rot.UUID, Position: rot.Position})
	}
	return sortedRotationUUIDs(rotations)
}

func sortedRotationUUIDs(rotations []onCallPositionedRotation) []uuid.UUID {
	sort.SliceStable(rotations, func(i, j int) bool { return rotations[i].Position < rotations[j].Position })
	out := make([]uuid.UUID, len(rotations))
	for i, rot := range rotations {
		out[i] = rot.UUID
	}
	return out
}

// onCallRotationFullOrder returns the order to send: the listed rotations first, then the team's other
// rotations in their current order. The API requires every rotation of the team exactly once, while
// Terraform updates this resource before it destroys a rotation removed from the configuration.
// A listed UUID that is not a rotation of the team is sent as is, so that the API reports it.
func onCallRotationFullOrder(listed, current []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(listed))
	out := make([]uuid.UUID, 0, len(listed)+len(current))
	for _, id := range listed {
		seen[id] = true
		out = append(out, id)
	}
	for _, id := range current {
		if !seen[id] {
			out = append(out, id)
		}
	}
	return out
}

// onCallRotationOrderForState returns the rotation_uuids to store from the team's current order.
//
// With no listed rotations (after import), it is the whole order. Otherwise it is the order up to the last
// listed rotation: rotations that are not listed but placed after all listed ones (e.g. added by another
// configuration) are left out, while any placed before or between them, or a reordering of the listed ones,
// shows as a change. A listed rotation that no longer exists is left out too.
func onCallRotationOrderForState(current, listed []uuid.UUID) []uuid.UUID {
	if listed == nil {
		return current
	}
	isListed := make(map[uuid.UUID]bool, len(listed))
	for _, id := range listed {
		isListed[id] = true
	}
	last := -1
	for i, id := range current {
		if isListed[id] {
			last = i
		}
	}
	return current[:last+1]
}

func onCallTeamRotationOrderState(ctx context.Context, teamID uuid.UUID, current, listed []uuid.UUID) (OnCallTeamRotationOrderResourceModel, diag.Diagnostics) {
	ids := onCallRotationOrderForState(current, listed)
	values := make([]uuidtypes.UUID, len(ids))
	for i, id := range ids {
		values[i] = uuidtypes.NewUUIDValue(id)
	}
	list, diags := types.ListValueFrom(ctx, uuidtypes.UUIDType{}, values)
	return OnCallTeamRotationOrderResourceModel{
		Id:            types.StringValue(teamID.String()),
		TeamUUID:      uuidtypes.NewUUIDValue(teamID),
		RotationUUIDs: list,
	}, diags
}

func onCallRotationOrderUUIDs(ctx context.Context, list types.List) ([]uuid.UUID, diag.Diagnostics) {
	var values []uuidtypes.UUID
	diags := list.ElementsAs(ctx, &values, false)
	out := make([]uuid.UUID, 0, len(values))
	for _, v := range values {
		id, d := v.ValueUUID()
		diags.Append(d...)
		out = append(out, id)
	}
	return out, diags
}
