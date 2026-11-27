# What the account has bought and how much is in use. A new custom domain needs a free
# slot: one per active domain package (one is free while buying is closed).
data "statusvale_billing" "this" {}

output "custom_domains_free" {
  value = data.statusvale_billing.this.domains.allowed - data.statusvale_billing.this.domains.in_use
}

# Domains already in use include the ones Terraform manages, so a `precondition` on a
# statusvale_custom_domain would also fail on later plans; read the number before adding
# a domain instead.
