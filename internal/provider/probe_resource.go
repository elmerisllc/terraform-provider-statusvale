package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/elmerisllc/terraform-provider-statusvale/internal/client"
	"github.com/hashicorp/terraform-plugin-framework-validators/float64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = (*probeResource)(nil)
	_ resource.ResourceWithConfigure   = (*probeResource)(nil)
	_ resource.ResourceWithImportState = (*probeResource)(nil)
)

func NewProbeResource() resource.Resource { return &probeResource{} }

type probeResource struct{ d *Data }

type probeModel struct {
	ID              types.String  `tfsdk:"id"`
	Product         types.String  `tfsdk:"product"`
	Service         types.String  `tfsdk:"service"`
	Name            types.String  `tfsdk:"name"`
	Type            types.String  `tfsdk:"type"`
	Locations       types.Set     `tfsdk:"locations"`
	URL             types.String  `tfsdk:"url"`
	Method          types.String  `tfsdk:"method"`
	Interval        types.Int64   `tfsdk:"interval"`
	Timeout         types.Int64   `tfsdk:"timeout"`
	Retries         types.Int64   `tfsdk:"retries"`
	RetryDelay      types.Float64 `tfsdk:"retry_delay"`
	FollowRedirects types.Int64   `tfsdk:"follow_redirects"`
	Headers         types.Map     `tfsdk:"headers"`
	Body            types.String  `tfsdk:"body"`
	Expect          types.Object  `tfsdk:"expect"`
	Paused          types.Bool    `tfsdk:"paused"`
	Status          types.String  `tfsdk:"status"`
	SourceIPs       types.Map     `tfsdk:"source_ips"`
}

var expectTypes = map[string]attr.Type{
	"status":        types.ListType{ElemType: types.StringType},
	"body_contains": types.StringType,
	"body_matches":  types.StringType,
	"max_ms":        types.Int64Type,
}

var defaultExpect = types.ObjectValueMust(expectTypes, map[string]attr.Value{
	"status":        listOf([]string{"200-399"}),
	"body_contains": types.StringNull(),
	"body_matches":  types.StringNull(),
	"max_ms":        types.Int64Null(),
})

func (r *probeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_probe"
}

func (r *probeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "An HTTP check of one of your own public endpoints, run from one or more locations, attached to a service. " +
			"`standard` probes run every 5 minutes from shared infrastructure; `premium` probes run every 1 to 5 minutes from fixed, allow-listable addresses and can send headers and a body and check the response body. " +
			"Each probe in each location uses one probe slot of its type; without a free slot the create fails with a `plan_limit` error and nothing is created. " +
			"A location that is known but not available yet fails with `location_unavailable` (try again later). " +
			"Set `status_source = \"probes\"` on the service to let probes drive its status; on a self-reported service a probe feeds a private connectivity view only.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, Description: "Probe id.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"product": schema.StringAttribute{Required: true, Description: "Id (or slug) of the product. Changing it replaces the probe.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"service": schema.StringAttribute{Required: true, Description: "Id of the service the probe belongs to. Changing it replaces the probe.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"name": schema.StringAttribute{
				Optional: true, Computed: true, Description: "Name (1 to 100 characters). Default: the host name of `url`, assigned when the probe is created.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"type": schema.StringAttribute{
				Required: true, Description: "`standard` or `premium`. The API cannot change it in place: a new type replaces the probe.",
				Validators:    []validator.String{stringvalidator.OneOf("standard", "premium")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"locations": schema.SetAttribute{
				Required: true, ElementType: types.StringType,
				Description:   "One to five location ids (see the `statusvale_probe_locations` data source), for example `[\"us-east\", \"ie\"]`. Each location uses one slot. The API cannot change them in place: a different set replaces the probe.",
				Validators:    []validator.Set{setvalidator.SizeBetween(1, 5)},
				PlanModifiers: []planmodifier.Set{setplanmodifier.RequiresReplace()},
			},
			"url": schema.StringAttribute{
				Required:    true,
				Description: "The URL to check: public `http` or `https`, port 80, 443, 8080 or 8443, no user name or password, no private, loopback or link-local address, no internal host name. Check only endpoints you own.",
			},
			"method": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("GET"),
				Description: "`GET` (default) or `HEAD`; premium probes also `POST`, `PUT`, `PATCH`, `DELETE` and `OPTIONS`.",
				Validators:  []validator.String{stringvalidator.OneOf("GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS")},
			},
			"interval": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(300),
				Description: "Seconds between checks. Standard probes: 300. Premium probes: 60, 120, 180, 240 or 300.",
			},
			"timeout": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(10), Description: "Seconds to wait for an answer, 1 to 10.",
				Validators: []validator.Int64{int64validator.Between(1, 10)},
			},
			"retries": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(0), Description: "Extra attempts after a failed check before it counts as failed, 0 to 2.",
				Validators: []validator.Int64{int64validator.Between(0, 2)},
			},
			"retry_delay": schema.Float64Attribute{
				Optional: true, Computed: true, Default: float64default.StaticFloat64(1), Description: "Seconds between attempts, 0 to 5.",
				Validators: []validator.Float64{float64validator.Between(0, 5)},
			},
			"follow_redirects": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(3), Description: "How many redirects to follow, 0 to 3.",
				Validators: []validator.Int64{int64validator.Between(0, 3)},
			},
			"headers": schema.MapAttribute{
				Optional: true, Sensitive: true, ElementType: types.StringType,
				Description: "Request headers (premium only; up to 20, values up to 1024 characters). Names that look like they carry a secret (authorization, cookie, anything with token, secret, password, key or session) are refused for now. " +
					"The API never returns header values, so Terraform keeps the configured values in the state and detects only added or removed header names.",
			},
			"body": schema.StringAttribute{
				Optional: true, Sensitive: true,
				Description: "Request body (premium only; up to 4 KB). The API never returns it, so Terraform keeps the configured value in the state and detects only whether a body exists.",
			},
			"expect": schema.SingleNestedAttribute{
				Optional: true, Computed: true, Default: objectdefault.StaticValue(defaultExpect),
				Description: "What a successful answer looks like. Without it a check passes on a status from 200 to 399.",
				Attributes: map[string]schema.Attribute{
					"status": schema.ListAttribute{
						Optional: true, Computed: true, ElementType: types.StringType, Default: listdefault.StaticValue(listOf([]string{"200-399"})),
						Description: "Accepted status codes or ranges, for example `[\"200\", \"301-308\"]` (1 to 10 entries, 100 to 599). Default `[\"200-399\"]`.",
					},
					"body_contains": schema.StringAttribute{Optional: true, Description: "Text the response body must contain (premium only, up to 500 characters)."},
					"body_matches":  schema.StringAttribute{Optional: true, Description: "RE2 regular expression the response body must match (premium only; no lookahead, lookbehind or backreferences; up to 500 characters)."},
					"max_ms": schema.Int64Attribute{
						Optional: true, Description: "Maximum response time in milliseconds, 1 to 10000 (premium only).",
						Validators: []validator.Int64{int64validator.Between(1, 10000)},
					},
				},
			},
			"paused": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "A paused probe is not checked and keeps its slots.",
			},
			"status": schema.StringAttribute{Computed: true, Description: "`pending`, `active`, `paused` or `error`. Read-only."},
			"source_ips": schema.MapAttribute{
				Computed: true, ElementType: types.ListType{ElemType: types.StringType},
				Description: "Premium probes: the addresses (per location) the checks come from, to allow-list. They change only with 7 days' notice. Empty for standard probes (random addresses).",
			},
		},
	}
}

