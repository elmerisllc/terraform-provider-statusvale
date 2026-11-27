package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/elmerisllc/terraform-provider-statusvale/internal/client"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = (*serviceResource)(nil)
	_ resource.ResourceWithConfigure   = (*serviceResource)(nil)
	_ resource.ResourceWithImportState = (*serviceResource)(nil)
)

func NewServiceResource() resource.Resource { return &serviceResource{} }

type serviceResource struct{ d *Data }

type serviceModel struct {
	ID           types.String `tfsdk:"id"`
	Product      types.String `tfsdk:"product"`
	Name         types.String `tfsdk:"name"`
	Group        types.String `tfsdk:"group"`
	Description  types.String `tfsdk:"description"`
	StatusSource types.String `tfsdk:"status_source"`
	Position     types.Int64  `tfsdk:"position"`
	Status       types.String `tfsdk:"status"`
}

func (r *serviceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service"
}

func (r *serviceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A service (component) shown on a status page. Terraform manages what the service is, not what state it is in: the `status` changes outside Terraform " +
			"(probes write it for `status_source = \"probes\"`, you or an incident write it otherwise), so it is a read-only attribute and manual status changes, incidents and maintenances are not managed by Terraform. " +
			"Incidents are created only through the API or MCP.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, Description: "Service id.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"product": schema.StringAttribute{Required: true, Description: "Id (or slug) of the product the service belongs to. Changing it replaces the service.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"name":    schema.StringAttribute{Required: true, Description: "Name of the service (1 to 100 characters)."},
			"group":   schema.StringAttribute{Optional: true, Description: "Group heading the service is listed under (1 to 100 characters). Remove the argument to ungroup it."},
			"description": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString(""), Description: "Short description (up to 2000 characters).",
			},
			"status_source": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("self"),
				Description: "`self` (default): its status is what you set by hand or through an incident; probes feed a private connectivity view only. `probes`: only the probe collector writes the status; the service is `major_outage` only when every probe location is down (see `probe_rules` of the product).",
				Validators:  []validator.String{stringvalidator.OneOf("self", "probes")},
			},
			"position": schema.Int64Attribute{
				Optional: true, Computed: true, Description: "Sort position on the page (0 to 10000). Default: after the existing services.",
				Validators:    []validator.Int64{int64validator.Between(0, 10000)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"status": schema.StringAttribute{Computed: true, Description: "Current status: `operational`, `degraded_performance`, `partial_outage` or `major_outage`. Read-only; it changes outside Terraform."},
		},
	}
}

func (r *serviceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.d = configure(req.ProviderData, &resp.Diagnostics)
}

func (m *serviceModel) fill(s *client.Service) {
	m.ID = types.StringValue(s.ID)
	m.Name = types.StringValue(s.Name)
	m.Group = ptrString(s.Group)
	m.Description = types.StringValue(s.Description)
	m.StatusSource = types.StringValue(s.StatusSource)
	m.Position = types.Int64Value(s.Position)
	m.Status = types.StringValue(s.Status)
}

func (r *serviceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serviceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"name": plan.Name.ValueString(), "description": plan.Description.ValueString(), "statusSource": plan.StatusSource.ValueString()}
	if !plan.Group.IsNull() {
		body["group"] = plan.Group.ValueString()
	}
	if !plan.Position.IsUnknown() && !plan.Position.IsNull() {
		body["position"] = plan.Position.ValueInt64()
	}
	s, err := r.d.Client.CreateService(ctx, plan.Product.ValueString(), body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not create the service", err)
		return
	}
	plan.fill(s)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *serviceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st serviceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.d.Client.GetService(ctx, st.Product.ValueString(), st.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not read the service", err)
		return
	}
	st.fill(s)
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *serviceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st serviceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{
		"name": plan.Name.ValueString(), "group": stringPtr(plan.Group), "description": plan.Description.ValueString(),
		"statusSource": plan.StatusSource.ValueString(),
	}
	if !plan.Position.IsUnknown() && !plan.Position.IsNull() {
		body["position"] = plan.Position.ValueInt64()
	}
	s, err := r.d.Client.PatchService(ctx, st.Product.ValueString(), st.ID.ValueString(), body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not update the service", err)
		return
	}
	plan.fill(s)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *serviceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st serviceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.d.Client.DeleteService(ctx, st.Product.ValueString(), st.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		apiErrorDiag(&resp.Diagnostics, "Could not delete the service", err)
	}
}

// ImportState takes `<product id or slug>/<service id>`.
func (r *serviceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(strings.TrimSpace(req.ID), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("Expected `<product id or slug>/<service id>`, got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("product"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
}
