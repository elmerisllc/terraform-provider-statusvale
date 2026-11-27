package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/elmerisllc/terraform-provider-statusvale/internal/client"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = (*webhookResource)(nil)
	_ resource.ResourceWithConfigure   = (*webhookResource)(nil)
	_ resource.ResourceWithImportState = (*webhookResource)(nil)
)

func NewWebhookResource() resource.Resource { return &webhookResource{} }

type webhookResource struct{ d *Data }

type webhookModel struct {
	ID             types.String `tfsdk:"id"`
	Product        types.String `tfsdk:"product"`
	URL            types.String `tfsdk:"url"`
	Events         types.Set    `tfsdk:"events"`
	Enabled        types.Bool   `tfsdk:"enabled"`
	Secret         types.String `tfsdk:"secret"`
	DisabledReason types.String `tfsdk:"disabled_reason"`
	Deliveries     types.Object `tfsdk:"deliveries"`
	LastDelivery   types.Object `tfsdk:"last_delivery"`
}

var (
	deliveriesTypes   = map[string]attr.Type{"sent": types.Int64Type, "failed": types.Int64Type, "consecutive_failures": types.Int64Type}
	lastDeliveryTypes = map[string]attr.Type{"at": types.StringType, "delivery_id": types.StringType, "state": types.StringType, "attempt": types.Int64Type, "http_status": types.Int64Type, "error": types.StringType}
)

const defaultEvent = "service.status_changed"

func (r *webhookResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_webhook"
}

