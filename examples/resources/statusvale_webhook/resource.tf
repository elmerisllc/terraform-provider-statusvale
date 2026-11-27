# You choose the signing secret: here a random one that Terraform generates and keeps in
# its state (a variable or a secret store works too). 16 to 200 characters, no whitespace.
resource "random_password" "webhook" {
  length  = 48
  special = false
}

resource "statusvale_webhook" "ops" {
  product = statusvale_product.acme_games.id
  url     = "https://hooks.example.com/statusvale"
  secret  = random_password.webhook.result
}

# Give the same value to your receiver. Status Vale never returns the secret, and Terraform
# keeps it in the state, so protect the state. Changing the secret updates the webhook in place.
#
# Deliveries are signed with HTTP Message Signatures (RFC 9421) and carry a Content-Digest
# (RFC 9530); how to verify them (with a Node receiver) is described at
# https://statusvale.com/integrations#webhooks
output "webhook_secret_for_the_receiver" {
  value     = random_password.webhook.result
  sensitive = true
}
