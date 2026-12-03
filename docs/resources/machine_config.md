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
| `restart` | bool | - | - | Restart OrbStack when a changed setting needs it. Default `true`. |

## Attributes Reference

| Name | Description |
|------|-------------|
| `id` | `orbstack-machines-globals`. |
| `status` | OrbStack status, `running` or `stopped`. |
