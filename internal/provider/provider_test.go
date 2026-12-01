package provider_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/elmerisllc/terraform-provider-statusvale/internal/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// These tests run the provider through the real Terraform CLI against the in-memory fake (fake_test.go).
// They need `terraform` in PATH (or TF_ACC_TERRAFORM_PATH) and TF_ACC=1.

var factories = map[string]func() (tfprotov6.ProviderServer, error){
	"statusvale": providerserver.NewProtocol6WithError(provider.New("test")()),
}

func cfg(f *fakeAPI, body string) string {
	return fmt.Sprintf(`
provider "statusvale" {
  endpoint = "%s/api/v1"
  token    = "sv_test"
}
%s`, f.srv.URL, body)
}

const acmeProduct = `
resource "statusvale_product" "acme" {
  name = "Acme Games"
}
resource "statusvale_service" "login" {
  product = statusvale_product.acme.id
  name    = "Login"
}
`

func productID(f *fakeAPI, slug string) string {
	for id, p := range f.products {
		if p["slug"] == slug {
			return id
		}
	}
	return ""
}

func TestProductLifecycle(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		CheckDestroy: func(*terraform.State) error {
			if len(f.products) != 0 {
				return fmt.Errorf("products left: %d", len(f.products))
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg(f, `resource "statusvale_product" "p" {
  name = "Acme Games"
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("statusvale_product.p", "slug", "acme-games"),
					resource.TestCheckResourceAttr("statusvale_product.p", "address", "acme-games"),
					resource.TestCheckResourceAttr("statusvale_product.p", "probe_rules.confirmations", "2"),
					resource.TestCheckResourceAttr("statusvale_product.p", "description", ""),
					resource.TestCheckResourceAttr("statusvale_product.p", "address_url", "https://acme-games.statusvale.test"),
					resource.TestCheckNoResourceAttr("statusvale_product.p", "domain"),
				),
			},
			{ // update in place: name, description, rule, address
				Config: cfg(f, `resource "statusvale_product" "p" {
  name        = "Acme Games Status"
  description = "Status of Acme Games"
  address     = "acme-status"
  probe_rules = { confirmations = 5 }
  logo_url    = "https://acme.example/brand/mark.svg"
  website_url = "https://acme.example"
}`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("statusvale_product.p", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("statusvale_product.p", "name", "Acme Games Status"),
					resource.TestCheckResourceAttr("statusvale_product.p", "address", "acme-status"),
					resource.TestCheckResourceAttr("statusvale_product.p", "probe_rules.confirmations", "5"),
					resource.TestCheckResourceAttr("statusvale_product.p", "address_url", "https://acme-status.statusvale.test"),
					resource.TestCheckResourceAttr("statusvale_product.p", "logo_url", "https://acme.example/brand/mark.svg"),
					resource.TestCheckResourceAttr("statusvale_product.p", "website_url", "https://acme.example"),
				),
			},
			{ // removing the arguments removes the logo and the link
				Config: cfg(f, `resource "statusvale_product" "p" {
  name        = "Acme Games Status"
  description = "Status of Acme Games"
  address     = "acme-status"
  probe_rules = { confirmations = 5 }
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("statusvale_product.p", "logo_url"),
					resource.TestCheckNoResourceAttr("statusvale_product.p", "website_url"),
				),
			},
			{ResourceName: "statusvale_product.p", ImportState: true, ImportStateVerify: true},
			{ // the slug cannot change in place
				Config: cfg(f, `resource "statusvale_product" "p" {
  name        = "Acme Games Status"
  slug        = "acme-games-2"
  description = "Status of Acme Games"
  address     = "acme-status"
  probe_rules = { confirmations = 5 }
}`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("statusvale_product.p", plancheck.ResourceActionDestroyBeforeCreate)}},
				Check:            resource.TestCheckResourceAttr("statusvale_product.p", "slug", "acme-games-2"),
			},
		},
	})
}

