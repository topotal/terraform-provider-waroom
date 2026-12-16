package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/topotal/waroom-client-go/waroom"

	"github.com/topotal/terraform-provider-waroom/internal/uuidtypes"
	wvalidator "github.com/topotal/terraform-provider-waroom/internal/validator"
)

var (
	_ resource.Resource                   = &OnCallRotationResource{}
	_ resource.ResourceWithConfigure      = &OnCallRotationResource{}
	_ resource.ResourceWithImportState    = &OnCallRotationResource{}
	_ resource.ResourceWithValidateConfig = &OnCallRotationResource{}
)

const (
	// onCallRotationDefaultIntervalDays is the rotation interval the API uses when interval_days is omitted.
	onCallRotationDefaultIntervalDays = 7

	// onCallRotationStartedAtPrivateKey is the private state key holding the started_at returned by the API.
	// See onCallRotationStartedAt.
	onCallRotationStartedAtPrivateKey = "started_at"
)

var hhmmRegex = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

var onCallRotationTimeSlotAttrTypes = map[string]attr.Type{
	"day_of_week": types.Int64Type,
	"start_time":  types.StringType,
	"end_time":    types.StringType,
}

// NewOnCallRotationResource is a helper to simplify provider implementation.
func NewOnCallRotationResource() resource.Resource {
	return &OnCallRotationResource{}
}

// OnCallRotationResource is the resource implementation.
type OnCallRotationResource struct {
	client *waroom.Client
}

// OnCallRotationResourceModel describes the resource data model.
type OnCallRotationResourceModel struct {
	Id                  types.String   `tfsdk:"id"`
	UUID                uuidtypes.UUID `tfsdk:"uuid"`
	TeamUUID            uuidtypes.UUID `tfsdk:"team_uuid"`
	Timezone            types.String   `tfsdk:"timezone"`
	StartedAt           types.String   `tfsdk:"started_at"`
	ShiftHandoffTime    types.String   `tfsdk:"shift_handoff_time"`
	ShiftHandoffWday    types.Int64    `tfsdk:"shift_handoff_wday"`
	IntervalDays        types.Int64    `tfsdk:"interval_days"`
	ParticipantUserSubs types.List     `tfsdk:"participant_user_subs"`
	TimeSlots           types.Set      `tfsdk:"time_slots"`
}

// OnCallRotationTimeSlotModel describes a time slot of a rotation.
type OnCallRotationTimeSlotModel struct {
	DayOfWeek types.Int64  `tfsdk:"day_of_week"`
	StartTime types.String `tfsdk:"start_time"`
	EndTime   types.String `tfsdk:"end_time"`
}

// Metadata returns the resource type name.
func (r *OnCallRotationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_on_call_rotation"
}

