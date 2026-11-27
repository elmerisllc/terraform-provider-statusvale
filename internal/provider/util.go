package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/elmerisllc/terraform-provider-statusvale/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

var basicObjectOptions = basetypes.ObjectAsOptions{}

// configure extracts the provider data in a resource or data source Configure method.
func configure(providerData any, diags *diag.Diagnostics) *Data {
	if providerData == nil {
		return nil // the provider is not configured yet (validate and plan before configure)
	}
	d, ok := providerData.(*Data)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("Expected *provider.Data, got %T. This is a bug in the provider.", providerData))
		return nil
	}
	return d
}

func stringSlice(ctx context.Context, v types.Set) ([]string, diag.Diagnostics) {
	var out []string
	if v.IsNull() || v.IsUnknown() {
		return out, nil
	}
	return out, v.ElementsAs(ctx, &out, false)
}

func listSlice(ctx context.Context, v types.List) ([]string, diag.Diagnostics) {
	var out []string
	if v.IsNull() || v.IsUnknown() {
		return out, nil
	}
	return out, v.ElementsAs(ctx, &out, false)
}

func strs(vals []string) []attr.Value {
	elems := make([]attr.Value, len(vals))
	for i, s := range vals {
		elems[i] = types.StringValue(s)
	}
	return elems
}

func setOf(vals []string) types.Set {
	s, _ := types.SetValue(types.StringType, strs(vals))
	return s
}

func listOf(vals []string) types.List {
	l, _ := types.ListValue(types.StringType, strs(vals))
	return l
}

// optString maps "" to null so an attribute the API leaves empty stays unset.
func optString(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}

func ptrString(s *string) types.String {
	if s == nil {
		return types.StringNull()
	}
	return types.StringValue(*s)
}

func ptrInt(i *int64) types.Int64 {
	if i == nil {
		return types.Int64Null()
	}
	return types.Int64Value(*i)
}

// stringPtr is the JSON value for an optional string: nil (JSON null) clears the field on the server.
func stringPtr(v types.String) any {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return v.ValueString()
}

// apiErrorDiag turns an API error into a diagnostic that says what the caller can do about it.
func apiErrorDiag(diags *diag.Diagnostics, summary string, err error) {
	var e *client.APIError
	if !errors.As(err, &e) {
		diags.AddError(summary, err.Error())
		return
	}
	switch {
	case e.Code == "plan_limit" && e.Limit == "domains":
		next := "Buy another domain package on the billing page (https://statusvale.com/my/billing), or remove the custom domain from another status page first."
		if e.Next != "" && !strings.HasPrefix(e.Next, "http") {
			next = "Contact " + e.Next + " to add a custom domain, or remove the custom domain from another status page first."
		}
		diags.AddError("Custom domain limit reached", fmt.Sprintf("This account has %d custom domain(s) (one per active domain package) and %d in use, so no more can be added. %s Nothing was created or changed.\n\nAPI answer: %s", e.Allowed, e.Used, next, e.Detail))
	case e.Code == "plan_limit":
		diags.AddError(summary, "No free probe slot: "+e.Detail+"\n\nEvery probe in every location uses one slot of its type (standard or premium). Delete a probe, remove a location, or buy probe packs to raise the limit. Nothing was created.")
	case e.Code == "location_unavailable":
		msg := "Location not available. Try again later."
		if e.RetryAfter > 0 {
			msg += fmt.Sprintf(" (the API suggests retrying after %s)", e.RetryAfter.Round(time.Second))
		}
		diags.AddError(summary, msg+"\n\nThe location is known but has no runner of this type with room right now. Nothing was created; choose another location (see the statusvale_probe_locations data source) or apply again later.")
	case e.Code == "unknown_location":
		diags.AddError(summary, e.Detail+"\n\nList the valid ids with the statusvale_probe_locations data source.")
	case e.Status == 400 && len(e.Fields) > 0:
		var b strings.Builder
		b.WriteString(e.Detail)
		for _, f := range e.Fields {
			fmt.Fprintf(&b, "\n  - %s: %s", attributeName(f.Pointer), f.Detail)
		}
		diags.AddError(summary, b.String())
	case e.Status == 401:
		diags.AddError(summary, "The API token was refused (401). Check STATUSVALE_TOKEN.\n\n"+e.Error())
	case e.Status == 403 && e.Code == "":
		diags.AddError(summary, "The token is not allowed to do this (403): a management token with scope manage is needed.\n\n"+e.Error())
	default:
		diags.AddError(summary, e.Error())
	}
}

var camelToSnake = strings.NewReplacer("retryDelay", "retry_delay", "followRedirects", "follow_redirects", "bodyContains", "body_contains", "bodyMatches", "body_matches", "maxMs", "max_ms", "statusSource", "status_source", "probeRules", "probe_rules")

// attributeName turns the JSON pointer of an API field error (`/expect/bodyContains`) into the attribute path (`expect.body_contains`).
func attributeName(pointer string) string {
	return strings.ReplaceAll(strings.TrimPrefix(camelToSnake.Replace(pointer), "/"), "/", ".")
}

var (
	pathProducts  = path.Root("products")
	pathProduct   = path.Root("product")
	pathServices  = path.Root("services")
	pathContinent = path.Root("continent")
	pathLocations = path.Root("locations")
)