func (r *webhookResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A webhook: Status Vale sends a signed JSON `POST` to your HTTPS endpoint whenever the status of a service of the page changes, whatever caused it (probes, a manual change, an incident). " +
			"Deliveries are signed with HTTP Message Signatures (RFC 9421) and carry a Content-Digest (RFC 9530); you choose the signing `secret` (set it up in your receiver first), it is sent to Status Vale, never read back, and kept in the Terraform state (sensitive), so protect the state. " +
			"Change it in place by changing the argument. At most 10 per product. " +
			"Incidents are created only through the API or MCP, never automatically: a typical receiver gets this webhook and then calls the API to open an incident.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, Description: "Webhook id.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"product": schema.StringAttribute{Required: true, Description: "Id (or slug) of the product. Changing it replaces the webhook.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"url": schema.StringAttribute{
				Required:    true,
				Description: "Your endpoint: `https`, no user name or password, port 443 or 8443, a public host name or address (private, loopback and link-local addresses are refused).",
			},
			"events": schema.SetAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				Default:     setdefault.StaticValue(setOf([]string{defaultEvent})),
				Description: "Event types to send. For now only `service.status_changed` exists (the default).",
				Validators:  []validator.Set{setvalidator.ValueStringsAre(stringvalidator.OneOf(defaultEvent))},
			},
			"enabled": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				Description: "Whether deliveries are sent. A webhook whose last 30 deliveries all failed is switched off by the API (`enabled` becomes false, see `disabled_reason`); the next plan shows that as a change, and applying `enabled = true` switches it on again.",
			},
			"secret": schema.StringAttribute{
				Required: true, Sensitive: true,
				Description: "Signing secret of this webhook, chosen by you (the receiver sets it up on its side): 16 to 200 characters, no whitespace; use 32 or more random characters, for example from `random_password` or a secret store. Status Vale stores it encrypted and never returns it, so Terraform keeps your value in the state. Changing it updates the webhook in place; the old secret stops working at once. After an import the state has no secret: the next apply sends the configured one.",
				Validators:  []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^\S{16,200}$`), "must be 16 to 200 characters without whitespace")},
			},
			"disabled_reason": schema.StringAttribute{Computed: true, Description: "Why the API switched the webhook off, if it did."},
			"deliveries": schema.SingleNestedAttribute{
				Computed: true, Description: "Delivery counters (read-only; they change as deliveries happen).",
				Attributes: map[string]schema.Attribute{
					"sent":                 schema.Int64Attribute{Computed: true},
					"failed":               schema.Int64Attribute{Computed: true},
					"consecutive_failures": schema.Int64Attribute{Computed: true},
				},
			},
			"last_delivery": schema.SingleNestedAttribute{
				Computed: true, Description: "The latest delivery (read-only; null until one was attempted).",
				Attributes: map[string]schema.Attribute{
					"at":          schema.StringAttribute{Computed: true},
					"delivery_id": schema.StringAttribute{Computed: true},
					"state":       schema.StringAttribute{Computed: true, Description: "`sent`, `retrying` or `failed`."},
					"attempt":     schema.Int64Attribute{Computed: true},
					"http_status": schema.Int64Attribute{Computed: true},
					"error":       schema.StringAttribute{Computed: true},
				},
			},
		},
	}
}

func (r *webhookResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.d = configure(req.ProviderData, &resp.Diagnostics)
}

// fill copies an API webhook into the model. The API never returns the secret, so the model keeps the planned or stored value.
func (m *webhookModel) fill(w *client.Webhook) {
	m.ID = types.StringValue(w.ID)
	m.URL = types.StringValue(w.URL)
	m.Events = setOf(w.Events)
	m.Enabled = types.BoolValue(w.Enabled)
	m.DisabledReason = optString(w.DisabledReason)
	m.Deliveries = types.ObjectValueMust(deliveriesTypes, map[string]attr.Value{
		"sent": types.Int64Value(w.Deliveries.Sent), "failed": types.Int64Value(w.Deliveries.Failed), "consecutive_failures": types.Int64Value(w.Deliveries.ConsecutiveFailures),
	})
	m.LastDelivery = types.ObjectNull(lastDeliveryTypes)
	if l := w.LastDelivery; l != nil {
		m.LastDelivery = types.ObjectValueMust(lastDeliveryTypes, map[string]attr.Value{
			"at": types.StringValue(l.At), "delivery_id": types.StringValue(l.DeliveryID), "state": types.StringValue(l.State),
			"attempt": types.Int64Value(l.Attempt), "http_status": ptrInt(l.HTTPStatus), "error": ptrString(l.Error),
		})
	}
}

func (r *webhookResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan webhookModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	events, d := stringSlice(ctx, plan.Events)
	resp.Diagnostics.Append(d...)
	w, err := r.d.Client.CreateWebhook(ctx, plan.Product.ValueString(), map[string]any{"url": plan.URL.ValueString(), "secret": plan.Secret.ValueString(), "events": events, "enabled": plan.Enabled.ValueBool()})
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not create the webhook", err)
		return
	}
	plan.fill(w)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *webhookResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st webhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	w, err := r.d.Client.GetWebhook(ctx, st.Product.ValueString(), st.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not read the webhook", err)
		return
	}
	st.fill(w) // the secret stays as stored in the state
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *webhookResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st webhookModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	events, d := stringSlice(ctx, plan.Events)
	resp.Diagnostics.Append(d...)
	body := map[string]any{"url": plan.URL.ValueString(), "events": events, "enabled": plan.Enabled.ValueBool()}
	if !plan.Secret.Equal(st.Secret) {
		body["secret"] = plan.Secret.ValueString() // changed in place; an unchanged secret is not sent again
	}
	w, err := r.d.Client.PatchWebhook(ctx, st.Product.ValueString(), st.ID.ValueString(), body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Could not update the webhook", err)
		return
	}
	plan.fill(w)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *webhookResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st webhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.d.Client.DeleteWebhook(ctx, st.Product.ValueString(), st.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		apiErrorDiag(&resp.Diagnostics, "Could not delete the webhook", err)
	}
}

// ImportState takes `<product id or slug>/<webhook id>`. The secret is not part of the import (the API never returns it): the next apply sends the configured one.
func (r *webhookResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(strings.TrimSpace(req.ID), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("Expected `<product id or slug>/<webhook id>`, got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("product"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
}
