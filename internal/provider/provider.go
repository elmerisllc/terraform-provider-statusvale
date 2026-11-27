// Package provider is the Terraform provider for Status Vale (terraform-plugin-framework).
package provider

import (
	"context"
	"os"

	"github.com/elmerisllc/terraform-provider-statusvale/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ provider.Provider = (*statusvaleProvider)(nil)

type statusvaleProvider struct{ version string }

// New returns the provider factory used by main and by the tests.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &statusvaleProvider{version: version} }
}

type providerModel struct {
	Endpoint types.String `tfsdk:"endpoint"`
	Token    types.String `tfsdk:"token"`
}

// Data is what resources receive from the provider block.
type Data struct {
	Client *client.Client
}

func (p *statusvaleProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "statusvale"
	resp.Version = p.version
}

func (p *statusvaleProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manage Status Vale (hosted status pages with probes and webhooks): status pages (products), services, probes and webhooks.",
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{
				Optional:    true,
				Description: "Management API base URL. Default `https://statusvale.com/api/v1`; environment variable `STATUSVALE_ENDPOINT`.",
			},
			"token": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: "Management API token (`sv_...`) with scope `manage`. Environment variable `STATUSVALE_TOKEN`.",
			},
		},
	}
}

func (p *statusvaleProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for _, a := range []struct {
		name string
		v    types.String
	}{{"token", cfg.Token}, {"endpoint", cfg.Endpoint}} {
		if a.v.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(a.name), "Unknown value", "The "+a.name+" must be known when the provider is configured (it cannot depend on a resource that is created in the same run).")
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	pick := func(v types.String, env string) string {
		if !v.IsNull() {
			return v.ValueString()
		}
		return os.Getenv(env)
	}
	token := pick(cfg.Token, "STATUSVALE_TOKEN")
	if token == "" {
		resp.Diagnostics.AddAttributeError(path.Root("token"), "Missing API token", "Set `token` in the provider block or the STATUSVALE_TOKEN environment variable (a management token `sv_...` with scope manage).")
		return
	}
	d := &Data{Client: client.New(pick(cfg.Endpoint, "STATUSVALE_ENDPOINT"), token, "terraform-provider-statusvale/"+p.version)}
	resp.ResourceData = d
	resp.DataSourceData = d
}

func (p *statusvaleProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{NewProductResource, NewCustomDomainResource, NewServiceResource, NewProbeResource, NewWebhookResource}
}

func (p *statusvaleProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewProductDataSource, NewProductsDataSource, NewServiceDataSource, NewServicesDataSource, NewProbeLocationsDataSource, NewBillingDataSource,
	}
}
