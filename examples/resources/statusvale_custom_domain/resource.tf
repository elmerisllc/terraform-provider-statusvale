resource "statusvale_custom_domain" "status" {
  product  = statusvale_product.acme_games.id
  hostname = "status.example.com"
}

# Status Vale does not manage DNS and this provider never creates DNS records: you create
# the record from dns_record wherever your DNS is hosted (your DNS provider's panel, a
# registrar panel, any Terraform DNS provider, or by hand). Two examples with Terraform:
#
#   Amazon Route 53
#   resource "aws_route53_record" "status" {
#     zone_id = var.zone_id
#     name    = statusvale_custom_domain.status.dns_record.name
#     type    = statusvale_custom_domain.status.dns_record.type
#     ttl     = 300
#     records = [statusvale_custom_domain.status.dns_record.target]
#   }
#
#   Cloudflare
#   resource "cloudflare_dns_record" "status" {
#     zone_id = var.zone_id
#     name    = statusvale_custom_domain.status.dns_record.name
#     type    = statusvale_custom_domain.status.dns_record.type
#     content = statusvale_custom_domain.status.dns_record.target
#     ttl     = 1
#   }
#
# `terraform apply` returns while status is "pending" and does not wait for the record. The
# status becomes "active" on a later refresh or apply, once the record exists and has
# propagated (a few minutes, longer if your DNS is slow); `error` carries the reason if
# validation fails.
#
# Adding a custom domain can fail with "Custom domain limit reached": the number of custom
# domains of an account is limited by its active domain packages. Nothing is created then.
output "status_page_dns" {
  value = statusvale_custom_domain.status.dns_record
}

output "status_page_domain_status" {
  value = statusvale_custom_domain.status.status
}
