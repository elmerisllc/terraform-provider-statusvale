# Changelog

All notable changes to this provider. The format follows [Keep a Changelog](https://keepachangelog.com/), versions follow [Semantic Versioning](https://semver.org/).

## Unreleased

- `statusvale_product`: new optional arguments `logo_url` and `website_url` (https URLs): the page shows the logo before its name and a "Back to <host>" link; removing an argument removes the setting. The `statusvale_product` and `statusvale_products` data sources return both (null when unset).

## 0.1.0 - 2026-11-27

First release:

- Resources: `statusvale_product`, `statusvale_custom_domain` (the page's custom domain; you create the DNS record it reports in your own DNS, the provider never does), `statusvale_service`, `statusvale_probe` (standard and premium), `statusvale_webhook` (you choose the `secret`; deliveries are signed with RFC 9421 and RFC 9530).
- Data sources: `statusvale_product`, `statusvale_products`, `statusvale_service`, `statusvale_services`, `statusvale_probe_locations`, `statusvale_billing` (custom domain allowance and probe packs).
- A clear "Custom domain limit reached" error when the account has no free custom domain (nothing is created or changed).
- Clear errors for a missing probe slot (`plan_limit`), a location that is not available yet (`location_unavailable`), unknown locations and invalid fields.
- Signed releases; install by hand until the Terraform Registry listing is live.
