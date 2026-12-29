# Resource: orbstack_machine

Creates and manages an OrbStack Linux machine. Requires OrbStack 2.2.0 or later;
`static_ip`, `touch_id_sudo`, `nixos_config` and `power_state = "paused"` require 2.3.0 or later.

## Example Usage

```hcl
resource "orbstack_machine" "web" {
  name       = "web-1"
  image      = "fedora:44" # pin a version; OrbStack's default version changes
  arch       = "arm64"     # or "amd64" (Rosetta)
  username   = "ansible"
  cpus       = 2
  memory_mib = 2048
  disk_gib   = 16

  cloud_init = <<-EOT
    #cloud-config
    packages:
      - python3
  EOT

  timeouts = {
    create = "30m"
  }
}
```

### Connecting with SSH or Ansible

Machines don't run sshd: OrbStack proxies SSH for every machine through the
host alias `orb` (`ssh <user>@<machine>@orb`). OrbStack adds
`Include ~/.orbstack/ssh/config` to `~/.ssh/config`; `ssh_config_file` points
to that file for tools that should not rely on the include.

```hcl
resource "local_file" "inventory" {
  filename = "inventory.yml"
  content = yamlencode({
    all = {
      hosts = {
        (orbstack_machine.web.name) = {
          ansible_host                 = orbstack_machine.web.ssh_host
          ansible_user                 = orbstack_machine.web.ssh_user
          ansible_ssh_private_key_file = orbstack_machine.web.ssh_private_key_file
          ansible_ssh_common_args      = "-F ${orbstack_machine.web.ssh_config_file}"
        }
      }
    }
  })
}
```

Machines reach each other by `ip_address` or `dns_name` (`<name>.orb.local`).

### Isolated machine

```hcl
resource "orbstack_machine" "sandbox" {
  name              = "sandbox"
  image             = "debian:bookworm"
  isolated          = true
  isolate_network   = true
  forward_ssh_agent = false
  mounts            = ["/Users/me/src/project:/work"]
}
```

### Networking

```hcl
resource "orbstack_machine" "app" {
  name           = "app"
  image          = "ubuntu:noble"
  static_ip      = "192.168.139.200" # in the second half of network.subnet4
  http_port      = 3000              # http://app.orb.local
  https_port     = 3443
  https_redirect = false
}
```

### NixOS

```hcl
resource "orbstack_machine" "nix" {
  name         = "nix"
  image        = "nixos"
  nixos_config = "${path.module}/flake.nix#nix"
}
```

The configuration must import `/etc/nixos/orbstack-defaults.nix`.

## Argument Reference

| Name | Type | Default | Description |
|------|------|---------|-------------|
| `name` | string | required | Machine name: letters, digits, dots and hyphens, starting with a letter or digit. Changing it renames the machine in place. |
| `image` | string | `"ubuntu"` | `DISTRO[:VERSION]`, for example `fedora:44`, `debian:bookworm`, `alma:9`. See `orb create --help` for the list. **Replaces** the machine. |
| `arch` | string | host architecture | `arm64` or `amd64`. **Replaces** the machine. |
| `username` | string | macOS username | Default user (passwordless sudo). **Replaces** the machine. |
| `cloud_init` | string | - | cloud-init user data. Applied once at creation; `orb create` waits until cloud-init has finished. Conflicts with `cloud_init_file`. **Replaces** the machine. |
| `cloud_init_file` | string | - | Path to a cloud-init file. Only the path is tracked; use `cloud_init = file("...")` to replace the machine when the content changes. **Replaces** the machine. |
| `cpus` | number | unlimited | CPU core limit. Changed in place. |
| `memory_mib` | number | unlimited | Memory limit in MiB, at least `1024` (OrbStack's minimum). Changed in place. |
| `disk_gib` | number | unlimited | Disk usage limit in GiB. Changed in place. |
| `isolated` | bool | `false` | Isolated machine: no file sharing or macOS integration. Changed in place; restarts the machine. |
| `isolate_network` | bool | `false` | Block an isolated machine from other machines and host IPs. Requires `isolated`. Changed in place; restarts the machine. |
| `forward_ssh_agent` | bool | - | Forward the SSH agent into an isolated machine. Requires `isolated` (other machines always forward it). Changed in place; restarts the machine. |
| `mounts` | list(string) | - | `SOURCE[:DEST]` host directories for an isolated machine. Requires `isolated`. Changed in place; restarts the machine. |
| `static_ip` | string | assigned | Static IPv4 address in the machine subnet. Changed in place; restarts the machine. |
| `http_port` | number | automatic | Port behind `http://<name>.orb.local`. Changed in place. |
| `https_port` | number | automatic | Port behind `https://<name>.orb.local`. Changed in place. |
| `https_redirect` | bool | global setting | Redirect HTTP to HTTPS. Changed in place. OrbStack 2.3.2 forgets `false` when it restarts; the next apply sets it again. |
| `touch_id_sudo` | bool | `false` | Confirm sudo with Touch ID. Needs sudo with PAM support (not Alpine). Changed in place. |
| `nixos_config` | string | - | NixOS only: `PATH[#ATTR]` of a configuration or flake. Only the path is tracked. **Replaces** the machine. |
| `power_state` | string | `running` | `running`, `paused` (frozen in memory) or `stopped`. |
| `default_machine` | bool | - | `true` makes this OrbStack's default machine (and keeps it so). `false` or unset leaves the default alone: OrbStack cannot unset it and makes the first machine the default itself. |
| `timeouts` | object | create `20m`, update `10m`, delete `5m` | Operation timeouts. The provider settings `create_timeout`/`delete_timeout` change the defaults. |
| `validate_image` | bool | - | **Deprecated**, ignored. |

## Attributes Reference

| Name | Description |
|------|-------------|
| `id` | OrbStack machine ID (stable across renames). |
| `distro`, `version` | Distribution and version as reported by OrbStack. |
| `status` | `running`, `paused`, `stopped` or `provisioning`. |
| `ip_address`, `ipv6_address` | Addresses on OrbStack's bridge network; empty while stopped. |
| `dns_name` | `<name>.orb.local`. |
| `ssh_host` | `orb` (host alias defined in `ssh_config_file`). |
| `ssh_user` | `<username>@<name>`. |
| `ssh_port` | `32222`, OrbStack's SSH server on 127.0.0.1. |
| `ssh_private_key_file` | `~/.orbstack/ssh/id_ed25519`. |
| `ssh_config_file` | `~/.orbstack/ssh/config`. |
| `created_at` | **Deprecated**, always null. |

## Behaviour

- A machine deleted outside Terraform is removed from state and planned for
  creation again; destroying an already-deleted machine succeeds.
- If a machine with the same name already exists, creation fails instead of
  adopting it. Use `terraform import` to manage it.
- If `orb create` fails after the machine was created (for example a timeout),
  the machine is kept in state as tainted and replaced on the next apply, so
  nothing is orphaned.
- The Fedora, Debian and Ubuntu container images don't all include Python;
  install it with cloud-init (`packages: [python3]`) before running Ansible.

## Import

```shell
terraform import orbstack_machine.web web-1          # by name
terraform import orbstack_machine.web 01M8XK6PNJ...  # by OrbStack ID
```