func (r *OnCallRotationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
func (r *OnCallRotationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	hhmm := stringvalidator.RegexMatches(hhmmRegex, "must be a time in HH:MM format (00:00-23:59)")

	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Waroom on-call rotation, which decides who is on duty in an on-call team. " +
			"A team can have several rotations (e.g. one for weekdays and one for weekends). " +
			"A new rotation is added last in the team's order.",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "On-call rotation ID. This is an alias for `uuid`.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"uuid": schema.StringAttribute{
				CustomType:          uuidtypes.UUIDType{},
				MarkdownDescription: "The unique identifier (UUID) of the rotation. This is automatically generated by Waroom.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"team_uuid": schema.StringAttribute{
				CustomType:          uuidtypes.UUIDType{},
				MarkdownDescription: "The UUID of the on-call team the rotation belongs to. Changing this forces a new resource to be created.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"timezone": schema.StringAttribute{
				MarkdownDescription: "The timezone of the rotation, in IANA format (e.g. `Asia/Tokyo`). " +
					"`shift_handoff_time` and `time_slots` are interpreted in this timezone.",
				Required: true,
				Validators: []validator.String{
					wvalidator.Timezone(),
				},
			},
			"started_at": schema.StringAttribute{
				MarkdownDescription: "The date and time the first shift starts, in RFC 3339 format (e.g. `2026-01-05T10:00:00+09:00`). " +
					"Waroom adjusts it to a shift handoff: when `interval_days` is a multiple of 7, to the latest handoff " +
					"(`shift_handoff_wday` and `shift_handoff_time`) at or before this time; otherwise, to `shift_handoff_time` on the same day. " +
					"The configured value is kept in the state, and a change is shown only when the start is changed outside Terraform.",
				Required: true,
			},
			"shift_handoff_time": schema.StringAttribute{
				MarkdownDescription: "The time of day (`HH:MM`) when the shift is handed off to the next participant.",
				Required:            true,
				Validators:          []validator.String{hhmm},
			},
			"shift_handoff_wday": schema.Int64Attribute{
				MarkdownDescription: "The day of the week the shift is handed off (0 is Sunday, 6 is Saturday). " +
					"Required when `interval_days` is a multiple of 7, and must be omitted otherwise.",
				Optional: true,
				Validators: []validator.Int64{
					int64validator.Between(0, 6),
				},
			},
			"interval_days": schema.Int64Attribute{
				MarkdownDescription: fmt.Sprintf("The number of days between shift handoffs (1-14). Defaults to `%d` (weekly).", onCallRotationDefaultIntervalDays),
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(onCallRotationDefaultIntervalDays),
				Validators: []validator.Int64{
					int64validator.Between(1, 14),
				},
			},
			"participant_user_subs": schema.ListAttribute{
				MarkdownDescription: "The `sub` of the users in the rotation, in on-duty order. " +
					"Only users who have verified their phone number can be added. Defaults to no participants.",
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				Default:     listdefault.StaticValue(types.ListValueMust(types.StringType, []attr.Value{})),
				Validators: []validator.List{
					listvalidator.UniqueValues(),
					listvalidator.ValueStringsAre(stringvalidator.LengthAtLeast(1)),
				},
			},
			"time_slots": schema.SetNestedAttribute{
				MarkdownDescription: "The days of the week and times when the rotation is active. Defaults to none, which means always active.",
				Optional:            true,
				Computed:            true,
				Default:             setdefault.StaticValue(types.SetValueMust(types.ObjectType{AttrTypes: onCallRotationTimeSlotAttrTypes}, []attr.Value{})),
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"day_of_week": schema.Int64Attribute{
							MarkdownDescription: "The day of the week (0 is Sunday, 6 is Saturday).",
							Required:            true,
							Validators: []validator.Int64{
								int64validator.Between(0, 6),
							},
						},
						"start_time": schema.StringAttribute{
							MarkdownDescription: "The start time (`HH:MM`).",
							Required:            true,
							Validators:          []validator.String{hhmm},
						},
						"end_time": schema.StringAttribute{
							MarkdownDescription: "The end time (`HH:MM`). A time earlier than `start_time` continues into the next day " +
								"(e.g. `22:00`-`02:00`), and `23:59` includes the end of the day.",
							Required:   true,
							Validators: []validator.String{hhmm},
						},
					},
				},
			},
		},
	}
}

// ValidateConfig checks the rules between attributes that the schema cannot express.
func (r *OnCallRotationResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var startedAt types.String
	var intervalDays, wday types.Int64
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("started_at"), &startedAt)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("interval_days"), &intervalDays)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("shift_handoff_wday"), &wday)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !startedAt.IsNull() && !startedAt.IsUnknown() {
		if _, err := time.Parse(time.RFC3339, startedAt.ValueString()); err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("started_at"), "Invalid Attribute Value",
				fmt.Sprintf("started_at must be in RFC 3339 format (e.g. 2026-01-05T10:00:00+09:00), got: %q", startedAt.ValueString()))
		}
	}
	if msg := validateOnCallRotationShiftHandoffWday(intervalDays, wday); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("shift_handoff_wday"), "Invalid Attribute Combination", msg)
	}
}