func TestProductDeletedOutsideTerraformIsRecreated(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	conf := cfg(f, `resource "statusvale_product" "p" { name = "Acme Games" }`)
	var first string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: conf, Check: func(*terraform.State) error { first = productID(f, "acme-games"); return nil }},
			{
				PreConfig: func() { f.mu.Lock(); delete(f.products, first); f.mu.Unlock() },
				Config:    conf,
				Check: func(*terraform.State) error {
					if id := productID(f, "acme-games"); id == "" || id == first {
						return fmt.Errorf("the product was not recreated (id %q, old %q)", id, first)
					}
					return nil
				},
			},
		},
	})
}

func TestProductErrors(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: cfg(f, `
resource "statusvale_product" "a" { name = "Acme Games" }
resource "statusvale_product" "b" {
  name       = "Acme Games"
  depends_on = [statusvale_product.a]
}`),
			ExpectError: regexp.MustCompile(`already\s+exists`),
		}},
	})
}

func TestProductRuleValidation(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: cfg(f, `resource "statusvale_product" "p" {
  name        = "A"
  probe_rules = { confirmations = 11 }
}`),
			ExpectError: regexp.MustCompile(`between 1 and 10`),
		}},
	})
}

func TestServiceLifecycle(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	svcCfg := func(extra string) string {
		return cfg(f, `
resource "statusvale_product" "acme" { name = "Acme Games" }
resource "statusvale_service" "login" {
  product = statusvale_product.acme.id
  name    = "Login"
`+extra+`
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: svcCfg(`  group = "Core"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("statusvale_service.login", "group", "Core"),
					resource.TestCheckResourceAttr("statusvale_service.login", "status_source", "self"),
					resource.TestCheckResourceAttr("statusvale_service.login", "status", "operational"),
					resource.TestCheckResourceAttr("statusvale_service.login", "position", "0"),
					resource.TestCheckResourceAttr("statusvale_service.login", "description", ""),
				),
			},
			{ // the status changes outside Terraform: that is not drift, and the new value is read
				PreConfig: func() {
					for id := range f.services {
						f.setServiceStatus(id, "partial_outage")
					}
				},
				Config: svcCfg(`  group = "Core"`),
				Check:  resource.TestCheckResourceAttr("statusvale_service.login", "status", "partial_outage"),
			},
			{ // switch to probes, drop the group, set the position and a description; the manual status is untouched
				Config: svcCfg(`  status_source = "probes"
  description   = "Sign in"
  position      = 3`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("statusvale_service.login", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("statusvale_service.login", "group"),
					resource.TestCheckResourceAttr("statusvale_service.login", "status_source", "probes"),
					resource.TestCheckResourceAttr("statusvale_service.login", "position", "3"),
					resource.TestCheckResourceAttr("statusvale_service.login", "status", "partial_outage"),
					func(*terraform.State) error {
						for _, s := range f.services {
							if s["group"] != nil {
								return fmt.Errorf("the group was not cleared on the server: %v", s["group"])
							}
						}
						return nil
					},
				),
			},
			{
				ResourceName: "statusvale_service.login", ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					r := s.RootModule().Resources["statusvale_service.login"].Primary
					return r.Attributes["product"] + "/" + r.ID, nil
				},
			},
			{ResourceName: "statusvale_service.login", ImportState: true, ImportStateId: "no-slash", ExpectError: regexp.MustCompile(`Expected`)},
		},
	})
}

func probeCfg(body string) string {
	return acmeProduct + body
}

