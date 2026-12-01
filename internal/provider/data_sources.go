package provider

import (
	"context"
	"fmt"

	"github.com/elmerisllc/terraform-provider-statusvale/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ datasource.DataSourceWithConfigure = (*productDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*productsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*serviceDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*servicesDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*probeLocationsDataSource)(nil)
)

func str(desc string) schema.StringAttribute {
	return schema.StringAttribute{Computed: true, Description: desc}
}

// ---- product

func productComputedAttrs() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"name":        str("Display name."),
		"address":     str("Default address: the page is live at `https://<address>.statusvale.com`."),
		"description": str("Description shown on the page."),
		"domain":      str("Custom domain, null when there is none."),
		"probe_rules": schema.SingleNestedAttribute{Computed: true, Description: "The page's status rule for probe-driven services.", Attributes: map[string]schema.Attribute{
			"confirmations": schema.Int64Attribute{Computed: true, Description: "Consecutive checks that turn a probe location down or up (1 to 10)."},
		}},
		"logo_url":    str("https URL of the page logo, null when there is none."),
		"website_url": str("https URL of the website the page links back to, null when there is none."),
		"url":         str("The page's URL: the custom domain once it is active, else the address."),
		"address_url": str("`https://<address>.statusvale.com`."),
		"dns_record": schema.SingleNestedAttribute{Computed: true, Description: "The DNS record you create for the custom domain, in your own DNS (null without a domain). Status Vale does not manage DNS.", Attributes: map[string]schema.Attribute{
			"type": str("`CNAME`."), "name": str("Record name."), "target": str("Record value."),
		}},
		"domain_registration": schema.SingleNestedAttribute{Computed: true, Description: "Registration of the custom domain (null without a domain).", Attributes: map[string]schema.Attribute{
			"status": str("Registration status."), "ssl_status": str("Certificate status."), "error": str("Error text, if any."),
		}},
	}
}

var productObjectTypes = map[string]attr.Type{
	"id": types.StringType, "name": types.StringType, "slug": types.StringType, "address": types.StringType, "description": types.StringType, "domain": types.StringType,
	"probe_rules": types.ObjectType{AttrTypes: probeRulesTypes}, "logo_url": types.StringType, "website_url": types.StringType, "url": types.StringType, "address_url": types.StringType,
	"dns_record": types.ObjectType{AttrTypes: dnsTypes}, "domain_registration": types.ObjectType{AttrTypes: registrationTypes},
}

type productDataSource struct{ d *Data }

func NewProductDataSource() datasource.DataSource { return &productDataSource{} }

func (s *productDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_product"
}

func (s *productDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := productComputedAttrs()
	attrs["id"] = schema.StringAttribute{Optional: true, Computed: true, Description: "Product id. Set `id` or `slug`."}
	attrs["slug"] = schema.StringAttribute{Optional: true, Computed: true, Description: "Product slug. Set `id` or `slug`."}
	resp.Schema = schema.Schema{Description: "Looks up one status page (product) by id or slug.", Attributes: attrs}
}

func (s *productDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	s.d = configure(req.ProviderData, &resp.Diagnostics)
}

func (s *productDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m productDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ref := m.ID.ValueString()
	if m.ID.IsNull() {
		ref = m.Slug.ValueString()
	}
	if ref == "" {
		resp.Diagnostics.AddError("Missing lookup key", "Set `id` or `slug`.")
		return
	}
	p, err := s.d.Client.GetProduct(ctx, ref)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not read the product", err)
		return
	}
	m.fill(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

type productsDataSource struct{ d *Data }

func NewProductsDataSource() datasource.DataSource { return &productsDataSource{} }

func (s *productsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_products"
}

func (s *productsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := productComputedAttrs()
	attrs["id"] = str("Product id.")
	attrs["slug"] = str("Product slug.")
	resp.Schema = schema.Schema{
		Description: "Lists the status pages (products) of the account.",
		Attributes: map[string]schema.Attribute{
			"products": schema.ListNestedAttribute{Computed: true, Description: "All products, oldest first.", NestedObject: schema.NestedAttributeObject{Attributes: attrs}},
		},
	}
}

func (s *productsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	s.d = configure(req.ProviderData, &resp.Diagnostics)
}

func (s *productsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	ps, err := s.d.Client.ListProducts(ctx)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not list the products", err)
		return
	}
	models := make([]productDataModel, len(ps))
	for i := range ps {
		models[i].fill(&ps[i])
	}
	list, diags := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: productObjectTypes}, models)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, pathProducts, list)...)
}

