data "statusvale_products" "all" {}

output "status_page_urls" {
  value = [for p in data.statusvale_products.all.products : p.url]
}
