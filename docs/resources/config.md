# Resource: orbstack_config

Manages OrbStack's global settings (`orb config`). Only the arguments you set
are managed; the others are read from OrbStack and left alone. A setting is
only written when its value differs, so an apply without changes never
disturbs OrbStack.

## Example Usage

```hcl
resource "orbstack_config" "main" {
  cpu            = 6
  memory_mib     = 8192
  start_at_login = true
}
```

## Argument Reference

| Name | Type | `orb config` key | Restart | Description |
|------|------|------------------|---------|-------------|
| `cpu` | number | `cpu` | yes | CPU cores available to OrbStack. |
| `memory_mib` | number | `memory_mib` | yes | Memory limit in MiB. |
| `start_at_login` | bool | `app.start_at_login` | no | Start OrbStack at login. |
| `pause_on_sleep` | bool | `power.pause_in_sleep` | yes | Pause OrbStack while the Mac sleeps. |
| `rosetta_enabled` | bool | `rosetta` | yes | Use Rosetta to run amd64 code. |
| `setup_user_admin` | bool | `setup.use_admin` | yes | Use admin privileges for setup. |
| `wait_for_container_stop` | bool | `app.wait_for_container_stop` | no | Wait for containers to stop before OrbStack stops. |
| `data_discard` | string | `data.discard` | yes | Return deleted space to macOS: `sync`, `async` or `off`. |
| `allow_data_backup` | bool | `data_allow_backup` | no | Include OrbStack's data in Time Machine backups. |
| `hide_shared_volume` | bool | `mount_hide_shared` | yes | Hide the OrbStack volume from Desktop and Finder. |
| `restart` | bool | - | - | Restart OrbStack when a changed setting needs it. Default `true`; see below. |

## Attributes Reference

| Name | Description |
|------|-------------|
| `id` | `orbstack-config`. |
| `status` | OrbStack status, `running` or `stopped`. |

## Restarts

Some settings only take effect after OrbStack restarts (`orb config set` says
so). When such a setting changes and `restart` is `true`, the provider runs
`orb stop` and `orb start`. **A restart stops all machines and containers**
and then starts the ones that were running. With `restart = false` the change
is stored and applies at the next OrbStack start.

Destroying the resource stops managing the settings; their values are kept.
