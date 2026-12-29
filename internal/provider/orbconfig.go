package provider

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// readOrbConfig returns all global settings from `orb config show`
// ("key: value" per line).
func readOrbConfig(ctx context.Context, cfg *ClientConfig) (map[string]string, error) {
	out, err := runOrbRetry(ctx, cfg.OrbPath, "config", "show")
	if err != nil {
		return nil, err
	}
	return parseOrbConfig(out), nil
}

func parseOrbConfig(out string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(k) == "" {
			continue
		}
		m[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return m
}

// applyOrbConfig sets each key whose current value differs from the wanted
// one. Unchanged keys are not touched, so a no-op apply never disturbs
// OrbStack. It reports the changed keys and whether OrbStack asked for a
// restart for any of them (`orb config set` prints "Restart OrbStack ... to
// apply changes." on stderr for settings that only apply at startup).
func applyOrbConfig(ctx context.Context, cfg *ClientConfig, want map[string]string) (changed []string, needsRestart bool, err error) {
	configMu.Lock()
	defer configMu.Unlock()
	current, err := readOrbConfig(ctx, cfg)
	if err != nil {
		return nil, false, err
	}
	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if cur, ok := current[k]; ok && cur == want[k] {
			continue
		}
		args := []string{"config", "set", k, want[k]}
		_, stderr, err := runOrb(ctx, cfg.OrbPath, args...)
		if err != nil {
			return changed, needsRestart, &orbError{Args: args, Stderr: stderr, Err: err}
		}
		changed = append(changed, k)
		if restartRequested(stderr) {
			needsRestart = true
		}
		if current, err = readOrbConfig(ctx, cfg); err != nil {
			return changed, needsRestart, err
		}
	}
	return changed, needsRestart, nil
}

func restartRequested(stderr string) bool {
	return strings.Contains(stderr, "Restart OrbStack")
}

// orbStatus returns "running" or "stopped" for OrbStack itself.
func orbStatus(ctx context.Context, cfg *ClientConfig) string {
	out, _, err := runOrb(ctx, cfg.OrbPath, "status")
	if err == nil && strings.EqualFold(strings.TrimSpace(out), "running") {
		return "running"
	}
	return "stopped"
}

// restartOrbStack stops and starts OrbStack so settings that only apply at
// startup take effect. `orb start` without arguments starts OrbStack and the
// machines that were running before.
func restartOrbStack(ctx context.Context, cfg *ClientConfig) error {
	if orbStatus(ctx, cfg) != "running" {
		return nil // takes effect at the next start
	}
	if _, err := runOrbOnce(ctx, cfg.OrbPath, "stop"); err != nil {
		return err
	}
	if _, err := runOrbOnce(ctx, cfg.OrbPath, "start"); err != nil {
		return err
	}
	deadline := time.Now().Add(2 * time.Minute)
	for orbStatus(ctx, cfg) != "running" {
		if time.Now().After(deadline) {
			return fmt.Errorf("OrbStack did not report running within 2 minutes after a restart")
		}
		if err := sleepCtx(ctx, time.Second); err != nil {
			return err
		}
	}
	return nil
}

// Helpers mapping optional Terraform values to orb config values. Null or
// unknown values are not managed: they are read back from OrbStack.

func wantBool(m map[string]string, key string, v types.Bool) {
	if !v.IsNull() && !v.IsUnknown() {
		m[key] = strconv.FormatBool(v.ValueBool())
	}
}

func wantInt(m map[string]string, key string, v types.Int64) {
	if !v.IsNull() && !v.IsUnknown() {
		m[key] = strconv.FormatInt(v.ValueInt64(), 10)
	}
}

func wantString(m map[string]string, key string, v types.String) {
	if !v.IsNull() && !v.IsUnknown() {
		m[key] = v.ValueString()
	}
}

func readBool(m map[string]string, key string) types.Bool {
	v, ok := m[key]
	if !ok {
		return types.BoolNull()
	}
	return types.BoolValue(v == "true")
}

func readInt(m map[string]string, key string) types.Int64 {
	v, err := strconv.ParseInt(m[key], 10, 64)
	if err != nil {
		return types.Int64Null()
	}
	return types.Int64Value(v)
}

func readString(m map[string]string, key string) types.String {
	v, ok := m[key]
	if !ok {
		return types.StringNull()
	}
	return types.StringValue(v)
}
