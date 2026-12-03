package provider

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// ClientConfig holds provider runtime configuration.
type ClientConfig struct {
	OrbPath           string
	DefaultUser       string
	DefaultSSHKeyPath string
	CreateTimeout     string
	DeleteTimeout     string
}

func (c *ClientConfig) createTimeout() time.Duration {
	return durationOr(c.CreateTimeout, defaultCreateTimeout)
}

func (c *ClientConfig) deleteTimeout() time.Duration {
	return durationOr(c.DeleteTimeout, defaultDeleteTimeout)
}

func durationOr(s string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return d
	}
	return def
}

// runOrb runs orb with arguments and returns stdout as string.
func runOrb(ctx context.Context, orbPath string, args ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, orbPath, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), stderr.String(), fmt.Errorf("orb %s failed: %w\n%s", strings.Join(args, " "), err, stderr.String())
	}
	return stdout.String(), stderr.String(), nil
}

// runCommand runs any executable and returns stdout and stderr.
func runCommand(ctx context.Context, name string, args ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}