func (r *probeResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.d = configure(req.ProviderData, &resp.Diagnostics)
}

// fill copies an API probe into the model. `prior` carries what the API never returns: the header values and the body.
func (m *probeModel) fill(p *client.Probe, prior *probeModel) {
	m.ID = types.StringValue(p.ID)
	m.Name = types.StringValue(p.Name)
	m.Type = types.StringValue(p.Type)
	m.Locations = setOf(p.Locations)
	m.URL = types.StringValue(p.URL)
	m.Method = types.StringValue(p.Method)
	m.Interval = types.Int64Value(p.Interval)
	m.Timeout = types.Int64Value(int64(p.Timeout))
	m.Retries = types.Int64Value(p.Retries)
	m.RetryDelay = types.Float64Value(p.RetryDelay)
	m.FollowRedirects = types.Int64Value(p.FollowRedirects)
	m.Status = types.StringValue(p.Status)
	m.Paused = types.BoolValue(p.Status == "paused")
	m.Expect = types.ObjectValueMust(expectTypes, map[string]attr.Value{
		"status":        listOf(p.Expect.Status),
		"body_contains": ptrString(p.Expect.BodyContains),
		"body_matches":  ptrString(p.Expect.BodyMatches),
		"max_ms":        ptrInt(p.Expect.MaxMs),
	})
	ips := map[string]attr.Value{}
	for loc, addrs := range p.SourceIPs {
		ips[loc] = listOf(addrs)
	}
	m.SourceIPs = types.MapValueMust(types.ListType{ElemType: types.StringType}, ips)

	// Header values and the body are write-only in the API: keep the configured values, notice only added or removed names.
	var old map[string]attr.Value
	if prior != nil && !prior.Headers.IsNull() && !prior.Headers.IsUnknown() {
		old = prior.Headers.Elements()
	}
	switch {
	case len(p.HeaderNames) == 0 && old != nil && len(old) == 0:
		m.Headers = prior.Headers
	case len(p.HeaderNames) == 0:
		m.Headers = types.MapNull(types.StringType)
	default:
		elems := map[string]attr.Value{}
		for _, n := range p.HeaderNames {
			if v, ok := old[n]; ok {
				elems[n] = v
			} else {
				elems[n] = types.StringValue("")
			}
		}
		m.Headers = types.MapValueMust(types.StringType, elems)
	}
	switch {
	case !p.HasBody:
		m.Body = types.StringNull()
	case prior != nil && !prior.Body.IsNull() && !prior.Body.IsUnknown():
		m.Body = prior.Body
	default:
		m.Body = types.StringValue("")
	}
}