// validateOnCallRotationShiftHandoffWday returns an error message when shift_handoff_wday does not fit interval_days,
// or "" when it is valid or cannot be checked yet. A null interval_days means the default.
func validateOnCallRotationShiftHandoffWday(intervalDays, wday types.Int64) string {
	if intervalDays.IsUnknown() || wday.IsUnknown() {
		return ""
	}
	interval := int64(onCallRotationDefaultIntervalDays)
	if !intervalDays.IsNull() {
		interval = intervalDays.ValueInt64()
	}
	weekly := interval%7 == 0
	switch {
	case weekly && wday.IsNull():
		return fmt.Sprintf("shift_handoff_wday is required when interval_days (%d) is a multiple of 7.", interval)
	case !weekly && !wday.IsNull():
		return fmt.Sprintf("shift_handoff_wday must be omitted when interval_days (%d) is not a multiple of 7, "+
			"because the handoff day of the week changes every time.", interval)
	}
	return ""
}

// Create creates the resource and sets the initial Terraform state.
func (r *OnCallRotationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan OnCallRotationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	teamID, diags := plan.TeamUUID.ValueUUID()
	resp.Diagnostics.Append(diags...)
	rot, diags := onCallRotationRequest(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	creq := waroom.CreateOnCallRotationReq{
		Timezone:         rot.Timezone.Value,
		StartedAt:        rot.StartedAt.Value,
		ShiftHandoffTime: rot.ShiftHandoffTime.Value,
		ShiftHandoffWday: rot.ShiftHandoffWday,
		IntervalDays:     rot.IntervalDays,
		Participants:     make([]waroom.CreateOnCallRotationParticipantReq, len(rot.Participants)),
		TimeSlots:        make([]waroom.CreateOnCallRotationTimeSlotReq, len(rot.TimeSlots)),
	}
	for i, p := range rot.Participants {
		creq.Participants[i] = waroom.CreateOnCallRotationParticipantReq(p)
	}
	for i, s := range rot.TimeSlots {
		creq.TimeSlots[i] = waroom.CreateOnCallRotationTimeSlotReq(s)
	}

	created, err := r.client.OnCallRotations.Create(ctx, creq, waroom.CreateOnCallRotationParams{UUID: teamID})
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("CreateOnCallRotation, got error: %s", err))
		return
	}

	// Save the ID first so that the rotation is tracked (and tainted) even if reading it back fails.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), created.UUID.String())...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("uuid"), created.UUID.String())...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("team_uuid"), plan.TeamUUID)...)

	r.readBack(ctx, created.UUID, plan, &resp.State, resp.Private, &resp.Diagnostics, "created on-call rotation")
}

// Read refreshes the Terraform state with the latest data.
func (r *OnCallRotationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data OnCallRotationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id, diags := data.UUID.ValueUUID()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	rotation, err := r.client.OnCallRotations.Get(ctx, waroom.GetOnCallRotationParams{UUID: id})
	if err != nil {
		var apiErr *waroom.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("GetOnCallRotation, got error: %s", err))
		return
	}

	recordedBefore, diags := getOnCallRotationStartedAtPrivate(ctx, req.Private)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	state, diags := onCallRotationStateFromAPI(ctx, rotation, onCallRotationStartedAt(rotation.StartedAt, data.StartedAt, recordedBefore, false))
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	resp.Diagnostics.Append(setOnCallRotationStartedAtPrivate(ctx, resp.Private, rotation.StartedAt)...)
}

// Update updates the resource and sets the updated Terraform state on success.
//
// Every attribute is sent, so participants and time slots removed from the configuration are removed in Waroom.
// The rotation's position in the team does not change.
func (r *OnCallRotationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state OnCallRotationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id, diags := state.UUID.ValueUUID()
	resp.Diagnostics.Append(diags...)
	rot, diags := onCallRotationRequest(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if _, err := r.client.OnCallRotations.Update(ctx, rot, waroom.UpdateOnCallRotationParams{UUID: id}); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("UpdateOnCallRotation, got error: %s", err))
		return
	}

	r.readBack(ctx, id, plan, &resp.State, resp.Private, &resp.Diagnostics, "updated on-call rotation")
}

