data "statusvale_product" "acme_games" {
  slug = "acme-games"
}

output "status_page_url" {
  value = data.statusvale_product.acme_games.url
}
