package provider

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// mountRegexp is SOURCE[:DEST]; OrbStack stores mounts comma-separated.
var mountRegexp = regexp.MustCompile(`^[^,:]+(:[^,:]+)?$`)

// machineSetting is one `orb config set machine.<name>.<key> <value>`.
type machineSetting struct{ key, value string }

// changedSettings returns the settings to change in place, in the order they
// must be applied. Removed attributes are reset to OrbStack's default.
func changedSettings(ctx context.Context, plan, state MachineModel) ([]machineSetting, diag.Diagnostics) {
	var out []machineSetting
	var diags diag.Diagnostics
	add := func(key, value string) { out = append(out, machineSetting{key, value}) }
	// 0 removes a limit or port.
	addInt := func(key string, want, have types.Int64, scale int64) {
		if !want.Equal(have) {
			add(key, strconv.FormatInt(want.ValueInt64()*scale, 10))
		}
	}
	addBool := func(key string, want, have types.Bool) {
		if !want.IsUnknown() && !want.Equal(have) {
			add(key, strconv.FormatBool(want.ValueBool()))
		}
	}

	addInt("cpu", plan.CPUs, state.CPUs, 1)
	addInt("memory_mib", plan.MemoryMiB, state.MemoryMiB, 1)
	addInt("disk_bytes", plan.DiskGiB, state.DiskGiB, 1<<30)
	addInt("http_port", plan.HTTPPort, state.HTTPPort, 1)
	addInt("https_port", plan.HTTPSPort, state.HTTPSPort, 1)
	if !plan.HTTPSRedirect.Equal(state.HTTPSRedirect) {
		v := "default"
		if !plan.HTTPSRedirect.IsNull() {
			v = strconv.FormatBool(plan.HTTPSRedirect.ValueBool())
		}
		add("https_redirect", v)
	}
	if !plan.StaticIP.Equal(state.StaticIP) {
		add("ip4", plan.StaticIP.ValueString())
	}
	addBool("touch_id_sudo", plan.TouchIDSudo, state.TouchIDSudo)

	// Isolation first: OrbStack resets the dependent settings when it changes.
	isolated := plan.Isolated.ValueBool()
	toggled := !plan.Isolated.Equal(state.Isolated)
	addBool("isolated", plan.Isolated, state.Isolated)
	if isolated {
		if toggled || !plan.IsolateNetwork.Equal(state.IsolateNetwork) {
			add("isolate_network", strconv.FormatBool(plan.IsolateNetwork.ValueBool()))
		}
		if toggled || (!plan.ForwardSSHAgent.IsUnknown() && !plan.ForwardSSHAgent.Equal(state.ForwardSSHAgent)) {
			add("forward_ssh_agent", strconv.FormatBool(plan.ForwardSSHAgent.ValueBool()))
		}
	}
	if !plan.Mounts.IsUnknown() && !plan.Mounts.Equal(state.Mounts) {
		var mounts []string
		if !plan.Mounts.IsNull() {
			diags.Append(plan.Mounts.ElementsAs(ctx, &mounts, false)...)
		}
		for i := range mounts {
			m, err := absMount(mounts[i])
			if err != nil {
				diags.AddAttributeError(path.Root("mounts"), "Invalid mount", err.Error())
			}
			mounts[i] = m
		}
		add("mounts", strings.Join(mounts, ","))
	}
	return out, diags
}

// expandPath resolves ~ and relative paths: `orb config set` wants absolute ones.
func expandPath(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return filepath.Abs(p)
}

// absMount makes the source of a SOURCE[:DEST] mount absolute.
func absMount(mount string) (string, error) {
	src, dst, hasDst := strings.Cut(mount, ":")
	abs, err := expandPath(src)
	if err != nil {
		return "", fmt.Errorf("mount %q: %w", mount, err)
	}
	if hasDst {
		return abs + ":" + dst, nil
	}
	return abs, nil
}

// nixosConfigArg makes the path of PATH[#ATTR] absolute and keeps ATTR.
func nixosConfigArg(ref string) string {
	if ref == "" {
		return ""
	}
	p, attr, hasAttr := strings.Cut(ref, "#")
	if abs, err := expandPath(p); err == nil {
		p = abs
	}
	if hasAttr {
		return p + "#" + attr
	}
	return p
}

// ModifyPlan: forward_ssh_agent follows isolated when it is not configured.
func (r *MachineResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var config, plan, state MachineModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.ForwardSSHAgent.IsNull() && !plan.Isolated.Equal(state.Isolated) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("forward_ssh_agent"), types.BoolUnknown())...)
	}
}

// ipv4Validator checks for a plain IPv4 address.
type ipv4Validator struct{}

func (ipv4Validator) Description(context.Context) string { return "must be an IPv4 address" }
func (v ipv4Validator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (ipv4Validator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	a, err := netip.ParseAddr(req.ConfigValue.ValueString())
	if err != nil || !a.Is4() {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid IPv4 address",
			fmt.Sprintf("%q is not an IPv4 address such as 192.168.139.200", req.ConfigValue.ValueString()))
	}
}