// readBack reads the rotation after a create or update and stores it with the planned started_at.
func (r *OnCallRotationResource) readBack(
	ctx context.Context,
	id uuid.UUID,
	plan OnCallRotationResourceModel,
	state *tfsdk.State,
	private interface {
		SetKey(context.Context, string, []byte) diag.Diagnostics
	},
	diags *diag.Diagnostics,
	logMessage string,
) {
	rotation, err := r.client.OnCallRotations.Get(ctx, waroom.GetOnCallRotationParams{UUID: id})
	if err != nil {
		diags.AddError("Client Error", fmt.Sprintf("GetOnCallRotation, got error: %s", err))
		return
	}

	newState, d := onCallRotationStateFromAPI(ctx, rotation, onCallRotationStartedAt(rotation.StartedAt, plan.StartedAt, nil, true))
	diags.Append(d...)
	if diags.HasError() {
		return
	}

	tflog.Info(ctx, logMessage, map[string]interface{}{
		"id":        newState.Id.ValueString(),
		"uuid":      newState.UUID.ValueString(),
		"team_uuid": newState.TeamUUID.ValueString(),
	})

	diags.Append(state.Set(ctx, &newState)...)
	diags.Append(setOnCallRotationStartedAtPrivate(ctx, private, rotation.StartedAt)...)
}

// Delete deletes the resource and removes the Terraform state on success.
func (r *OnCallRotationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state OnCallRotationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id, diags := state.UUID.ValueUUID()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.OnCallRotations.Delete(ctx, waroom.DeleteOnCallRotationParams{UUID: id})
	if err != nil {
		var apiErr *waroom.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			return
		}
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("DeleteOnCallRotation, got error: %s", err))
		return
	}
}

// ImportState imports an existing on-call rotation into Terraform state.
//
// The import ID is the UUID of the rotation; team_uuid is read from Waroom.
// After import, started_at is the value adjusted by Waroom.
//
// Example:
//
//	terraform import waroom_on_call_rotation.example 123e4567-e89b-12d3-a456-426614174000
func (r *OnCallRotationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importStateUUID(ctx, req, resp)
}

// onCallRotationRequest builds an update request from the planned rotation. Every field is set,
// and participants and time slots are always sent (an empty list clears them).
func onCallRotationRequest(ctx context.Context, m OnCallRotationResourceModel) (waroom.UpdateOnCallRotationReq, diag.Diagnostics) {
	var diags diag.Diagnostics
	rot := waroom.UpdateOnCallRotationReq{
		Timezone:         waroom.NewOptString(m.Timezone.ValueString()),
		StartedAt:        waroom.NewOptString(m.StartedAt.ValueString()),
		ShiftHandoffTime: waroom.NewOptString(m.ShiftHandoffTime.ValueString()),
		IntervalDays:     waroom.NewOptInt(int(m.IntervalDays.ValueInt64())),
		Participants:     []waroom.UpdateOnCallRotationParticipantReq{},
		TimeSlots:        []waroom.UpdateOnCallRotationTimeSlotReq{},
	}
	if m.ShiftHandoffWday.IsNull() {
		rot.ShiftHandoffWday.SetToNull()
	} else {
		rot.ShiftHandoffWday.SetTo(int(m.ShiftHandoffWday.ValueInt64()))
	}

	var subs []string
	diags.Append(m.ParticipantUserSubs.ElementsAs(ctx, &subs, false)...)
	for i, sub := range subs {
		rot.Participants = append(rot.Participants, waroom.UpdateOnCallRotationParticipantReq{UserSub: sub, Position: i})
	}

	var slots []OnCallRotationTimeSlotModel
	diags.Append(m.TimeSlots.ElementsAs(ctx, &slots, false)...)
	for _, s := range slots {
		rot.TimeSlots = append(rot.TimeSlots, waroom.UpdateOnCallRotationTimeSlotReq{
			DayOfWeek: int(s.DayOfWeek.ValueInt64()),
			StartTime: s.StartTime.ValueString(),
			EndTime:   s.EndTime.ValueString(),
		})
	}
	return rot, diags
}

