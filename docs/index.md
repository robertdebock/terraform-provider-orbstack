# OrbStack Provider

The OrbStack provider is used to manage OrbStack Linux machines and settings using Terraform.

## Example Usage

```hcl
terraform {
  required_providers {
    orbstack = {
      source  = "robertdebock/orbstack"
      version = "~> 4.0"
    }
  }
}

provider "orbstack" {
  # orb_path = "/usr/local/bin/orb"  # Optional: path to the orb CLI
}

resource "orbstack_machine" "vm" {
  name  = "demo-vm"
  image = "ubuntu:noble"
}
```

## Requirements

- macOS with **OrbStack 2.2.0+**; **2.3.0+** for static IPs, pause, Touch ID sudo and NixOS configurations, and the newest settings
- **Terraform 1.6+**

## Provider Configuration

| Name | Type | Default | Description |
|------|------|---------|-------------|
| `orb_path` | `string` | `"orb"` | Path to the OrbStack CLI. |
| `create_timeout` | `string` | `"20m"` | Default create timeout for machines; a machine's `timeouts.create` overrides it. |
| `delete_timeout` | `string` | `"5m"` | Default delete timeout for machines; a machine's `timeouts.delete` overrides it. |
| `default_user` | `string` | - | **Deprecated**, ignored. Use the machine's `username`. |
| `default_ssh_key_path` | `string` | - | **Deprecated**, ignored. See the machine's `ssh_private_key_file`. |

## Resources

- [`orbstack_machine`](resources/machine.md) - Linux machines
- [`orbstack_config`](resources/config.md) - Global settings (CPU, memory, Rosetta, ...)
- [`orbstack_docker_config`](resources/docker_config.md) - Docker engine settings
- [`orbstack_network_config`](resources/network_config.md) - Network settings
- [`orbstack_machine_config`](resources/machine_config.md) - Settings shared by all machines
- [`orbstack_k8s_config`](resources/k8s_config.md) - Enable or disable Kubernetes

The settings resources only manage the arguments you set, and restart
OrbStack only when a changed setting requires it (see
[`orbstack_config`](resources/config.md#restarts)).

## Data Sources

- [`orbstack_machine`](data-sources/machine.md) - Read an existing machine
- [`orbstack_k8s_status`](data-sources/k8s_status.md) - Kubernetes status

## Docker Integration

**Note**: This provider does not include Docker container management resources. OrbStack is fully compatible with the standard Docker API, so you should use the [kreuzwerker/docker provider](https://registry.terraform.io/providers/kreuzwerker/docker/latest) for managing Docker containers.

## Examples

See the [examples](https://github.com/robertdebock/terraform-provider-orbstack/tree/master/examples) directory for complete usage examples:

- [Cloud-init](https://github.com/robertdebock/terraform-provider-orbstack/tree/master/examples/cloud-init)
- [Machine](https://github.com/robertdebock/terraform-provider-orbstack/tree/master/examples/machine)
- [Kubernetes config](https://github.com/robertdebock/terraform-provider-orbstack/tree/master/examples/k8s_config)