func TestStandardProbeLifecycle(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		CheckDestroy: func(*terraform.State) error {
			if len(f.probes) != 0 {
				return fmt.Errorf("probes left: %d", len(f.probes))
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg(f, probeCfg(`resource "statusvale_probe" "health" {
  product   = statusvale_product.acme.id
  service   = statusvale_service.login.id
  type      = "standard"
  locations = ["us-east", "ie"]
  url       = "https://api.example.com/healthz"
}`)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("statusvale_probe.health", "name", "api.example.com"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "method", "GET"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "interval", "300"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "timeout", "10"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "retry_delay", "1"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "follow_redirects", "3"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "expect.status.0", "200-399"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "locations.#", "2"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "status", "active"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "source_ips.%", "0"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "paused", "false"),
				),
			},
			{ // in place: url, timeout, retries, expected status, a name; then pause
				Config: cfg(f, probeCfg(`resource "statusvale_probe" "health" {
  product   = statusvale_product.acme.id
  service   = statusvale_service.login.id
  type      = "standard"
  locations = ["ie", "us-east"]
  name      = "API health"
  url       = "https://api.example.com/status"
  timeout   = 5
  retries   = 1
  expect    = { status = ["200", "204"] }
  paused    = true
}`)),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("statusvale_probe.health", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("statusvale_probe.health", "name", "API health"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "url", "https://api.example.com/status"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "timeout", "5"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "expect.status.#", "2"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "status", "paused"),
					resource.TestCheckResourceAttr("statusvale_probe.health", "paused", "true"),
				),
			},
			{ResourceName: "statusvale_probe.health", ImportState: true, ImportStateVerify: true, ImportStateIdFunc: probeImportID("statusvale_probe.health")},
			{ // a different set of locations cannot be changed in place
				Config: cfg(f, probeCfg(`resource "statusvale_probe" "health" {
  product   = statusvale_product.acme.id
  service   = statusvale_service.login.id
  type      = "standard"
  locations = ["us-east"]
  name      = "API health"
  url       = "https://api.example.com/status"
  timeout   = 5
  retries   = 1
  expect    = { status = ["200", "204"] }
  paused    = true
}`)),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("statusvale_probe.health", plancheck.ResourceActionDestroyBeforeCreate)}},
				Check:            resource.TestCheckResourceAttr("statusvale_probe.health", "locations.#", "1"),
			},
		},
	})
}

func probeImportID(addr string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		r := s.RootModule().Resources[addr].Primary
		return r.Attributes["product"] + "/" + r.Attributes["service"] + "/" + r.ID, nil
	}
}

func TestPremiumProbeHeadersAndBodyAreWriteOnly(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	premium := func(extra string) string {
		return cfg(f, probeCfg(`resource "statusvale_probe" "api" {
  product   = statusvale_product.acme.id
  service   = statusvale_service.login.id
  type      = "premium"
  locations = ["us-east"]
  url       = "https://api.example.com/login"
  method    = "POST"
  interval  = 60
`+extra+`
}`))
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: premium(`  headers = { "X-Env" = "prod", "Accept" = "application/json" }
  body    = "{\"ping\":true}"
  expect  = { status = ["200"], body_contains = "ok", max_ms = 800 }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("statusvale_probe.api", "headers.X-Env", "prod"),
					resource.TestCheckResourceAttr("statusvale_probe.api", "body", `{"ping":true}`),
					resource.TestCheckResourceAttr("statusvale_probe.api", "expect.max_ms", "800"),
					resource.TestCheckResourceAttr("statusvale_probe.api", "source_ips.us-east.0", "203.0.113.10"),
					func(*terraform.State) error {
						for _, p := range f.probes {
							h := p["headers"].(map[string]any)
							if h["X-Env"] != "prod" || p["body"] != `{"ping":true}` {
								return fmt.Errorf("the server did not get the headers and body: %v", p)
							}
						}
						return nil
					},
				),
			},
			{ // changing a header value is an update, the value is sent; the body is removed (null clears it); max_ms is cleared
				Config: premium(`  headers = { "X-Env" = "staging", "Accept" = "application/json" }
  expect  = { status = ["200"], body_contains = "ok" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("statusvale_probe.api", "headers.X-Env", "staging"),
					resource.TestCheckNoResourceAttr("statusvale_probe.api", "body"),
					resource.TestCheckNoResourceAttr("statusvale_probe.api", "expect.max_ms"),
					func(*terraform.State) error {
						for _, p := range f.probes {
							if p["headers"].(map[string]any)["X-Env"] != "staging" || p["body"] != nil {
								return fmt.Errorf("the update did not reach the server: %v", p)
							}
						}
						return nil
					},
				),
			},
			{ // a header name added outside Terraform is drift: the plan removes it again
				PreConfig: func() {
					for _, p := range f.probes {
						p["headers"].(map[string]any)["X-Extra"] = "1"
					}
				},
				Config: premium(`  headers = { "X-Env" = "staging", "Accept" = "application/json" }
  expect  = { status = ["200"], body_contains = "ok" }`),
				Check: func(*terraform.State) error {
					for _, p := range f.probes {
						if _, has := p["headers"].(map[string]any)["X-Extra"]; has {
							return fmt.Errorf("the extra header was not removed")
						}
					}
					return nil
				},
			},
			{ // all headers removed
				Config: premium(`  expect = { status = ["200"], body_contains = "ok" }`),
				Check:  resource.TestCheckNoResourceAttr("statusvale_probe.api", "headers.%"),
			},
			{ // import cannot know header values or the body
				ResourceName: "statusvale_probe.api", ImportState: true, ImportStateVerify: true, ImportStateIdFunc: probeImportID("statusvale_probe.api"),
				ImportStateVerifyIgnore: []string{"headers", "body"},
			},
			{ // premium rules the API enforces still reach the user: a standard probe cannot have headers
				Config: cfg(f, probeCfg(`resource "statusvale_probe" "bad" {
  product   = statusvale_product.acme.id
  service   = statusvale_service.login.id
  type      = "standard"
  locations = ["us-east"]
  url       = "https://api.example.com/login"
  headers   = { "X-Env" = "prod" }
}`)),
				ExpectError: regexp.MustCompile(`headers:\s+standard\s+probes\s+cannot\s+set\s+headers`),
			},
		},
	})
}

