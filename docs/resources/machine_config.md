# Resource: orbstack_machine_config

Manages settings shared by all OrbStack Linux machines. Only the arguments you
set are managed; the others are read from OrbStack. See
[`orbstack_config`](config.md#restarts) for how restarts work.

## Example Usage

```hcl
resource "orbstack_machine_config" "main" {
  expose_ports_to_lan = false
  forward_ports       = true
}
```

## Argument Reference

| Name | Type | `orb config` key | Restart | Description |
|------|------|------------------|---------|-------------|
| `expose_ports_to_lan` | bool | `machines.expose_ports_to_lan` | yes | Expose ports machines listen on to the LAN. |
| `forward_ports` | bool | `machines.forward_ports` | yes | Forward ports machines listen on to localhost on the Mac. |
| `image_cache_size_mib` | number | `machines.image_cache_size_mib` | no | Size limit of the machine image cache; `0` is OrbStack's default. |
| `separate_dock_icons` | bool | `machines.separate_dock_icons` | yes | Group windows by Linux app in the Dock. |
| `x11` | string | `machines.x11` | yes | `native` or `satellite`. |
| `restart` | bool | - | - | Restart OrbStack when a changed setting needs it. Default `true`. |

## Attributes Reference

| Name | Description |
|------|-------------|
| `id` | `orbstack-machines-globals`. |
| `status` | OrbStack status, `running` or `stopped`. |
