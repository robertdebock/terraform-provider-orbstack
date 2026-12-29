package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// configMu serialises `orb config set` calls: they rewrite one shared
// configuration file, and Terraform runs resource operations in parallel.
var configMu sync.Mutex

// errMachineNotFound is returned when OrbStack reports that a machine does not exist.
var errMachineNotFound = errors.New("machine not found")

// orbError is a failed orb invocation.
type orbError struct {
	Args   []string
	Stderr string
	Err    error
}

func (e *orbError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" {
		msg = e.Err.Error()
	}
	msg = fmt.Sprintf("orb %s: %s", strings.Join(e.Args, " "), msg)
	// Proxy URLs can hold credentials: keep them out of diagnostics.
	if len(e.Args) == 4 && e.Args[2] == "network_proxy" && e.Args[3] != "" {
		msg = strings.ReplaceAll(msg, e.Args[3], "(redacted)")
	}
	return msg
}

func (e *orbError) Unwrap() error { return e.Err }

// isNotFound reports whether an orb error means "this machine does not exist".
// OrbStack prints JSON-RPC style errors such as
// "[-32098] machine not found: 'name'".
func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errMachineNotFound) {
		return true
	}
	var oe *orbError
	if errors.As(err, &oe) {
		return strings.Contains(oe.Stderr, "machine not found")
	}
	return false
}

// isTransient reports whether an orb error is a transient RPC failure that is
// safe to retry for idempotent commands (e.g. `[-32603] Post "http://sconrpc": EOF`).
func isTransient(err error) bool {
	var oe *orbError
	if !errors.As(err, &oe) {
		return false
	}
	s := oe.Stderr
	return strings.Contains(s, "[-32603]") || strings.Contains(s, "connection refused") || strings.Contains(s, ": EOF")
}

// runOrbRetry runs an idempotent orb command, retrying transient RPC failures.
func runOrbRetry(ctx context.Context, orbPath string, args ...string) (string, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		stdout, stderr, err := runOrb(ctx, orbPath, args...)
		if err == nil {
			return stdout, nil
		}
		lastErr = &orbError{Args: args, Stderr: stderr, Err: err}
		if !isTransient(lastErr) {
			return stdout, lastErr
		}
		if err := sleepCtx(ctx, time.Duration(attempt+1)*time.Second); err != nil {
			return "", lastErr
		}
	}
	return "", lastErr
}

// runOrbOnce runs a non-idempotent orb command (create, rename) without retries.
func runOrbOnce(ctx context.Context, orbPath string, args ...string) (string, error) {
	stdout, stderr, err := runOrb(ctx, orbPath, args...)
	if err != nil {
		return stdout, &orbError{Args: args, Stderr: stderr, Err: err}
	}
	return stdout, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// orbImage is the "image" object in orb's JSON output.
type orbImage struct {
	Distro  string `json:"distro"`
	Version string `json:"version"`
	Arch    string `json:"arch"`
	Variant string `json:"variant"`
}

// orbMachineConfig is the "config" object in orb's JSON output. Limit fields
// are omitted by OrbStack when unlimited.
type orbMachineConfig struct {
	Isolated        bool       `json:"isolated"`
	ForwardSSHAgent bool       `json:"forward_ssh_agent"`
	IsolateNetwork  bool       `json:"isolate_network"`
	DefaultUsername string     `json:"default_username"`
	MemoryLimitMiB  *int64     `json:"memory_limit_mib"`
	CPULimit        *int64     `json:"cpu_limit"`
	DiskLimitBytes  *int64     `json:"disk_limit_bytes"`
	Mounts          []orbMount `json:"mounts"`
	StaticIP4       string     `json:"static_ip4"`
	HTTPPort        *int64     `json:"http_port"`
	HTTPSPort       *int64     `json:"https_port"`
	HTTPSRedirect   *bool      `json:"https_redirect"` // omitted for "default"
	TouchIDSudo     bool       `json:"touch_id_sudo"`
}

// orbMount is a selective host mount of an isolated machine.
type orbMount struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
}

// orbRecord is one machine as printed by `orb list -f json`.
type orbRecord struct {
	ID     string           `json:"id"`
	Name   string           `json:"name"`
	Image  orbImage         `json:"image"`
	Config orbMachineConfig `json:"config"`
	State  string           `json:"state"`
}

