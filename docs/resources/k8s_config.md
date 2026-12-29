# Resource: orbstack_k8s_config

Enables or disables OrbStack's Kubernetes cluster. Enabling and disabling use
`orb start k8s` / `orb stop k8s` and need no OrbStack restart; the provider
waits until the API server (`127.0.0.1:26443`) is up or down.

OrbStack adds an `orbstack` context to your kubeconfig and **makes it the
current context** when Kubernetes starts.

## Example Usage

```hcl
resource "orbstack_k8s_config" "cluster" {
  enabled = true
}

provider "kubernetes" {
  config_path    = orbstack_k8s_config.cluster.kubeconfig_path
  config_context = "orbstack"
}
```

## Argument Reference

| Name | Type | Description |
|------|------|-------------|
| `enabled` | bool | Required. Run Kubernetes (`k8s.enable`). |
| `expose_services` | bool | Expose services to the LAN instead of localhost only (`k8s.expose_services`). Needs a restart; read from OrbStack when unset. |
| `kubeconfig_use_domain` | bool | Use `k8s.orb.local` as the API server address (`k8s.kubeconfig_use_domain`). Needs a restart. |
| `tls_san` | string | Extra names or IPs for the API server certificate, comma-separated (`k8s.tls_san`). Needs a restart. |
| `restart` | bool | Restart OrbStack when a changed setting needs it. Default `true`; see [`orbstack_config`](config.md#restarts). |

## Attributes Reference

| Name | Description |
|------|-------------|
| `id` | `orbstack-k8s`. |
| `status` | `running`, `stopped` (enabled, API server not reachable) or `disabled`. |
| `kubeconfig_path` | `~/.kube/config`, or the first path in `KUBECONFIG`. |

## Notes

- Destroying the resource disables Kubernetes.
