resource "statusvale_product" "acme_games" {
  name        = "Acme Games"
  description = "Live status of the Acme Games services."

  # How many failed checks in a row turn a probe location down (1 to 10, default 2).
  probe_rules = { confirmations = 3 }
}

output "status_page_url" {
  value = statusvale_product.acme_games.address_url
}

# To serve the page from your own host name as well, add a statusvale_custom_domain.