// orbInfo is the output of `orb info -f json NAME`. ip4/ip6 are absent while
// the machine is stopped or still starting.
type orbInfo struct {
	Record   orbRecord `json:"record"`
	DiskSize int64     `json:"disk_size"`
	IP4      string    `json:"ip4"`
	IP6      string    `json:"ip6"`
}

func parseInfo(out string) (*orbInfo, error) {
	var info orbInfo
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		return nil, fmt.Errorf("parse orb info JSON: %w", err)
	}
	if info.Record.ID == "" && info.Record.Name == "" {
		return nil, fmt.Errorf("parse orb info JSON: no machine record in %q", out)
	}
	return &info, nil
}

// machineInfo returns the machine identified by name or ID, or an error
// satisfying isNotFound when it does not exist.
func machineInfo(ctx context.Context, cfg *ClientConfig, nameOrID string) (*orbInfo, error) {
	out, err := runOrbRetry(ctx, cfg.OrbPath, "info", "-f", "json", nameOrID)
	if err != nil {
		return nil, err
	}
	return parseInfo(out)
}

// defaultMachine returns the name of OrbStack's default machine, or "" if
// there is none.
func defaultMachine(ctx context.Context, cfg *ClientConfig) (string, error) {
	out, err := runOrbRetry(ctx, cfg.OrbPath, "default")
	if err != nil {
		var oe *orbError
		if errors.As(err, &oe) && strings.Contains(oe.Stderr, "no machines found") {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// setMachineConfig sets machine.<name>.<key> = value. It reports whether the
// change only applies after the machine is restarted.
func setMachineConfig(ctx context.Context, cfg *ClientConfig, name, key, value string) (bool, error) {
	configMu.Lock()
	defer configMu.Unlock()
	args := []string{"config", "set", fmt.Sprintf("machine.%s.%s", name, key), value}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		_, stderr, err := runOrb(ctx, cfg.OrbPath, args...)
		if err == nil {
			return machineRestartRequested(stderr), nil
		}
		lastErr = &orbError{Args: args, Stderr: stderr, Err: err}
		if !isTransient(lastErr) || sleepCtx(ctx, time.Duration(attempt+1)*time.Second) != nil {
			break
		}
	}
	return false, lastErr
}

// machineRestartRequested recognises `orb config set`'s hint for machine
// settings that only apply when the machine starts.
func machineRestartRequested(stderr string) bool {
	return strings.Contains(stderr, "Restart the machine")
}

// createArgs holds the inputs for `orb create`.
type createArgs struct {
	Name            string
	Image           string
	Arch            string
	Username        string
	UserDataFile    string
	CPUs            int64
	MemoryMiB       int64
	DiskGiB         int64
	Isolated        bool
	IsolateNetwork  bool
	ForwardSSHAgent bool
	Mounts          []string
	StaticIP        string
	TouchIDSudo     bool
	NixOSConfig     string
}

// args returns the orb command line for creating the machine.
func (c createArgs) args() []string {
	a := []string{"create"}
	if c.Arch != "" {
		a = append(a, "--arch", c.Arch)
	}
	if c.Username != "" {
		a = append(a, "--user", c.Username)
	}
	if c.UserDataFile != "" {
		a = append(a, "--user-data", c.UserDataFile)
	}
	if c.CPUs > 0 {
		a = append(a, "--cpus", fmt.Sprintf("%d", c.CPUs))
	}
	if c.MemoryMiB > 0 {
		a = append(a, "--memory", fmt.Sprintf("%d", c.MemoryMiB))
	}
	if c.DiskGiB > 0 {
		a = append(a, "--disk", fmt.Sprintf("%d", c.DiskGiB))
	}
	if c.Isolated {
		a = append(a, "--isolated")
	}
	if c.IsolateNetwork {
		a = append(a, "--isolate-network")
	}
	if c.ForwardSSHAgent {
		a = append(a, "--forward-ssh-agent")
	}
	for _, m := range c.Mounts {
		a = append(a, "--mount", m)
	}
	if c.StaticIP != "" {
		a = append(a, "--ip", c.StaticIP)
	}
	if c.TouchIDSudo {
		a = append(a, "--touch-id-sudo")
	}
	if c.NixOSConfig != "" {
		a = append(a, "--config", c.NixOSConfig)
	}
	return append(a, c.Image, c.Name)
}

// orbHome returns ~/.orbstack.
func orbHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join("~", ".orbstack")
	}
	return filepath.Join(home, ".orbstack")
}
