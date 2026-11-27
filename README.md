# Terraform provider for Status Vale

[![test](https://github.com/elmerisllc/terraform-provider-statusvale/actions/workflows/test.yml/badge.svg)](https://github.com/elmerisllc/terraform-provider-statusvale/actions/workflows/test.yml)

Manage [Status Vale](https://statusvale.com) (hosted status pages with uptime probes and webhooks) from Terraform: status pages with custom domains, services, HTTP probes from several locations, and signed webhooks for status changes.

```hcl
terraform {
  required_providers {
    statusvale = { source = "elmerisllc/statusvale" }
  }
}

provider "statusvale" {} # the token comes from STATUSVALE_TOKEN

resource "statusvale_product" "acme_games" {
  name = "Acme Games"
}

resource "statusvale_custom_domain" "status" {
  product  = statusvale_product.acme_games.id
  hostname = "status.example.com" # you create the CNAME from dns_record in your own DNS
}

resource "statusvale_service" "login" {
  product       = statusvale_product.acme_games.id
  name          = "Login"
  status_source = "probes" # probes write the status
}

resource "statusvale_probe" "login" {
  product   = statusvale_product.acme_games.id
  service   = statusvale_service.login.id
  type      = "standard"
  locations = ["us-east", "ie"]
  url       = "https://api.example.com/healthz"
}

resource "statusvale_webhook" "ops" {
  product = statusvale_product.acme_games.id
  url     = "https://hooks.example.com/statusvale"
  secret  = random_password.webhook.result # your own value, also given to your receiver
}

resource "random_password" "webhook" {
  length  = 48
  special = false
}
```

Every resource and data source has a reference page with arguments, attributes, examples and import syntax in [docs/](docs/), and complete examples in [examples/](examples/). [llms.txt](llms.txt) lists the same pages for AI assistants.

## Install

The listing on the Terraform Registry is pending. Until it is live, install the signed release by hand (this works today). Each [GitHub release](https://github.com/elmerisllc/terraform-provider-statusvale/releases) carries a zip per platform, a `SHA256SUMS` file and its signature `SHA256SUMS.sig`, signed with the key `ED44 4BC2 F9FA 6B97 77FA  2DD3 2AAD E6A6 6F09 51D4` (public key: [KEYS.asc](KEYS.asc)).

```sh
VERSION=0.1.0; OS=linux; ARCH=amd64   # OS: linux, darwin, windows, freebsd; ARCH: amd64, arm64, 386, arm
BASE=https://github.com/elmerisllc/terraform-provider-statusvale/releases/download/v$VERSION
ZIP=terraform-provider-statusvale_${VERSION}_${OS}_${ARCH}.zip
SUMS=terraform-provider-statusvale_${VERSION}_SHA256SUMS

cd "$(mktemp -d)"
curl -fsSLO "$BASE/$ZIP" -O "$BASE/$SUMS" -O "$BASE/$SUMS.sig"
curl -fsSLO https://raw.githubusercontent.com/elmerisllc/terraform-provider-statusvale/main/KEYS.asc

# verify: Terraform does not check the signature of a manually installed provider
gpg --import KEYS.asc
gpg --verify "$SUMS.sig" "$SUMS"                 # expect "Good signature", fingerprint above
sha256sum --ignore-missing -c "$SUMS"            # macOS: shasum -a 256 --ignore-missing -c "$SUMS"

# install into Terraform's default local plugin folder (Windows: %APPDATA%\terraform.d\plugins)
DIR=~/.terraform.d/plugins/registry.terraform.io/elmerisllc/statusvale
mkdir -p "$DIR" && mv "$ZIP" "$DIR/"
```

Use `source = "elmerisllc/statusvale"` and `version = "0.1.0"` in `required_providers`, and run `terraform init`; Terraform finds the zip there and reports it as unauthenticated. To install on several platforms or machines, put the zip in a shared folder and point a `filesystem_mirror` block in your CLI configuration at it, see [Terraform's provider installation settings](https://developer.hashicorp.com/terraform/cli/config/config-file#provider-installation). Run `terraform providers lock -fs-mirror=<folder> -platform=<os_arch>` once per platform to record every platform's checksum in `.terraform.lock.hcl`.

## Authentication

A management API token (`sv_...`) with scope `manage`, from `STATUSVALE_TOKEN` or the `token` argument. Tokens belong to one account (tenant) and everything is managed inside it. A token with scope `read` cannot create or change anything. `STATUSVALE_ENDPOINT` or `endpoint` changes the API base URL (default `https://statusvale.com/api/v1`).

## Resources and data sources

| Resource | Manages |
|---|---|
| `statusvale_product` | a status page: name, slug, address, the page's probe rule |
| `statusvale_custom_domain` | the page's custom domain, with the DNS record you create in your own DNS and the validation status |
| `statusvale_service` | a service (component) on the page and where its status comes from (`self` or `probes`) |
| `statusvale_probe` | an HTTP check of one of your endpoints from up to five locations (`standard` or `premium`) |
| `statusvale_webhook` | a signed webhook for service status changes (you choose the secret) |

Data sources: `statusvale_product`, `statusvale_products`, `statusvale_service`, `statusvale_services`, `statusvale_probe_locations` (public list with continent filter and the types offered per location), `statusvale_billing` (what the account bought: custom domain allowance and probe packs, to check before applying).

## Things to know

- **The service `status` is read-only.** It changes outside Terraform (probes write it for `status_source = "probes"`; people and incidents write it otherwise), so Terraform never reverts it. Manual status changes, incidents, maintenances and subscribers are **not** managed by Terraform; incidents are created only through the API or MCP.
- **Probe slots.** Every probe in every location uses one slot of its type. Without a free slot a create fails with `plan_limit` and nothing is created; buying probe packs raises the limit. A known location that has no runner yet fails with `location_unavailable` ("Location not available. Try again later."); choose another location (see `statusvale_probe_locations`) or apply again later. The provider reports both clearly and never retries them on its own.
- **`type` and `locations` of a probe cannot change in place**; changing them replaces the probe (delete, then create).
- **Header values and the body of a premium probe are write-only.** The API never returns them. They are stored in the state as sensitive values, and Terraform only notices added or removed header names. They cannot be imported.
- **You choose the webhook secret.** `secret` is a required, sensitive argument (16 to 200 characters, no whitespace; use 32 or more random ones, for example from `random_password` or a secret store). Give the same value to your receiver. Status Vale stores it encrypted and never returns it, so Terraform keeps your value in the state (protect the state) and never reads it back. Changing it updates the webhook in place and the old secret stops working at once; to rotate without failed deliveries, let your receiver accept both secrets for a while. After an import the next apply sends the configured secret. Deliveries are signed with HTTP Message Signatures (RFC 9421) and a Content-Digest (RFC 9530); [how to verify them](https://statusvale.com/integrations#webhooks).
- **A webhook that fails 30 deliveries in a row is switched off by the API.** The next plan shows `enabled` as a change; applying switches it on again.
- **Custom domains and DNS.** Status Vale does not manage DNS and this provider never creates DNS records. Your DNS can be hosted anywhere and stays yours: Status Vale gives you the record to create (`dns_record`: name, type `CNAME`, target) and then validates it. Create the record wherever your DNS is hosted: your DNS provider's panel, a registrar panel, any Terraform DNS provider (the examples show Amazon Route 53 and Cloudflare) or by hand. `terraform apply` returns while the domain's `status` is `pending` and does not wait; it becomes `active` on a later refresh or apply, once the record exists and has propagated (a few minutes, longer if your DNS is slow). `error` carries the reason if validation fails.
- **Custom domain limit.** The number of custom domains of an account is limited by its active domain packages (one is free while buying is closed), so creating a `statusvale_custom_domain` (or changing its hostname to a new one) can fail with the error "Custom domain limit reached"; nothing is created or changed. Buy another domain package on the [billing page](https://statusvale.com/my/billing), or remove a domain from another page first. Terraform may run both changes of one apply in parallel, so do the removal in an earlier apply. The `statusvale_billing` data source shows the allowance (`domains.allowed`, `domains.in_use`) so you can check it before applying.
- **Secrets live in the state.** Protect the state (encrypted backend, restricted access).
- **Probe only your own endpoints.**
- Deleting a product deletes its services, probes, webhooks and incidents.

## Support and contributing

- Questions and ideas: [GitHub Discussions](https://github.com/elmerisllc/terraform-provider-statusvale/discussions) or an issue, see [SUPPORT.md](SUPPORT.md).
- Bugs and feature requests: [issues](https://github.com/elmerisllc/terraform-provider-statusvale/issues/new/choose).
- Security problems: [SECURITY.md](SECURITY.md); please do not open a public issue.
- Contributing: [CONTRIBUTING.md](CONTRIBUTING.md). Conduct: [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md). Changes: [CHANGELOG.md](CHANGELOG.md).

## Develop

```
make test      # unit tests + the Terraform CLI against an in-memory fake API (needs terraform in PATH)
make docs      # regenerate docs/ with tfplugindocs
make install   # go install, then use a dev_overrides block in ~/.terraformrc
```

## License

[MPL-2.0](LICENSE).