func TestProbeErrorsAreClear(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	probe := func(typ, locs string) string {
		return cfg(f, probeCfg(fmt.Sprintf(`resource "statusvale_probe" "p" {
  product   = statusvale_product.acme.id
  service   = statusvale_service.login.id
  type      = "%s"
  locations = %s
  url       = "https://api.example.com/healthz"
}`, typ, locs)))
	}
	f.slots["standard"] = 1
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: probe("standard", `["us-east", "ie"]`), ExpectError: regexp.MustCompile(`(?s)No\s+free\s+probe\s+slot.*Not\s+enough\s+standard\s+probe\s+slots.*buy\s+probe\s+packs`)},
			{Config: probe("standard", `["sg"]`), ExpectError: regexp.MustCompile(`(?s)Location\s+not\s+available\.\s+Try\s+again\s+later\..*retrying\s+after\s+1h0m0s`)},
			{Config: probe("standard", `["xx"]`), ExpectError: regexp.MustCompile(`(?s)Unknown\s+location\s+"xx".*statusvale_probe_locations`)},
			{Config: probe("premium", `["ie"]`), ExpectError: regexp.MustCompile(`Location\s+not\s+available`)},
			{
				Config: probe("standard", `["us-east"]`),
				Check: func(*terraform.State) error {
					if len(f.probes) != 1 {
						return fmt.Errorf("want 1 probe, have %d (failed creates must create nothing)", len(f.probes))
					}
					return nil
				},
			},
		},
	})
}

const hookSecret = "consumer-chosen-secret-0123456789"