// ---- service

func serviceComputedAttrs() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"group":         str("Group heading, null when ungrouped."),
		"description":   str("Description."),
		"status_source": str("`self` or `probes`."),
		"position":      schema.Int64Attribute{Computed: true, Description: "Sort position on the page."},
		"status":        str("Current status: `operational`, `degraded_performance`, `partial_outage` or `major_outage`."),
	}
}

var serviceObjectTypes = map[string]attr.Type{
	"id": types.StringType, "product": types.StringType, "name": types.StringType, "group": types.StringType, "description": types.StringType,
	"status_source": types.StringType, "position": types.Int64Type, "status": types.StringType,
}

type serviceDataSource struct{ d *Data }

func NewServiceDataSource() datasource.DataSource { return &serviceDataSource{} }

func (s *serviceDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service"
}

func (s *serviceDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := serviceComputedAttrs()
	attrs["product"] = schema.StringAttribute{Required: true, Description: "Id (or slug) of the product."}
	attrs["id"] = schema.StringAttribute{Optional: true, Computed: true, Description: "Service id. Set `id` or `name`."}
	attrs["name"] = schema.StringAttribute{Optional: true, Computed: true, Description: "Service name (must be unique on the page). Set `id` or `name`."}
	resp.Schema = schema.Schema{Description: "Looks up one service of a status page by id or name.", Attributes: attrs}
}

func (s *serviceDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	s.d = configure(req.ProviderData, &resp.Diagnostics)
}

func (s *serviceDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m serviceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	product := m.Product.ValueString()
	var svc *client.Service
	switch {
	case !m.ID.IsNull():
		got, err := s.d.Client.GetService(ctx, product, m.ID.ValueString())
		if err != nil {
			apiErrorDiag(&resp.Diagnostics, "Could not read the service", err)
			return
		}
		svc = got
	case !m.Name.IsNull():
		all, err := s.d.Client.ListServices(ctx, product)
		if err != nil {
			apiErrorDiag(&resp.Diagnostics, "Could not list the services", err)
			return
		}
		for i := range all {
			if all[i].Name == m.Name.ValueString() {
				if svc != nil {
					resp.Diagnostics.AddError("Ambiguous name", fmt.Sprintf("More than one service is named %q; look it up by `id`.", m.Name.ValueString()))
					return
				}
				svc = &all[i]
			}
		}
		if svc == nil {
			resp.Diagnostics.AddError("Service not found", fmt.Sprintf("No service named %q on this product.", m.Name.ValueString()))
			return
		}
	default:
		resp.Diagnostics.AddError("Missing lookup key", "Set `id` or `name`.")
		return
	}
	m.fill(svc)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

type servicesDataSource struct{ d *Data }

func NewServicesDataSource() datasource.DataSource { return &servicesDataSource{} }

func (s *servicesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_services"
}

func (s *servicesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := serviceComputedAttrs()
	attrs["id"] = str("Service id.")
	attrs["name"] = str("Service name.")
	attrs["product"] = str("Product id (or slug) as given.")
	resp.Schema = schema.Schema{
		Description: "Lists the services of a status page.",
		Attributes: map[string]schema.Attribute{
			"product":  schema.StringAttribute{Required: true, Description: "Id (or slug) of the product."},
			"services": schema.ListNestedAttribute{Computed: true, Description: "The services in page order.", NestedObject: schema.NestedAttributeObject{Attributes: attrs}},
		},
	}
}

func (s *servicesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	s.d = configure(req.ProviderData, &resp.Diagnostics)
}

func (s *servicesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var product types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, pathProduct, &product)...)
	if resp.Diagnostics.HasError() {
		return
	}
	all, err := s.d.Client.ListServices(ctx, product.ValueString())
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not list the services", err)
		return
	}
	models := make([]serviceModel, len(all))
	for i := range all {
		models[i].fill(&all[i])
		models[i].Product = product
	}
	list, diags := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: serviceObjectTypes}, models)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, pathProduct, product)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, pathServices, list)...)
}

