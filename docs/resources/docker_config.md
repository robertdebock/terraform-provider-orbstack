# Resource: orbstack_docker_config

Manages OrbStack's Docker engine settings. Only the arguments you set are
managed; the others are read from OrbStack. See
[`orbstack_config`](config.md#restarts) for how restarts work.

Use the [kreuzwerker/docker](https://registry.terraform.io/providers/kreuzwerker/docker/latest)
provider with `docker_endpoint` to manage containers.

## Example Usage

```hcl
resource "orbstack_docker_config" "main" {
  set_context         = true
  expose_ports_to_lan = false
}

provider "docker" {
  host = orbstack_docker_config.main.docker_endpoint
}
```

## Argument Reference

| Name | Type | `orb config` key | Restart | Description |
|------|------|------------------|---------|-------------|
| `set_context` | bool | `docker.set_context` | no | Switch the Docker CLI context to `orbstack` when OrbStack starts. |
| `expose_ports_to_lan` | bool | `docker.expose_ports_to_lan` | yes | Expose published ports to the LAN instead of localhost only. |
| `node_name` | string | `docker.node_name` | yes | Docker node name. |
| `restart` | bool | - | - | Restart OrbStack when a changed setting needs it. Default `true`. |

## Attributes Reference

| Name | Description |
|------|-------------|
| `id` | `orbstack-docker-config`. |
| `status` | State of the Docker engine (`running` or `stopped`). |
| `docker_endpoint` | `unix://` path of `~/.orbstack/run/docker.sock`. |
| `context_active` | Whether `orbstack` is the current Docker CLI context. |
