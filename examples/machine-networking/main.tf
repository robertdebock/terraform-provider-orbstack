terraform {
  required_providers {
    orbstack = {
      source = "robertdebock/orbstack"
    }
  }
}

# Static IPs, Touch ID sudo and pausing need OrbStack 2.3.0 or later.
resource "orbstack_machine" "app" {
  name  = "app-vm"
  image = "ubuntu:noble"

  cpus       = 2
  memory_mib = 2048
  disk_gib   = 16

  static_ip      = "192.168.139.200" # in the second half of network.subnet4
  http_port      = 3000              # http://app-vm.orb.local
  https_port     = 3443
  https_redirect = false
}
