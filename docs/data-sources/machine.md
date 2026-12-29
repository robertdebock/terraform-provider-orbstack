# Data Source: orbstack_machine

Reads an existing OrbStack machine.

## Example Usage

```hcl
data "orbstack_machine" "existing" {
  name = "my-vm" # name or OrbStack machine ID
}

output "ssh" {
  value = "ssh ${data.orbstack_machine.existing.ssh_user}@${data.orbstack_machine.existing.ssh_host}"
}
```

## Argument Reference

| Name | Type | Description |
|------|------|-------------|
| `name` | string | Machine name or OrbStack machine ID. Reading a machine that does not exist is an error. |

## Attributes Reference

| Name | Description |
|------|-------------|
| `id` | OrbStack machine ID. |
| `distro`, `version`, `arch` | Image details. |
| `username` | Default user. |
| `cpus`, `memory_mib`, `disk_gib` | Resource limits; null when unlimited. |
| `isolated`, `isolate_network`, `forward_ssh_agent` | Isolation settings. |
| `mounts` | Selective host mounts as `SOURCE:DEST`. |
| `static_ip` | Configured static IPv4 address; null when assigned by OrbStack. |
| `http_port`, `https_port`, `https_redirect` | `.orb.local` domain settings; null when not set. |
| `touch_id_sudo` | Whether sudo is confirmed with Touch ID. |
| `status` | `running`, `paused`, `stopped` or `provisioning`. |
| `ip_address`, `ipv6_address` | Addresses; empty while stopped. |
| `dns_name` | `<name>.orb.local`. |
| `ssh_host`, `ssh_user`, `ssh_port`, `ssh_private_key_file`, `ssh_config_file` | See the `orbstack_machine` resource. |
| `default_machine` | Whether this is OrbStack's default machine. |
| `created_at` | **Deprecated**, always null. |