func TestWebhookLifecycle(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	hook := func(secret, extra string) string {
		return cfg(f, `
resource "statusvale_product" "acme" { name = "Acme Games" }
resource "statusvale_webhook" "ops" {
  product = statusvale_product.acme.id
  url     = "https://hooks.example.com/statusvale"
  secret  = "`+secret+`"
`+extra+`
}`)
	}
	heldSecret := func(want string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			id := s.RootModule().Resources["statusvale_webhook.ops"].Primary.ID
			if got := f.secretOf(id); got != want {
				return fmt.Errorf("the API holds secret %q, want %q", got, want)
			}
			if got := s.RootModule().Resources["statusvale_webhook.ops"].Primary.Attributes["secret"]; got != want {
				return fmt.Errorf("the state holds secret %q, want %q", got, want)
			}
			return nil
		}
	}
	update := func(addr string) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}}
	}
	var webhookID string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		CheckDestroy: func(*terraform.State) error {
			if len(f.webhooks) != 0 {
				return fmt.Errorf("webhooks left: %d", len(f.webhooks))
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: hook(hookSecret, ``),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("statusvale_webhook.ops", "secret", hookSecret),
					resource.TestCheckResourceAttr("statusvale_webhook.ops", "events.#", "1"),
					resource.TestCheckResourceAttr("statusvale_webhook.ops", "events.0", "service.status_changed"),
					resource.TestCheckResourceAttr("statusvale_webhook.ops", "enabled", "true"),
					resource.TestCheckResourceAttr("statusvale_webhook.ops", "deliveries.sent", "0"),
					resource.TestCheckNoResourceAttr("statusvale_webhook.ops", "last_delivery.at"),
					heldSecret(hookSecret),
					func(s *terraform.State) error {
						webhookID = s.RootModule().Resources["statusvale_webhook.ops"].Primary.ID
						return nil
					},
				),
			},
			{ // nothing changed: the secret is never read back, so there is no drift and no plan
				Config:           hook(hookSecret, ``),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{ // another change leaves the secret alone and does not send it again
				Config:           hook(hookSecret, `  enabled = false`),
				ConfigPlanChecks: update("statusvale_webhook.ops"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("statusvale_webhook.ops", "enabled", "false"),
					heldSecret(hookSecret),
					func(*terraform.State) error {
						if f.secretPatches != 0 {
							return fmt.Errorf("the unchanged secret was sent %d times", f.secretPatches)
						}
						return nil
					},
				),
			},
			{ // a new secret is an update in place (same id), no replacement
				Config:           hook("another-consumer-secret-987654321", `  enabled = false`),
				ConfigPlanChecks: update("statusvale_webhook.ops"),
				Check: resource.ComposeAggregateTestCheckFunc(
					heldSecret("another-consumer-secret-987654321"),
					func(s *terraform.State) error {
						if got := s.RootModule().Resources["statusvale_webhook.ops"].Primary.ID; got != webhookID {
							return fmt.Errorf("the webhook was replaced: %s -> %s", webhookID, got)
						}
						if f.secretPatches != 1 {
							return fmt.Errorf("expected one PATCH with a secret, got %d", f.secretPatches)
						}
						return nil
					},
				),
			},
			{ // the API switched it off after failed deliveries: that is drift, applying switches it on again
				PreConfig: func() {
					for id := range f.webhooks {
						f.disableWebhook(id)
					}
				},
				Config: hook("another-consumer-secret-987654321", ``),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("statusvale_webhook.ops", "enabled", "true"),
					resource.TestCheckNoResourceAttr("statusvale_webhook.ops", "disabled_reason"),
					resource.TestCheckResourceAttr("statusvale_webhook.ops", "last_delivery.state", "failed"),
					resource.TestCheckResourceAttr("statusvale_webhook.ops", "last_delivery.http_status", "500"),
				),
			},
			{
				ResourceName: "statusvale_webhook.ops", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"secret"},
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					r := s.RootModule().Resources["statusvale_webhook.ops"].Primary
					return r.Attributes["product"] + "/" + r.ID, nil
				},
			},
		},
	})
}

// Moving a webhook to another product replaces it; the configured secret is sent to the new webhook.
func TestWebhookReplacementKeepsTheConfiguredSecret(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	conf := func(product string) string {
		return cfg(f, `
resource "statusvale_product" "a" { name = "Acme Games" }
resource "statusvale_product" "b" { name = "Acme Tools" }
resource "statusvale_webhook" "ops" {
  product = statusvale_product.`+product+`.id
  url     = "https://hooks.example.com/statusvale"
  secret  = "`+hookSecret+`"
}`)
	}
	var first string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: conf("a"), Check: func(s *terraform.State) error {
				first = s.RootModule().Resources["statusvale_webhook.ops"].Primary.ID
				return nil
			}},
			{ // nothing changed: no plan
				Config:           conf("a"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				Config:           conf("b"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("statusvale_webhook.ops", plancheck.ResourceActionDestroyBeforeCreate)}},
				Check: func(s *terraform.State) error {
					r := s.RootModule().Resources["statusvale_webhook.ops"].Primary
					if r.ID == first {
						return fmt.Errorf("the webhook was not replaced")
					}
					if got := f.secretOf(r.ID); got != hookSecret {
						return fmt.Errorf("the new webhook holds secret %q, want the configured one", got)
					}
					return nil
				},
			},
		},
	})
}

