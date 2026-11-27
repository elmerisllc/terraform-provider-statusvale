terraform {
  required_providers {
    statusvale = {
      source = "elmerisllc/statusvale"
    }
  }
}

# The token comes from the STATUSVALE_TOKEN environment variable: a management
# token (sv_...) with scope manage. Keep it out of the configuration.
provider "statusvale" {}
