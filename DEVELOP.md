# Development

## Build

   ```bash
   # Install Go (version from go.mod)
   brew install go

   # Build and store locally
   go build -o ~/dev-plugins/orbstack/terraform-provider-orbstack ./cmd/terraform-provider-orbstack
   
   # Tell Terraform to use the locally built plugin
   cat << EOF > ~/.terraformrc
   provider_installation {
     dev_overrides {
       "robertdebock/orbstack" = "/Users/YOUR_USERNAME/dev-plugins/orbstack"
     }
    direct {}
  }
   ```

## Testing

```bash
# Unit tests (no OrbStack needed; also run in GitHub Actions)
go test ./...

# Acceptance tests: create and destroy real OrbStack machines named pb-tfacc-*.
# Needs OrbStack 2.2+ and terraform in PATH. Takes about 6 minutes.
TF_ACC=1 go test ./internal/provider -run TestAcc -v -timeout 60m

# Global settings tests (orbstack_config, _docker_config, _network_config,
# _machine_config, _k8s_config): change real settings, restart OrbStack (which
# stops all machines and containers) and start Kubernetes. Every setting and
# ~/.kube/config is restored afterwards. Opt in explicitly:
TF_ACC=1 TF_ACC_ORBSTACK_GLOBALS=1 go test ./internal/provider -run TestAccGlobals -v

# Remove machines left behind by an interrupted run
go test ./internal/provider -sweep=local
```

GitHub-hosted runners can't run OrbStack, so run the acceptance tests locally
before every release.

## Releasing

- Tag a new release like `v3.0.0`. The GitHub Actions workflow runs GoReleaser to build and publish artifacts to the Terraform Registry.