type expectValue struct {
	Status       types.List   `tfsdk:"status"`
	BodyContains types.String `tfsdk:"body_contains"`
	BodyMatches  types.String `tfsdk:"body_matches"`
	MaxMs        types.Int64  `tfsdk:"max_ms"`
}

// body builds the create or update request. Update sends every field, with null for the ones to clear.
func (m *probeModel) body(ctx context.Context, update bool) (map[string]any, error) {
	var e expectValue
	if diags := m.Expect.As(ctx, &e, basicObjectOptions); diags.HasError() {
		return nil, fmt.Errorf("unreadable expect")
	}
	status, _ := listSlice(ctx, e.Status)
	if len(status) == 0 {
		status = []string{"200-399"}
	}
	expect := map[string]any{"status": status}
	if update || !e.BodyContains.IsNull() {
		expect["bodyContains"] = stringPtr(e.BodyContains)
	}
	if update || !e.BodyMatches.IsNull() {
		expect["bodyMatches"] = stringPtr(e.BodyMatches)
	}
	if update || !e.MaxMs.IsNull() {
		if e.MaxMs.IsNull() {
			expect["maxMs"] = nil
		} else {
			expect["maxMs"] = e.MaxMs.ValueInt64()
		}
	}
	b := map[string]any{
		"url": m.URL.ValueString(), "method": m.Method.ValueString(), "interval": m.Interval.ValueInt64(), "timeout": m.Timeout.ValueInt64(),
		"retries": m.Retries.ValueInt64(), "retryDelay": m.RetryDelay.ValueFloat64(), "followRedirects": m.FollowRedirects.ValueInt64(), "expect": expect,
	}
	if !m.Name.IsNull() && !m.Name.IsUnknown() {
		b["name"] = m.Name.ValueString()
	}
	headers := map[string]string{}
	if !m.Headers.IsNull() && !m.Headers.IsUnknown() {
		if diags := m.Headers.ElementsAs(ctx, &headers, false); diags.HasError() {
			return nil, fmt.Errorf("unreadable headers")
		}
	}
	if update || len(headers) > 0 {
		b["headers"] = headers
	}
	if update || !m.Body.IsNull() {
		b["body"] = stringPtr(m.Body)
	}
	return b, nil
}

func (r *probeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan probeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body, err := plan.body(ctx, false)
	if err != nil {
		resp.Diagnostics.AddError("Invalid probe configuration", err.Error())
		return
	}
	locs, d := stringSlice(ctx, plan.Locations)
	resp.Diagnostics.Append(d...)
	body["type"] = plan.Type.ValueString()
	body["locations"] = locs
	product, service := plan.Product.ValueString(), plan.Service.ValueString()
	p, err := r.d.Client.CreateProbe(ctx, product, service, body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not create the probe", err)
		return
	}
	if plan.Paused.ValueBool() {
		paused, err := r.d.Client.SetProbePaused(ctx, product, service, p.ID, true)
		if err != nil {
			plan.fill(p, &plan)
			resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
			apiErrorDiag(&resp.Diagnostics, "The probe was created but could not be paused", err)
			return
		}
		p = paused
	}
	plan.fill(p, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *probeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st probeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := r.d.Client.GetProbe(ctx, st.Product.ValueString(), st.Service.ValueString(), st.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not read the probe", err)
		return
	}
	st.fill(p, &st)
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *probeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st probeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body, err := plan.body(ctx, true)
	if err != nil {
		resp.Diagnostics.AddError("Invalid probe configuration", err.Error())
		return
	}
	product, service, id := st.Product.ValueString(), st.Service.ValueString(), st.ID.ValueString()
	p, err := r.d.Client.PatchProbe(ctx, product, service, id, body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not update the probe", err)
		return
	}
	if plan.Paused.ValueBool() != (st.Status.ValueString() == "paused") {
		p, err = r.d.Client.SetProbePaused(ctx, product, service, id, plan.Paused.ValueBool())
		if err != nil {
			apiErrorDiag(&resp.Diagnostics, "Could not pause or resume the probe", err)
			return
		}
	}
	plan.fill(p, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *probeResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st probeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.d.Client.DeleteProbe(ctx, st.Product.ValueString(), st.Service.ValueString(), st.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		apiErrorDiag(&resp.Diagnostics, "Could not delete the probe", err)
	}
}

// ImportState takes `<product id or slug>/<service id>/<probe id>`. Header values and the body cannot be imported.
func (r *probeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(strings.TrimSpace(req.ID), "/")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("Expected `<product id or slug>/<service id>/<probe id>`, got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("product"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("service"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[2])...)
}
