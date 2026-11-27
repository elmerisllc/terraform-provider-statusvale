data "statusvale_service" "login" {
  product = "acme-games"
  name    = "Login"
}

output "login_status" {
  value = data.statusvale_service.login.status
}
