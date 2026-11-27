package provider

import (
	"context"

	"github.com/elmerisllc/terraform-provider-statusvale/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type billingDataSource struct{ d *Data }

func NewBillingDataSource() datasource.DataSource { return &billingDataSource{} }

type billingModel struct {
	Open       types.Bool   `tfsdk:"open"`
	Status     types.String `tfsdk:"status"`
	Domains    types.Object `tfsdk:"domains"`
	ProbePacks types.Object `tfsdk:"probe_packs"`
}

var (
	billingDomainsTypes = map[string]attr.Type{"bought": types.Int64Type, "free": types.Int64Type, "allowed": types.Int64Type, "in_use": types.Int64Type}
	probePacksTypes     = map[string]attr.Type{"standard": types.Int64Type, "premium": types.Int64Type}
)

func (s *billingDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_billing"
}

func (s *billingDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "What the account has bought and how much of it is in use, read-only. Use it to check the custom domain allowance before applying, for example in a `precondition`. " +
			"Only accounts created by sign-up have billing; for other accounts the API answers 404 and reading this data source fails.",
		Attributes: map[string]schema.Attribute{
			"open":   schema.BoolAttribute{Computed: true, Description: "Whether buying is open. While it is closed, one custom domain per account is free."},
			"status": str("Subscription status: `none`, `active`, `trialing`, `past_due`, `canceled` and so on."),
			"domains": schema.SingleNestedAttribute{Computed: true, Description: "Custom domains. A new custom domain needs `in_use < allowed`.", Attributes: map[string]schema.Attribute{
				"bought":  schema.Int64Attribute{Computed: true, Description: "Active domain packages."},
				"free":    schema.Int64Attribute{Computed: true, Description: "Free custom domains while buying is closed."},
				"allowed": schema.Int64Attribute{Computed: true, Description: "Custom domains the account may have: `bought` plus `free`."},
				"in_use":  schema.Int64Attribute{Computed: true, Description: "Pages that have a custom domain now."},
			}},
			"probe_packs": schema.SingleNestedAttribute{Computed: true, Description: "Probe packs bought (each pack holds five probe slots of its type).", Attributes: map[string]schema.Attribute{
				"standard": schema.Int64Attribute{Computed: true},
				"premium":  schema.Int64Attribute{Computed: true},
			}},
		},
	}
}

func (s *billingDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	s.d = configure(req.ProviderData, &resp.Diagnostics)
}

func (s *billingDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	b, err := s.d.Client.GetBilling(ctx)
	if client.IsNotFound(err) {
		resp.Diagnostics.AddError("This account has no billing", "Billing exists only for accounts created by sign-up; the API answered 404 for this token's account.")
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not read the billing of the account", err)
		return
	}
	m := billingModel{
		Open: types.BoolValue(b.Open), Status: types.StringValue(b.Status),
		Domains: types.ObjectValueMust(billingDomainsTypes, map[string]attr.Value{
			"bought": types.Int64Value(b.Domains.Bought), "free": types.Int64Value(b.Domains.Free), "allowed": types.Int64Value(b.Domains.Allowed), "in_use": types.Int64Value(b.Domains.InUse),
		}),
		ProbePacks: types.ObjectValueMust(probePacksTypes, map[string]attr.Value{"standard": types.Int64Value(b.Items.Standard), "premium": types.Int64Value(b.Items.Premium)}),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
