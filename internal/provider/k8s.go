package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// OrbStack's Kubernetes API server listens on this port on the Mac; the
// kubeconfig context it writes is "orbstack".
const (
	k8sAPIAddr = "127.0.0.1:26443"
	k8sContext = "orbstack"
)

// k8sEnabled reports the k8s.enable setting.
func k8sEnabled(ctx context.Context, cfg *ClientConfig) (bool, error) {
	out, err := runOrbRetry(ctx, cfg.OrbPath, "config", "get", "k8s.enable")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "true", nil
}

// k8sAPIUp reports whether the Kubernetes API server accepts connections.
func k8sAPIUp() bool {
	c, err := net.DialTimeout("tcp", k8sAPIAddr, 2*time.Second)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// k8sStatus returns "disabled", "running" or "stopped".
func k8sStatus(enabled bool) string {
	switch {
	case !enabled:
		return "disabled"
	case k8sAPIUp():
		return "running"
	default:
		return "stopped"
	}
}

// waitK8sAPI waits until the API server is up (want true) or down (want false).
func waitK8sAPI(ctx context.Context, want bool, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for k8sAPIUp() != want {
		if time.Now().After(deadline) {
			state := "start"
			if !want {
				state = "stop"
			}
			return fmt.Errorf("Kubernetes did not %s within %s", state, timeout)
		}
		if err := sleepCtx(ctx, 2*time.Second); err != nil {
			return err
		}
	}
	return nil
}

// kubeconfigPath is the kubeconfig OrbStack writes its "orbstack" context to.
func kubeconfigPath() string {
	if v := os.Getenv("KUBECONFIG"); v != "" {
		return filepath.SplitList(v)[0]
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join("~", ".kube", "config")
	}
	return filepath.Join(home, ".kube", "config")
}

// kubectl runs OrbStack's bundled kubectl against the orbstack context.
func kubectl(ctx context.Context, args ...string) (string, error) {
	bin := filepath.Join(orbHome(), "bin", "kubectl")
	if _, err := os.Stat(bin); err != nil {
		bin = "kubectl"
	}
	stdout, stderr, err := runCommand(ctx, bin, append([]string{"--context", k8sContext, "--request-timeout", "10s"}, args...)...)
	if err != nil {
		return "", fmt.Errorf("kubectl %s: %s", strings.Join(args, " "), strings.TrimSpace(stderr))
	}
	return stdout, nil
}

// k8sNodes returns the node names of the running cluster.
func k8sNodes(ctx context.Context) ([]string, error) {
	out, err := kubectl(ctx, "get", "nodes", "-o", "jsonpath={.items[*].metadata.name}")
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

// k8sServerVersion returns the API server's version, e.g. v1.36.5+orb1.
func k8sServerVersion(ctx context.Context) (string, error) {
	out, err := kubectl(ctx, "version", "-o", "json")
	if err != nil {
		return "", err
	}
	var v struct {
		ServerVersion struct {
			GitVersion string `json:"gitVersion"`
		} `json:"serverVersion"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return "", err
	}
	return v.ServerVersion.GitVersion, nil
}