// onCallRotationStateFromAPI maps an on-call rotation to the resource model, with the started_at to store.
func onCallRotationStateFromAPI(ctx context.Context, rot *waroom.OnCallRotation, startedAt string) (OnCallRotationResourceModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	m := OnCallRotationResourceModel{
		Id:               types.StringValue(rot.UUID.String()),
		UUID:             uuidtypes.NewUUIDValue(rot.UUID),
		TeamUUID:         uuidtypes.NewUUIDValue(rot.TeamUUID),
		Timezone:         types.StringValue(rot.Timezone),
		StartedAt:        types.StringValue(startedAt),
		ShiftHandoffTime: types.StringValue(rot.ShiftHandoffTime),
		ShiftHandoffWday: types.Int64Null(),
		IntervalDays:     types.Int64Value(int64(rot.IntervalDays)),
	}
	if wday, ok := rot.ShiftHandoffWday.Get(); ok {
		m.ShiftHandoffWday = types.Int64Value(int64(wday))
	}

	subs := make([]string, 0, len(rot.Participants))
	for _, participant := range rot.Participants {
		subs = append(subs, participant.User.Sub)
	}
	var d diag.Diagnostics
	m.ParticipantUserSubs, d = types.ListValueFrom(ctx, types.StringType, subs)
	diags.Append(d...)

	slots := make([]OnCallRotationTimeSlotModel, 0, len(rot.TimeSlots))
	for _, s := range rot.TimeSlots {
		slots = append(slots, OnCallRotationTimeSlotModel{
			DayOfWeek: types.Int64Value(int64(s.DayOfWeek)),
			StartTime: types.StringValue(s.StartTime),
			EndTime:   types.StringValue(s.EndTime),
		})
	}
	m.TimeSlots, d = types.SetValueFrom(ctx, types.ObjectType{AttrTypes: onCallRotationTimeSlotAttrTypes}, slots)
	diags.Append(d...)

	return m, diags
}

// onCallRotationStartedAt chooses the started_at to store.
//
// Waroom adjusts started_at to a shift handoff, so the value it returns usually differs from the
// configured one. To avoid a perpetual diff, the configured value is kept:
//   - after create / update (afterWrite), the planned value is stored as is;
//   - in read, the stored value is kept while the API still returns the started_at recorded at the
//     last write or read (recordedBefore). If it changed outside Terraform, or nothing was recorded
//     (e.g. after import), the API value is used.
func onCallRotationStartedAt(api time.Time, prior types.String, recordedBefore *time.Time, afterWrite bool) string {
	apiValue := api.Format(time.RFC3339)
	if prior.IsNull() || prior.IsUnknown() {
		return apiValue
	}
	if afterWrite {
		return prior.ValueString()
	}
	if recordedBefore != nil && recordedBefore.Equal(api) {
		return prior.ValueString()
	}
	if t, err := time.Parse(time.RFC3339, prior.ValueString()); err == nil && t.Equal(api) {
		return prior.ValueString()
	}
	return apiValue
}

func getOnCallRotationStartedAtPrivate(ctx context.Context, p interface {
	GetKey(context.Context, string) ([]byte, diag.Diagnostics)
}) (*time.Time, diag.Diagnostics) {
	b, diags := p.GetKey(ctx, onCallRotationStartedAtPrivateKey)
	if diags.HasError() || len(b) == 0 {
		return nil, diags
	}
	var recorded time.Time
	if err := json.Unmarshal(b, &recorded); err != nil {
		// Treat broken private state as nothing recorded; the API value is used.
		tflog.Warn(ctx, "ignoring unreadable private state", map[string]interface{}{"key": onCallRotationStartedAtPrivateKey, "error": err.Error()})
		return nil, diags
	}
	return &recorded, diags
}

func setOnCallRotationStartedAtPrivate(ctx context.Context, p interface {
	SetKey(context.Context, string, []byte) diag.Diagnostics
}, recorded time.Time) diag.Diagnostics {
	b, err := json.Marshal(recorded)
	if err != nil {
		var diags diag.Diagnostics
		diags.AddError("Internal Error", fmt.Sprintf("encoding private state, got error: %s", err))
		return diags
	}
	return p.SetKey(ctx, onCallRotationStartedAtPrivateKey, b)
}
