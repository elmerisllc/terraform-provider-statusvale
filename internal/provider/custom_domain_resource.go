package provider

import (
	"context"
	"strings"

	"github.com/elmerisllc/terraform-provider-statusvale/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = (*customDomainResource)(nil)
	_ resource.ResourceWithConfigure   = (*customDomainResource)(nil)
	_ resource.ResourceWithImportState = (*customDomainResource)(nil)
)

func NewCustomDomainResource() resource.Resource { return &customDomainResource{} }

type customDomainResource struct{ d *Data }

type customDomainModel struct {
	ID        types.String `tfsdk:"id"`
	Product   types.String `tfsdk:"product"`
	Hostname  types.String `tfsdk:"hostname"`
	DNSRecord types.Object `tfsdk:"dns_record"`
	Status    types.String `tfsdk:"status"`
	SSLStatus types.String `tfsdk:"ssl_status"`
	Error     types.String `tfsdk:"error"`
}

func (r *customDomainResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_custom_domain"
}

func (r *customDomainResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The custom domain of a status page: Status Vale serves the page from your own host name as well. " +
			"Status Vale does not manage DNS and this provider never creates DNS records: your DNS can be hosted anywhere and stays yours. Status Vale gives you the record to create (`dns_record`: name, type `CNAME`, target) and then validates it; " +
			"create it wherever your DNS is hosted (your DNS provider's panel, a registrar panel, any Terraform DNS provider, or by hand). " +
			"`terraform apply` returns while the domain is `pending` and does not wait for the record; `status` becomes `active` on a later refresh or apply, after the record exists and has propagated (a few minutes, longer if your DNS is slow), and `error` carries the reason if validation fails. " +
			"The number of custom domains of an account is limited by its active domain packages, so creating one can fail with \"Custom domain limit reached\"; nothing is created or changed then. A page has at most one custom domain. Destroying this resource removes the domain from the page.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "Id of the product the domain belongs to.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"product": schema.StringAttribute{
				Required: true, Description: "Id (or slug) of the product. Changing it replaces the resource.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"hostname": schema.StringAttribute{
				Required:    true,
				Description: "The host name, lowercase, such as `status.example.com` (not inside `statusvale.com`). Changing it updates the resource in place: the old name stops working and you create the new record.",
			},
			"dns_record": schema.SingleNestedAttribute{
				Computed:    true,
				Description: "The DNS record you create, in your own DNS.",
				Attributes: map[string]schema.Attribute{
					"type":   schema.StringAttribute{Computed: true, Description: "`CNAME`."},
					"name":   schema.StringAttribute{Computed: true, Description: "Record name: the host name."},
					"target": schema.StringAttribute{Computed: true, Description: "Record value (`cname.statusvale.com`)."},
				},
			},
			"status":     schema.StringAttribute{Computed: true, Description: "`pending` until the DNS record exists and has propagated, then `active`; `not_registered` or an error state otherwise. Read again on every refresh or apply; `apply` does not wait."},
			"ssl_status": schema.StringAttribute{Computed: true, Description: "Status of the certificate, issued automatically after the record is validated."},
			"error":      schema.StringAttribute{Computed: true, Description: "Why validation failed, if it did."},
		},
	}
}

func (r *customDomainResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.d = configure(req.ProviderData, &resp.Diagnostics)
}

// fill copies the domain part of an API product into the model.
func (m *customDomainModel) fill(p *client.Product) {
	m.ID = types.StringValue(p.ID)
	m.Hostname = ptrString(p.Domain)
	m.DNSRecord = types.ObjectNull(dnsTypes)
	if p.DNS != nil {
		m.DNSRecord = types.ObjectValueMust(dnsTypes, map[string]attr.Value{"type": types.StringValue(p.DNS.Type), "name": types.StringValue(p.DNS.Name), "target": types.StringValue(p.DNS.Target)})
	}
	m.Status, m.SSLStatus, m.Error = types.StringValue("not_registered"), types.StringNull(), types.StringNull()
	if reg := p.DomainRegistration; reg != nil {
		m.Status, m.SSLStatus, m.Error = types.StringValue(reg.Status), optString(reg.SSLStatus), optString(reg.Error)
	}
}

func (r *customDomainResource) warn(p *client.Product, diags *diag.Diagnostics) {
	if p.DomainRegistration != nil && p.DomainRegistration.Error != "" {
		diags.AddWarning("The custom domain is not valid yet", p.DomainRegistration.Error+"\n\nThe domain is set. Check the host name and the DNS record, then apply or refresh again.")
	}
}

func (r *customDomainResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan customDomainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := r.d.Client.PatchProduct(ctx, plan.Product.ValueString(), map[string]any{"domain": plan.Hostname.ValueString()})
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not set the custom domain", err)
		return
	}
	plan.fill(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	r.warn(p, &resp.Diagnostics)
}

func (r *customDomainResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st customDomainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := r.d.Client.GetProduct(ctx, st.Product.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not read the custom domain", err)
		return
	}
	if p.Domain == nil { // removed outside Terraform
		resp.State.RemoveResource(ctx)
		return
	}
	// GET does not refresh the custom hostname: until it is active, ask for a fresh status.
	if p.DomainRegistration == nil || p.DomainRegistration.Status != "active" {
		if fresh, err := r.d.Client.RegisterDomain(ctx, p.ID); err == nil {
			p = fresh
		}
	}
	st.fill(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *customDomainResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan customDomainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := r.d.Client.PatchProduct(ctx, plan.Product.ValueString(), map[string]any{"domain": plan.Hostname.ValueString()})
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not change the custom domain", err)
		return
	}
	plan.fill(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	r.warn(p, &resp.Diagnostics)
}

func (r *customDomainResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st customDomainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.d.Client.PatchProduct(ctx, st.Product.ValueString(), map[string]any{"domain": nil}); err != nil && !client.IsNotFound(err) {
		apiErrorDiag(&resp.Diagnostics, "Could not remove the custom domain", err)
	}
}

// ImportState takes the product id or slug.
func (r *customDomainResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := strings.TrimSpace(req.ID)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("product"), id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
