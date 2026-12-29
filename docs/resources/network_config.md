# Resource: orbstack_network_config

Manages OrbStack's network settings. Only the arguments you set are managed;
the others are read from OrbStack. See [`orbstack_config`](config.md#restarts)
for how restarts work.

## Example Usage

```hcl
resource "orbstack_network_config" "main" {
  ipv4_subnet    = "192.168.138.0/23"
  bridge_enabled = true
}
```

## Argument Reference

| Name | Type | `orb config` key | Restart | Description |
|------|------|------------------|---------|-------------|
| `ipv4_subnet` | string | `network.subnet4` | yes | IPv4 subnet (CIDR) for machines and containers. |
| `bridge_enabled` | bool | `network_bridge` | no | Make machine and container IPs reachable from macOS. |
| `expose_ssh_port` | bool | `ssh.expose_port` | yes | Expose OrbStack's SSH server (port 32222) to the LAN. |
| `expose_domains_to_lan` | bool | `network.expose_domains_to_lan` | no | Expose `.orb.local` domains to the LAN. |
| `https` | bool | `network.https` | no | Serve `.orb.local` domains over HTTPS. |
| `https_redirect` | bool | `network.https_redirect` | no | Redirect HTTP to HTTPS. |
| `proxy` | string, sensitive | `network_proxy` | no | `auto`, `none`, or an `http`, `https`, `socks5` or `socks5h` URL. |
| `proxy_exclude` | string | `network.proxy.exclude` | no | Hosts that bypass the proxy, comma-separated. |
| `proxy_pac_url` | string | `network.proxy.pac_url` | no | PAC file URL. Implies `proxy = "auto"`; `""` goes back to the macOS settings. |
| `restart` | bool | - | - | Restart OrbStack when a changed setting needs it. Default `true`. |

## Attributes Reference

| Name | Description |
|------|-------------|
| `id` | `orbstack-network-config`. |
| `status` | OrbStack status, `running` or `stopped`. |