func TestServiceAndProbeReplacement(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	conf := func(product, typ string) string {
		return cfg(f, `
resource "statusvale_product" "a" { name = "Acme Games" }
resource "statusvale_product" "b" { name = "Acme Tools" }
resource "statusvale_service" "login" {
  product = statusvale_product.`+product+`.id
  name    = "Login"
}
resource "statusvale_probe" "p" {
  product   = statusvale_product.`+product+`.id
  service   = statusvale_service.login.id
  type      = "`+typ+`"
  locations = ["us-east"]
  url       = "https://api.example.com/healthz"
}`)
	}
	replaced := func(addr ...string) resource.ConfigPlanChecks {
		var checks []plancheck.PlanCheck
		for _, a := range addr {
			checks = append(checks, plancheck.ExpectResourceAction(a, plancheck.ResourceActionDestroyBeforeCreate))
		}
		return resource.ConfigPlanChecks{PreApply: checks}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: conf("a", "standard")},
			{ // the probe type cannot change in place
				Config:           conf("a", "premium"),
				ConfigPlanChecks: replaced("statusvale_probe.p"),
				Check:            resource.TestCheckResourceAttr("statusvale_probe.p", "source_ips.us-east.0", "203.0.113.10"),
			},
			{ // a service and its probe move to another product
				Config:           conf("b", "premium"),
				ConfigPlanChecks: replaced("statusvale_service.login", "statusvale_probe.p"),
			},
		},
	})
}

func TestWebhookValidation(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: cfg(f, `
resource "statusvale_product" "acme" { name = "Acme Games" }
resource "statusvale_webhook" "ops" {
  product = statusvale_product.acme.id
  url     = "http://hooks.example.com/x"
  secret  = "`+hookSecret+`"
}`),
				ExpectError: regexp.MustCompile(`url:\s+must\s+be\s+an\s+https\s+URL`),
			},
			{
				Config: cfg(f, `
resource "statusvale_product" "acme" { name = "Acme Games" }
resource "statusvale_webhook" "ops" {
  product = statusvale_product.acme.id
  url     = "https://hooks.example.com/x"
  events  = ["incident.created"]
  secret  = "`+hookSecret+`"
}`),
				ExpectError: regexp.MustCompile(`service\.status_changed`),
			},
			{
				Config: cfg(f, `
resource "statusvale_product" "acme" { name = "Acme Games" }
resource "statusvale_webhook" "ops" {
  product = statusvale_product.acme.id
  url     = "https://hooks.example.com/x"
}`),
				ExpectError: regexp.MustCompile(`secret.*is\s+required`),
			},
			{
				Config: cfg(f, `
resource "statusvale_product" "acme" { name = "Acme Games" }
resource "statusvale_webhook" "ops" {
  product = statusvale_product.acme.id
  url     = "https://hooks.example.com/x"
  secret  = "too short"
}`),
				ExpectError: regexp.MustCompile(`16\s+to\s+200\s+characters`),
			},
			{ // the last step is valid, so the post-test destroy can run
				Config: cfg(f, `
resource "statusvale_product" "acme" { name = "Acme Games" }
resource "statusvale_webhook" "ops" {
  product = statusvale_product.acme.id
  url     = "https://hooks.example.com/x"
  secret  = "`+hookSecret+`"
}`),
			},
		},
	})
}

const domainPage = `
resource "statusvale_product" "a" { name = "Acme Games" }
resource "statusvale_product" "b" { name = "Acme Tools" }
`

func domainOf(f *fakeAPI, name string) any {
	for _, p := range f.products {
		if p["name"] == name {
			return p["domain"]
		}
	}
	return "no such product"
}