// ---- probe locations

type probeLocationsDataSource struct{ d *Data }

func NewProbeLocationsDataSource() datasource.DataSource { return &probeLocationsDataSource{} }

type locationModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Country     types.String `tfsdk:"country"`
	Continent   types.String `tfsdk:"continent"`
	Standard    types.Bool   `tfsdk:"standard"`
	Premium     types.Bool   `tfsdk:"premium"`
	Status      types.String `tfsdk:"status"`
}

var locationObjectTypes = map[string]attr.Type{
	"id": types.StringType, "name": types.StringType, "description": types.StringType, "country": types.StringType, "continent": types.StringType,
	"standard": types.BoolType, "premium": types.BoolType, "status": types.StringType,
}

func (s *probeLocationsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_probe_locations"
}

func (s *probeLocationsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The places a probe can check from, with the probe types offered there now. Every planned location is listed; use `standard` and `premium` to see what can be used today. A known location without a runner of the type fails at probe creation with `location_unavailable`.",
		Attributes: map[string]schema.Attribute{
			"continent": schema.StringAttribute{Optional: true, Description: "Only locations on this continent: `north-america`, `south-america`, `europe`, `middle-east`, `africa`, `asia` or `oceania`."},
			"locations": schema.ListNestedAttribute{Computed: true, Description: "Locations ordered by continent and id.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"id":          str("Location id, for example `us-east`; the value for `locations` of a probe."),
				"name":        str("Display name."),
				"description": str("Description."),
				"country":     str("Country."),
				"continent":   str("Continent."),
				"standard":    schema.BoolAttribute{Computed: true, Description: "Standard probes can run here now."},
				"premium":     schema.BoolAttribute{Computed: true, Description: "Premium probes can run here now."},
				"status":      str("`available` (a type is offered), `coming_soon` or `retired`."),
			}}},
		},
	}
}

func (s *probeLocationsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	s.d = configure(req.ProviderData, &resp.Diagnostics)
}

func (s *probeLocationsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var continent types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, pathContinent, &continent)...)
	if resp.Diagnostics.HasError() {
		return
	}
	locs, err := s.d.Client.ListLocations(ctx, continent.ValueString())
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not list the probe locations", err)
		return
	}
	models := make([]locationModel, len(locs))
	for i, l := range locs {
		models[i] = locationModel{
			ID: types.StringValue(l.ID), Name: types.StringValue(l.Name), Description: types.StringValue(l.Description), Country: types.StringValue(l.Country),
			Continent: types.StringValue(l.Continent), Standard: types.BoolValue(l.Tiers.Standard), Premium: types.BoolValue(l.Tiers.Premium), Status: types.StringValue(l.Status),
		}
	}
	list, diags := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: locationObjectTypes}, models)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, pathContinent, continent)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, pathLocations, list)...)
}

// productDataModel is the read-only view of a product: the resource's fields plus the custom domain.
type productDataModel struct {
	productModel
	Domain             types.String `tfsdk:"domain"`
	URL                types.String `tfsdk:"url"`
	DNSRecord          types.Object `tfsdk:"dns_record"`
	DomainRegistration types.Object `tfsdk:"domain_registration"`
}

func (m *productDataModel) fill(p *client.Product) {
	m.productModel.fill(p)
	m.Domain = ptrString(p.Domain)
	m.URL = types.StringValue(p.URL)
	m.DNSRecord = types.ObjectNull(dnsTypes)
	if p.DNS != nil {
		m.DNSRecord = types.ObjectValueMust(dnsTypes, map[string]attr.Value{"type": types.StringValue(p.DNS.Type), "name": types.StringValue(p.DNS.Name), "target": types.StringValue(p.DNS.Target)})
	}
	m.DomainRegistration = types.ObjectNull(registrationTypes)
	if p.DomainRegistration != nil {
		m.DomainRegistration = types.ObjectValueMust(registrationTypes, map[string]attr.Value{
			"status": types.StringValue(p.DomainRegistration.Status), "ssl_status": types.StringValue(p.DomainRegistration.SSLStatus), "error": types.StringValue(p.DomainRegistration.Error),
		})
	}
}
