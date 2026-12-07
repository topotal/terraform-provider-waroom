/* JSON example response from the API
"labels": [
   {
       "uuid": "7dcf90f0-de30-4bd3-a797-3d53cef7ec7d",
       "name": "ないとぅー",
       "color": "E03708",
       "created_at": "2025-09-08T13:42:28.000Z",
       "updated_at": "2025-09-08T13:42:28.000Z"
   }
]
*/

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/topotal/terraform-provider-waroom/internal/uuidtypes"
	"github.com/topotal/waroom-client-go/waroom"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ datasource.DataSource = &ServiceLabelDataSource{}

func NewServiceLabelDataSource() datasource.DataSource {
	return &ServiceLabelDataSource{}
}

// ServiceLabelDataSource defines the data source implementation.
type ServiceLabelDataSource struct {
	client *waroom.Client
}

// ServiceLabelDataSourceModel describes the data source data model.
type ServiceLabelDataSourceModel struct {
	ServiceName types.String   `tfsdk:"service_name"`
	UUID        uuidtypes.UUID `tfsdk:"uuid"`
	Name        types.String   `tfsdk:"name"`
	Color       types.String   `tfsdk:"color"`
	CreatedAt   types.String   `tfsdk:"created_at"`
	UpdatedAt   types.String   `tfsdk:"updated_at"`
}

func (d *ServiceLabelDataSource) Metadata(ctx context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_label"
}

func (d *ServiceLabelDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Retrieves information about a Waroom service label. Use this data source to get details about an existing label within a service.\n\n" +
			"This is useful when you need to reference label properties (like UUID or color) that were created outside of Terraform, " +
			"or when you want to use label information from one service in another part of your configuration.",

		Attributes: map[string]schema.Attribute{
			"service_name": schema.StringAttribute{
				MarkdownDescription: "The name of the Waroom service containing the label.",
				Required:            true,
			},
			"uuid": schema.StringAttribute{
				CustomType:          uuidtypes.UUIDType{},
				MarkdownDescription: "The unique identifier (UUID) of the label.",
				Computed:            true,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The display name of the label to look up.",
				Required:            true,
			},
			"color": schema.StringAttribute{
				MarkdownDescription: "The color of the label in hex format without the `#` prefix.",
				Computed:            true,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "The timestamp when the label was created.",
				Computed:            true,
			},
			"updated_at": schema.StringAttribute{
				MarkdownDescription: "The timestamp when the label was last updated.",
				Computed:            true,
			},
		},
	}
}

func (d *ServiceLabelDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*waroom.Client)

	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected *Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)

		return
	}

	d.client = client
}

func (d *ServiceLabelDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {

	// Read Terraform configuration data into the model
	var data ServiceLabelDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Info(ctx, "mapping", map[string]any{
		"uuid":  data.UUID.ValueString(),
		"name":  data.Name.ValueString(),
		"color": data.Color.ValueString(),
	})

	svc := d.client.Labels
	params := waroom.ListServiceLabelsParams{}

	if !data.ServiceName.IsNull() && !data.ServiceName.IsUnknown() {
		params.Name = data.ServiceName.ValueString()
	} else {
		resp.Diagnostics.AddError(
			"Service Name Required",
			"The service_name attribute is required.",
		)
		return
	}

	labels, err := svc.List(ctx, params)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("ListServiceLabels, got error: %s", err))
		return
	}

	for _, label := range labels {
		// API response to model
		if label.UUID.String() == data.UUID.ValueString() || label.Name == data.Name.ValueString() {
			data.UUID = uuidtypes.NewUUIDValue(label.UUID)
			data.Color = types.StringValue(label.Color)
			data.CreatedAt = types.StringValue(label.CreatedAt.String())
			data.Name = types.StringValue(label.Name)

			// data.UpdateAt = types.StringValue(label.UpdatedAt.Value.String())
		}
	}
	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
