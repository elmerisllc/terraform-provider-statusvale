# Standard probe: every 5 minutes from two locations (two probe slots).
resource "statusvale_probe" "login_health" {
  product   = statusvale_product.acme_games.id
  service   = statusvale_service.login.id
  type      = "standard"
  locations = ["us-east", "ie"]
  url       = "https://api.example.com/healthz"
  expect    = { status = ["200"] }
}

# Premium probe: faster, fixed source addresses, headers, a body and response checks.
resource "statusvale_probe" "login_flow" {
  product   = statusvale_product.acme_games.id
  service   = statusvale_service.login.id
  type      = "premium"
  locations = ["us-east"]
  url       = "https://api.example.com/v1/login/check"
  method    = "POST"
  interval  = 60
  headers   = { "X-Probe" = "statusvale", "Content-Type" = "application/json" }
  body      = jsonencode({ ping = true })
  expect = {
    status        = ["200"]
    body_contains = "ok"
    max_ms        = 800
  }
}

# Allow-list these addresses at your firewall (premium probes only).
output "probe_source_ips" {
  value = statusvale_probe.login_flow.source_ips
}
