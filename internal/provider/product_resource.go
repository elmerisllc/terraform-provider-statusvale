package provider

import (
	"context"
	"strings"

	"github.com/elmerisllc/terraform-provider-statusvale/internal/client"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = (*productResource)(nil)
	_ resource.ResourceWithConfigure   = (*productResource)(nil)
	_ resource.ResourceWithImportState = (*productResource)(nil)
)

func NewProductResource() resource.Resource { return &productResource{} }

type productResource struct{ d *Data }

type productModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Slug        types.String `tfsdk:"slug"`
	Address     types.String `tfsdk:"address"`
	Description types.String `tfsdk:"description"`
	ProbeRules  types.Object `tfsdk:"probe_rules"`
	LogoURL     types.String `tfsdk:"logo_url"`
	WebsiteURL  types.String `tfsdk:"website_url"`
	AddressURL  types.String `tfsdk:"address_url"`
}

var (
	probeRulesTypes   = map[string]attr.Type{"confirmations": types.Int64Type}
	dnsTypes          = map[string]attr.Type{"type": types.StringType, "name": types.StringType, "target": types.StringType}
	registrationTypes = map[string]attr.Type{"status": types.StringType, "ssl_status": types.StringType, "error": types.StringType}
)

func (r *productResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_product"
}

func (r *productResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A status page (a product in the API). It is live at once at `https://<address>.statusvale.com`. To serve it from your own host name as well, add a `statusvale_custom_domain` resource for the page. " +
			"Deleting a product deletes its services, probes, incidents, maintenances, webhooks and custom domain.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, Description: "Product id.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, Description: "Display name of the page (1 to 100 characters)."},
			"slug": schema.StringAttribute{
				Optional: true, Computed: true,
				Description:   "Short name used in API paths (lowercase letters, digits and hyphens, 1 to 40 characters). Default: derived from `name`. It cannot be changed: a new slug replaces the product.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"address": schema.StringAttribute{
				Optional: true, Computed: true,
				Description:   "Default address: the page is live at `https://<address>.statusvale.com` (3 to 40 lowercase letters, digits and hyphens, no double hyphen, not a reserved name). Default: the slug, with a random suffix when it is taken. A new address is live at once and the old one stops working.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"description": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), Description: "Short description shown on the page (up to 2000 characters)."},
			"probe_rules": schema.SingleNestedAttribute{
				Optional: true, Computed: true,
				Description: "How probes decide the status of the page's probe-driven services (`status_source = \"probes\"`).",
				Default:     objectdefault.StaticValue(types.ObjectValueMust(probeRulesTypes, map[string]attr.Value{"confirmations": types.Int64Value(2)})),
				Attributes: map[string]schema.Attribute{
					"confirmations": schema.Int64Attribute{
						Optional: true, Computed: true, Default: int64default.StaticInt64(2),
						Description: "Consecutive failed checks that turn a probe location down, and successful checks that turn it up (1 to 10, default 2). A service is `major_outage` only when every probe location is down. With standard probes (every 5 minutes) the default makes a change show 5 to 10 minutes after the service really changed.",
						Validators:  []validator.Int64{int64validator.Between(1, 10)},
					},
				},
			},
			"logo_url":    schema.StringAttribute{Optional: true, Description: "https URL of the page logo (png, jpg, svg or webp, up to 2,048 characters, no credentials). Shown before the page name. Use an image that reads on both the light and the dark theme. Remove the argument to remove the logo."},
			"website_url": schema.StringAttribute{Optional: true, Description: "https URL of your own website (up to 2,048 characters, no credentials). The page shows a \"Back to <host>\" link to it. Remove the argument to remove the link."},
			"address_url": schema.StringAttribute{Computed: true, Description: "`https://<address>.statusvale.com`."},
		},
	}
}

func (r *productResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.d = configure(req.ProviderData, &resp.Diagnostics)
}

// fill copies an API product into the model.
func (m *productModel) fill(p *client.Product) {
	m.ID = types.StringValue(p.ID)
	m.Name = types.StringValue(p.Name)
	m.Slug = types.StringValue(p.Slug)
	m.Address = types.StringValue(p.Address)
	m.Description = types.StringValue(p.Description)
	m.ProbeRules = types.ObjectValueMust(probeRulesTypes, map[string]attr.Value{"confirmations": types.Int64Value(p.ProbeRules.Confirmations)})
	m.LogoURL = ptrString(p.LogoURL)
	m.WebsiteURL = ptrString(p.WebsiteURL)
	m.AddressURL = types.StringValue(p.AddressURL)
}

// nullableString is the value for a PATCH field: the string, or JSON null (which removes the setting) when the argument is not set.
func nullableString(s types.String) any {
	if s.IsNull() || s.IsUnknown() {
		return nil
	}
	return s.ValueString()
}

func confirmations(ctx context.Context, o types.Object) int64 {
	var v struct {
		Confirmations types.Int64 `tfsdk:"confirmations"`
	}
	if o.IsNull() || o.IsUnknown() || o.As(ctx, &v, basicObjectOptions) != nil || v.Confirmations.IsNull() || v.Confirmations.IsUnknown() {
		return 2
	}
	return v.Confirmations.ValueInt64()
}

func (r *productResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan productModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"name": plan.Name.ValueString(), "description": plan.Description.ValueString(), "probeRules": map[string]any{"confirmations": confirmations(ctx, plan.ProbeRules)}}
	if !plan.LogoURL.IsNull() {
		body["logoUrl"] = plan.LogoURL.ValueString()
	}
	if !plan.WebsiteURL.IsNull() {
		body["websiteUrl"] = plan.WebsiteURL.ValueString()
	}
	if !plan.Slug.IsUnknown() && !plan.Slug.IsNull() {
		body["slug"] = plan.Slug.ValueString()
	}
	if !plan.Address.IsUnknown() && !plan.Address.IsNull() {
		body["address"] = plan.Address.ValueString()
	}
	p, err := r.d.Client.CreateProduct(ctx, body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not create the product", err)
		return
	}
	plan.fill(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *productResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st productModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := r.d.Client.GetProduct(ctx, st.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not read the product", err)
		return
	}
	st.fill(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *productResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st productModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"name": plan.Name.ValueString(), "description": plan.Description.ValueString(), "probeRules": map[string]any{"confirmations": confirmations(ctx, plan.ProbeRules)}}
	body["logoUrl"] = nullableString(plan.LogoURL)
	body["websiteUrl"] = nullableString(plan.WebsiteURL)
	if !plan.Address.IsUnknown() && !plan.Address.IsNull() && !plan.Address.Equal(st.Address) {
		body["address"] = plan.Address.ValueString()
	}
	p, err := r.d.Client.PatchProduct(ctx, st.ID.ValueString(), body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not update the product", err)
		return
	}
	plan.fill(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *productResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st productModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.d.Client.DeleteProduct(ctx, st.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		apiErrorDiag(&resp.Diagnostics, "Could not delete the product", err)
	}
}

// ImportState takes the product id (the slug works too: Read stores the real id).
func (r *productResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), strings.TrimSpace(req.ID))...)
}
