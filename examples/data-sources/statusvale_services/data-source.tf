data "statusvale_services" "acme_games" {
  product = "acme-games"
}

output "service_names" {
  value = [for s in data.statusvale_services.acme_games.services : s.name]
}
