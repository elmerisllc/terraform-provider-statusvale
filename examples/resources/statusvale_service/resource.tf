resource "statusvale_service" "login" {
  product = statusvale_product.acme_games.id
  name    = "Login"
  group   = "Core"

  # "probes": only the probes write the status (major_outage when every probe
  # location is down). "self" (default): you or an incident set the status.
  status_source = "probes"
}

# `status` is read-only: it changes outside Terraform.
output "login_status" {
  value = statusvale_service.login.status
}
