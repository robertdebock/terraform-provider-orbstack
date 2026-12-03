# Data Source: orbstack_k8s_status

Reads the state of OrbStack's Kubernetes cluster.

## Example Usage

```hcl
data "orbstack_k8s_status" "cluster" {}

output "k8s" {
  value = "${data.orbstack_k8s_status.cluster.status} ${data.orbstack_k8s_status.cluster.version}"
}
```

## Attributes Reference

| Name | Description |
|------|-------------|
| `enabled` | Whether Kubernetes is enabled (`k8s.enable`). |
| `expose_services` | Whether services are exposed to the LAN. |
| `status` | `running`, `stopped` or `disabled`. |
| `kubeconfig_path` | Kubeconfig that holds the `orbstack` context. |
| `context` | Kubeconfig context name, `orbstack`. |
| `nodes` | Node names; empty unless running. |
| `version` | Kubernetes server version, e.g. `v1.36.5+orb1`; empty unless running. |

`nodes` and `version` come from OrbStack's bundled `kubectl`
(`~/.orbstack/bin/kubectl`).