func TestCustomDomainLifecycle(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	dom := func(host string) string {
		return cfg(f, `
resource "statusvale_product" "p" { name = "Acme Games" }
resource "statusvale_custom_domain" "d" {
  product  = statusvale_product.p.id
  hostname = "`+host+`"
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		CheckDestroy: func(*terraform.State) error {
			if len(f.products) != 0 {
				return fmt.Errorf("products left: %d", len(f.products))
			}
			return nil
		},
		Steps: []resource.TestStep{
			{ // create returns while the domain is pending
				Config: dom("status.example.com"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("statusvale_custom_domain.d", "hostname", "status.example.com"),
					resource.TestCheckResourceAttr("statusvale_custom_domain.d", "status", "pending"),
					resource.TestCheckResourceAttr("statusvale_custom_domain.d", "dns_record.type", "CNAME"),
					resource.TestCheckResourceAttr("statusvale_custom_domain.d", "dns_record.name", "status.example.com"),
					resource.TestCheckResourceAttr("statusvale_custom_domain.d", "dns_record.target", "cname.statusvale.test"),
					resource.TestCheckResourceAttrPair("statusvale_custom_domain.d", "id", "statusvale_product.p", "id"),
				),
			},
			{ // a later refresh picks up the validation result
				Config: dom("status.example.com"),
				Check:  resource.TestCheckResourceAttr("statusvale_custom_domain.d", "status", "active"),
			},
			{ // changing the host name updates in place and registers the new one (pending again)
				Config:           dom("health.example.com"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("statusvale_custom_domain.d", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("statusvale_custom_domain.d", "hostname", "health.example.com"),
					resource.TestCheckResourceAttr("statusvale_custom_domain.d", "dns_record.name", "health.example.com"),
					resource.TestCheckResourceAttr("statusvale_custom_domain.d", "status", "pending"),
				),
			},
			{ResourceName: "statusvale_custom_domain.d", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"status", "ssl_status"}, // the import refresh may find it active
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return s.RootModule().Resources["statusvale_product.p"].Primary.ID, nil
				}},
			{ // removed outside Terraform: the next plan sees the drift and sets the domain again
				PreConfig: func() {
					for _, p := range f.products {
						p["domain"] = nil
						delete(p, "registered")
					}
				},
				Config: dom("health.example.com"),
				Check:  resource.TestCheckResourceAttr("statusvale_custom_domain.d", "hostname", "health.example.com"),
			},
			{ // removing the resource removes the domain and leaves the product
				Config: cfg(f, `resource "statusvale_product" "p" { name = "Acme Games" }`),
				Check: func(*terraform.State) error {
					if d := domainOf(f, "Acme Games"); d != nil {
						return fmt.Errorf("the domain is still set: %v", d)
					}
					return nil
				},
			},
		},
	})
}

// Adding a custom domain over the account's allowance fails with a clear error and changes nothing; removing a domain frees a slot.
func TestCustomDomainLimit(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	f.domainAllowance = 1
	conf := func(a, b string) string {
		out := domainPage
		if a != "" {
			out += `resource "statusvale_custom_domain" "a" {
  product  = statusvale_product.a.id
  hostname = "` + a + `"
}
`
		}
		if b != "" {
			out += `resource "statusvale_custom_domain" "b" {
  product  = statusvale_product.b.id
  hostname = "` + b + `"
}
`
		}
		return cfg(f, out)
	}
	limit := regexp.MustCompile(`Custom\s+domain\s+limit\s+reached[\s\S]*Nothing\s+was\s+created\s+or\s+changed`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{ // the first domain fits the allowance of one
				Config: conf("a.example.com", ""),
				Check:  resource.TestCheckResourceAttr("statusvale_custom_domain.a", "hostname", "a.example.com"),
			},
			{ // a second one is refused; the product stays intact and has no domain
				Config:      conf("a.example.com", "b.example.com"),
				ExpectError: limit,
				Check: func(*terraform.State) error {
					if d := domainOf(f, "Acme Tools"); d != nil {
						return fmt.Errorf("the refused domain was set anyway: %v", d)
					}
					return nil
				},
			},
			{ // removing the first domain frees the slot (Terraform may run both changes in parallel, so this is its own apply)
				Config: conf("", ""),
				Check: func(*terraform.State) error {
					if d := domainOf(f, "Acme Games"); d != nil {
						return fmt.Errorf("the domain is still set: %v", d)
					}
					return nil
				},
			},
			{
				Config: conf("", "b.example.com"),
				Check:  resource.TestCheckResourceAttr("statusvale_custom_domain.b", "hostname", "b.example.com"),
			},
		},
	})
}

func TestBillingDataSource(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	f.domainAllowance = 3
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: cfg(f, `
data "statusvale_billing" "this" {}
output "room" { value = data.statusvale_billing.this.domains.allowed - data.statusvale_billing.this.domains.in_use }`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.statusvale_billing.this", "domains.allowed", "3"),
				resource.TestCheckResourceAttr("data.statusvale_billing.this", "domains.in_use", "0"),
				resource.TestCheckResourceAttr("data.statusvale_billing.this", "probe_packs.standard", "2"),
				resource.TestCheckResourceAttr("data.statusvale_billing.this", "status", "none"),
			),
		}},
	})
}

func TestDataSources(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: cfg(f, acmeProduct+`
data "statusvale_product" "by_slug" {
  slug       = statusvale_product.acme.slug
}
data "statusvale_product" "by_id" { id = statusvale_product.acme.id }
data "statusvale_products" "all" { depends_on = [statusvale_product.acme] }
data "statusvale_service" "by_name" {
  product = statusvale_product.acme.id
  name    = statusvale_service.login.name
}
data "statusvale_service" "by_id" {
  product = statusvale_product.acme.slug
  id      = statusvale_service.login.id
}
data "statusvale_services" "all" {
  product    = statusvale_product.acme.id
  depends_on = [statusvale_service.login]
}
data "statusvale_probe_locations" "all" { depends_on = [statusvale_product.acme] }
data "statusvale_probe_locations" "europe" { continent = "europe" }
`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrPair("data.statusvale_product.by_slug", "id", "statusvale_product.acme", "id"),
				resource.TestCheckResourceAttr("data.statusvale_product.by_slug", "probe_rules.confirmations", "2"),
				resource.TestCheckResourceAttr("data.statusvale_product.by_id", "slug", "acme-games"),
				resource.TestCheckResourceAttr("data.statusvale_products.all", "products.#", "1"),
				resource.TestCheckResourceAttr("data.statusvale_products.all", "products.0.slug", "acme-games"),
				resource.TestCheckResourceAttrPair("data.statusvale_service.by_name", "id", "statusvale_service.login", "id"),
				resource.TestCheckResourceAttr("data.statusvale_service.by_id", "name", "Login"),
				resource.TestCheckResourceAttr("data.statusvale_service.by_id", "status", "operational"),
				resource.TestCheckResourceAttr("data.statusvale_services.all", "services.#", "1"),
				resource.TestCheckResourceAttr("data.statusvale_services.all", "services.0.status_source", "self"),
				resource.TestCheckResourceAttr("data.statusvale_probe_locations.all", "locations.#", "4"),
				resource.TestCheckResourceAttr("data.statusvale_probe_locations.all", "locations.0.id", "us-east"),
				resource.TestCheckResourceAttr("data.statusvale_probe_locations.all", "locations.0.premium", "true"),
				resource.TestCheckResourceAttr("data.statusvale_probe_locations.all", "locations.1.premium", "false"),
				resource.TestCheckResourceAttr("data.statusvale_probe_locations.all", "locations.3.status", "coming_soon"),
				resource.TestCheckResourceAttr("data.statusvale_probe_locations.europe", "locations.#", "2"),
			),
		}},
	})
}

func TestServiceDataSourceNotFound(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: cfg(f, `
resource "statusvale_product" "acme" { name = "Acme Games" }
data "statusvale_service" "x" {
  product = statusvale_product.acme.id
  name    = "Nope"
}`),
			ExpectError: regexp.MustCompile(`No service named "Nope"`),
		}},
	})
}

func TestTokenIsRequiredAndChecked(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	t.Setenv("STATUSVALE_TOKEN", "")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config:      fmt.Sprintf("provider \"statusvale\" {\n  endpoint = \"%s/api/v1\"\n}\nresource \"statusvale_product\" \"p\" { name = \"A\" }", f.srv.URL),
				ExpectError: regexp.MustCompile(`Missing API token`),
			},
			{
				Config:      fmt.Sprintf("provider \"statusvale\" {\n  endpoint = \"%s/api/v1\"\n  token = \"sv_wrong\"\n}\nresource \"statusvale_product\" \"p\" { name = \"A\" }", f.srv.URL),
				ExpectError: regexp.MustCompile(`token was refused`),
			},
		},
	})
}

func TestTokenFromEnvironment(t *testing.T) {
	f := newFake()
	defer f.srv.Close()
	t.Setenv("STATUSVALE_TOKEN", "sv_test")
	t.Setenv("STATUSVALE_ENDPOINT", f.srv.URL+"/api/v1")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: `provider "statusvale" {}
resource "statusvale_product" "p" { name = "Env Example" }`,
			Check: resource.TestCheckResourceAttr("statusvale_product.p", "slug", "env-example"),
		}},
	})
}
