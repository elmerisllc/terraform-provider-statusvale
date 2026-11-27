# Locations where a standard probe can run today.
data "statusvale_probe_locations" "europe" {
  continent = "europe"
}

output "european_standard_locations" {
  value = [for l in data.statusvale_probe_locations.europe.locations : l.id if l.standard]
}
