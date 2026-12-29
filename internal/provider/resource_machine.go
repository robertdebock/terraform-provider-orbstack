package provider

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	defaultCreateTimeout = 20 * time.Minute
	defaultUpdateTimeout = 10 * time.Minute
	defaultDeleteTimeout = 5 * time.Minute

	orbSSHHost = "orb"
	orbSSHPort = 32222
)

// machineNameRegexp mirrors the name check in OrbStack itself.
var machineNameRegexp = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]+$`)

var (
	_ resource.Resource                   = &MachineResource{}
	_ resource.ResourceWithImportState    = &MachineResource{}
	_ resource.ResourceWithConfigure      = &MachineResource{}
	_ resource.ResourceWithValidateConfig = &MachineResource{}
	_ resource.ResourceWithModifyPlan     = &MachineResource{}
)

func NewMachineResource() resource.Resource { return &MachineResource{} }

type MachineResource struct {
	client *ClientConfig
}

type MachineModel struct {
	ID       types.String `tfsdk:"id"`
	Name     types.String `tfsdk:"name"`
	Image    types.String `tfsdk:"image"`
	Distro   types.String `tfsdk:"distro"`
	Version  types.String `tfsdk:"version"`
	Arch     types.String `tfsdk:"arch"`
	Username types.String `tfsdk:"username"`

	CloudInit     types.String `tfsdk:"cloud_init"`
	CloudInitFile types.String `tfsdk:"cloud_init_file"`

	CPUs      types.Int64 `tfsdk:"cpus"`
	MemoryMiB types.Int64 `tfsdk:"memory_mib"`
	DiskGiB   types.Int64 `tfsdk:"disk_gib"`

	Isolated        types.Bool `tfsdk:"isolated"`
	IsolateNetwork  types.Bool `tfsdk:"isolate_network"`
	ForwardSSHAgent types.Bool `tfsdk:"forward_ssh_agent"`
	Mounts          types.List `tfsdk:"mounts"`

	StaticIP      types.String `tfsdk:"static_ip"`
	HTTPPort      types.Int64  `tfsdk:"http_port"`
	HTTPSPort     types.Int64  `tfsdk:"https_port"`
	HTTPSRedirect types.Bool   `tfsdk:"https_redirect"`
	TouchIDSudo   types.Bool   `tfsdk:"touch_id_sudo"`
	NixOSConfig   types.String `tfsdk:"nixos_config"`

	PowerState     types.String `tfsdk:"power_state"`
	DefaultMachine types.Bool   `tfsdk:"default_machine"`

	Status            types.String `tfsdk:"status"`
	IPAddress         types.String `tfsdk:"ip_address"`
	IPv6Address       types.String `tfsdk:"ipv6_address"`
	DNSName           types.String `tfsdk:"dns_name"`
	SSHHost           types.String `tfsdk:"ssh_host"`
	SSHUser           types.String `tfsdk:"ssh_user"`
	SSHPort           types.Int64  `tfsdk:"ssh_port"`
	SSHPrivateKeyFile types.String `tfsdk:"ssh_private_key_file"`
	SSHConfigFile     types.String `tfsdk:"ssh_config_file"`

	// Deprecated.
	ValidateImage types.Bool   `tfsdk:"validate_image"`
	CreatedAt     types.String `tfsdk:"created_at"`

	Timeouts timeouts.Value `tfsdk:"timeouts"`
}

func (r *MachineResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_machine"
}

func (r *MachineResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	useState := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "Manages an OrbStack Linux machine.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "OrbStack machine ID.",
				PlanModifiers: useState,
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "Machine name. Letters, digits, dots and hyphens; must start with a letter or digit. Changing it renames the machine in place.",
				Validators: []validator.String{stringvalidator.RegexMatches(machineNameRegexp,
					"must start with a letter or digit and contain only letters, digits, dots and hyphens (at least 2 characters)")},
			},
			"image": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Default:       stringdefault.StaticString("ubuntu"),
				Description:   "Distribution, optionally with a version: DISTRO[:VERSION], for example `fedora:44`, `debian:bookworm` or `alma`. Defaults to `ubuntu`. Pin a version: OrbStack's default version changes over time. Changing it replaces the machine.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"distro": schema.StringAttribute{
				Computed: true, Description: "Distribution as reported by OrbStack.", PlanModifiers: useState,
			},
			"version": schema.StringAttribute{
				Computed: true, Description: "Distribution version as reported by OrbStack.", PlanModifiers: useState,
			},
			"arch": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "CPU architecture: `arm64` or `amd64` (amd64 runs through Rosetta on Apple silicon). Defaults to the host architecture. Changing it replaces the machine.",
				Validators:  []validator.String{stringvalidator.OneOf("amd64", "arm64")},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplaceIfConfigured(),
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"username": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Name of the default user (passwordless sudo). Defaults to the macOS username. Changing it replaces the machine.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplaceIfConfigured(),
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"cloud_init": schema.StringAttribute{
				Optional:      true,
				Description:   "cloud-init user data (cloud-config YAML or a script). Applied once at creation; `orb create` waits until cloud-init has finished. Conflicts with `cloud_init_file`. Changing it replaces the machine.",
				Validators:    []validator.String{stringvalidator.ConflictsWith(path.MatchRoot("cloud_init_file"))},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"cloud_init_file": schema.StringAttribute{
				Optional:      true,
				Description:   "Path to a cloud-init user data file. Only the path is tracked; use `cloud_init = file(...)` to replace the machine when the content changes. Conflicts with `cloud_init`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"cpus": schema.Int64Attribute{
				Optional:    true,
				Description: "CPU core limit. Unset means unlimited. Changed in place.",
				Validators:  []validator.Int64{int64validator.AtLeast(1)},
			},
			"memory_mib": schema.Int64Attribute{
				Optional:    true,
				Description: "Memory limit in MiB, at least 1024 (OrbStack's minimum). Unset means unlimited. Changed in place.",
				Validators:  []validator.Int64{int64validator.AtLeast(1024)},
			},
			"disk_gib": schema.Int64Attribute{
				Optional:    true,
				Description: "Disk usage limit in GiB. Unset means unlimited. Changed in place.",
				Validators:  []validator.Int64{int64validator.AtLeast(1)},
			},
			"isolated": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Isolate the machine (no file sharing or macOS integration). Changed in place; restarts the machine.",
			},
			"isolate_network": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Block an isolated machine from other machines and host IPs. Requires `isolated = true`. Changed in place; restarts the machine.",
			},
			"forward_ssh_agent": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "Forward the SSH agent into an isolated machine. Can only be set with `isolated = true`; non-isolated machines always forward it. Changed in place; restarts the machine.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"mounts": schema.ListAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Description: "Host directories to mount into an isolated machine, as `SOURCE[:DEST]`. Requires `isolated = true`. Changed in place; restarts the machine.",
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1),
					listvalidator.ValueStringsAre(stringvalidator.RegexMatches(mountRegexp, "must be SOURCE[:DEST] without commas")),
				},
			},
			"static_ip": schema.StringAttribute{
				Optional:    true,
				Description: "Static IPv4 address in the machine subnet (the second half of `network.subnet4`). Unset means assigned by OrbStack. Changed in place; restarts the machine. Requires OrbStack 2.3.0 or later.",
				Validators:  []validator.String{ipv4Validator{}},
			},
			"http_port": schema.Int64Attribute{
				Optional:    true,
				Description: "Port that `http://<name>.orb.local` connects to. Unset means OrbStack detects it. Changed in place.",
				Validators:  []validator.Int64{int64validator.Between(1, 65535)},
			},
			"https_port": schema.Int64Attribute{
				Optional:    true,
				Description: "Port that `https://<name>.orb.local` connects to. Unset means OrbStack detects it. Changed in place.",
				Validators:  []validator.Int64{int64validator.Between(1, 65535)},
			},
			"https_redirect": schema.BoolAttribute{
				Optional:    true,
				Description: "Redirect HTTP to HTTPS on the machine's `.orb.local` domain. Unset follows the global `network.https_redirect` setting. Changed in place.",
			},
			"touch_id_sudo": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Confirm sudo with Touch ID (or the Mac password) instead of passwordless sudo. Needs a distribution whose sudo supports PAM (not Alpine). Changed in place. Requires OrbStack 2.3.0 or later.",
			},
			"nixos_config": schema.StringAttribute{
				Optional:      true,
				Description:   "NixOS only: `PATH[#ATTR]` of a `configuration.nix`, `flake.nix` or flake directory to provision the machine from. Only the path is tracked. Changing it replaces the machine. Requires OrbStack 2.3.0 or later.",
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"power_state": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "Desired power state: `running`, `paused` (frozen in memory, OrbStack 2.3.0 or later) or `stopped`. Defaults to `running` at creation; when unset, later changes made outside Terraform are only reported.",
				Validators:    []validator.String{stringvalidator.OneOf("running", "paused", "stopped")},
				PlanModifiers: useState,
			},
			"default_machine": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
				Description:   "Make this OrbStack's default machine. `false` or unset leaves the default alone: OrbStack cannot unset it, and makes the first machine the default by itself.",
			},
			"status": schema.StringAttribute{
				Computed: true, Description: "Current state reported by OrbStack (`running`, `paused`, `stopped`, `provisioning`).",
			},
			"ip_address": schema.StringAttribute{
				Computed: true, Description: "IPv4 address. Empty while the machine is stopped.",
			},
			"ipv6_address": schema.StringAttribute{
				Computed: true, Description: "IPv6 address. Empty while the machine is stopped.",
			},
			"dns_name": schema.StringAttribute{
				Computed: true, Description: "DNS name, `<name>.orb.local`, resolvable from macOS and from other machines.",
			},
			"ssh_host": schema.StringAttribute{
				Computed: true, Description: "SSH host alias `orb`, defined in `ssh_config_file` (OrbStack includes it in `~/.ssh/config`). Machines don't run sshd; OrbStack proxies SSH.",
				PlanModifiers: useState,
			},
			"ssh_user": schema.StringAttribute{
				Computed: true, Description: "SSH user for the `orb` host: `<username>@<name>`. Connect with `ssh <ssh_user>@<ssh_host>`.",
			},
			"ssh_port": schema.Int64Attribute{
				Computed: true, Description: "Port of OrbStack's SSH server on 127.0.0.1 (32222).",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"ssh_private_key_file": schema.StringAttribute{
				Computed: true, Description: "Private key accepted by OrbStack's SSH server (`~/.orbstack/ssh/id_ed25519`).",
				PlanModifiers: useState,
			},
			"ssh_config_file": schema.StringAttribute{
				Computed: true, Description: "OrbStack's SSH client config (`~/.orbstack/ssh/config`), usable with `ssh -F`.",
				PlanModifiers: useState,
			},
			"validate_image": schema.BoolAttribute{
				Optional:           true,
				Description:        "Deprecated: ignored. OrbStack validates the image itself when creating the machine.",
				DeprecationMessage: "validate_image is ignored and will be removed in a future major version; OrbStack validates the image itself.",
			},
			"created_at": schema.StringAttribute{
				Computed:           true,
				Description:        "Deprecated: always null; OrbStack does not report a creation time.",
				DeprecationMessage: "created_at is always null and will be removed in a future major version.",
			},
			"timeouts": timeouts.Attributes(ctx, timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

func (r *MachineResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	cfg, ok := req.ProviderData.(*ClientConfig)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("expected *ClientConfig, got %T", req.ProviderData))
		return
	}
	r.client = cfg
}

func (r *MachineResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg MachineModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if image := knownString(cfg.Image); !cfg.NixOSConfig.IsNull() && !cfg.Image.IsUnknown() &&
		image != "nixos" && !strings.HasPrefix(image, "nixos:") {
		resp.Diagnostics.AddAttributeError(path.Root("nixos_config"), "nixos_config requires a NixOS image", `Set image = "nixos" or "nixos:VERSION".`)
	}
	if cfg.Isolated.IsUnknown() {
		return
	}
	isolated := cfg.Isolated.ValueBool()
	if isolated {
		return
	}
	if !cfg.IsolateNetwork.IsNull() && !cfg.IsolateNetwork.IsUnknown() && cfg.IsolateNetwork.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("isolate_network"), "isolate_network requires isolated", "Set isolated = true to use isolate_network.")
	}
	if !cfg.ForwardSSHAgent.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("forward_ssh_agent"), "forward_ssh_agent requires isolated",
			"Non-isolated machines always forward the SSH agent; set isolated = true to configure forward_ssh_agent.")
	}
	if !cfg.Mounts.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("mounts"), "mounts requires isolated",
			"Non-isolated machines share the whole macOS file system; set isolated = true to use selective mounts.")
	}
}

func (r *MachineResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan MachineModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.configured(&resp.Diagnostics) {
		return
	}
	timeout, d := plan.Timeouts.Create(ctx, r.client.createTimeout())
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	name := plan.Name.ValueString()
	ca := createArgs{
		Name:            name,
		Image:           plan.Image.ValueString(),
		Arch:            knownString(plan.Arch),
		Username:        knownString(plan.Username),
		CPUs:            plan.CPUs.ValueInt64(),
		MemoryMiB:       plan.MemoryMiB.ValueInt64(),
		DiskGiB:         plan.DiskGiB.ValueInt64(),
		Isolated:        plan.Isolated.ValueBool(),
		IsolateNetwork:  plan.IsolateNetwork.ValueBool(),
		ForwardSSHAgent: plan.Isolated.ValueBool() && plan.ForwardSSHAgent.ValueBool(),
		StaticIP:        knownString(plan.StaticIP),
		TouchIDSudo:     plan.TouchIDSudo.ValueBool(),
		NixOSConfig:     nixosConfigArg(knownString(plan.NixOSConfig)),
	}
	if !plan.Mounts.IsNull() && !plan.Mounts.IsUnknown() {
		resp.Diagnostics.Append(plan.Mounts.ElementsAs(ctx, &ca.Mounts, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
		for i, m := range ca.Mounts {
			abs, err := absMount(m)
			if err != nil {
				resp.Diagnostics.AddAttributeError(path.Root("mounts"), "Invalid mount", err.Error())
				return
			}
			ca.Mounts[i] = abs
		}
	}

	userData, cleanup, err := userDataFile(plan)
	if err != nil {
		resp.Diagnostics.AddError("Invalid cloud-init configuration", err.Error())
		return
	}
	defer cleanup()
	ca.UserDataFile = userData

	if _, err := runOrbOnce(ctx, r.client.OrbPath, ca.args()...); err != nil {
		var oe *orbError
		if errors.As(err, &oe) && strings.Contains(oe.Stderr, "already exists") {
			resp.Diagnostics.AddError("Machine already exists",
				fmt.Sprintf("An OrbStack machine named %q already exists and is not managed by this resource. Import it with `terraform import`, or choose another name.\n\n%s", name, err))
			return
		}
		// The machine may exist although orb reported an error (transient RPC
		// failure, cloud-init failure, timeout). Keep it in state so Terraform
		// marks it tainted and destroys it, instead of leaving an orphan.
		info, infoErr := machineInfo(context.WithoutCancel(ctx), r.client, name)
		switch {
		case infoErr != nil:
			resp.Diagnostics.AddError("Machine creation failed", err.Error())
			return
		case !isTransient(err):
			r.applyInfo(ctx, &plan, info)
			resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
			resp.Diagnostics.AddError("Machine creation failed",
				fmt.Sprintf("orb create failed, but machine %q exists; it is saved as tainted and will be replaced on the next apply.\n\n%s", name, err))
			return
		}
		// Transient RPC error and the machine exists: carry on waiting for it.
	}

	info, err := r.waitFor(ctx, name, "running")
	if err != nil {
		if info != nil {
			r.applyInfo(ctx, &plan, info)
			resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		}
		resp.Diagnostics.AddError("Machine did not become ready", err.Error())
		return
	}

	// `orb create` has no flags for these.
	var after []machineSetting
	if !plan.HTTPPort.IsNull() {
		after = append(after, machineSetting{"http_port", strconv.FormatInt(plan.HTTPPort.ValueInt64(), 10)})
	}
	if !plan.HTTPSPort.IsNull() {
		after = append(after, machineSetting{"https_port", strconv.FormatInt(plan.HTTPSPort.ValueInt64(), 10)})
	}
	if !plan.HTTPSRedirect.IsNull() {
		after = append(after, machineSetting{"https_redirect", strconv.FormatBool(plan.HTTPSRedirect.ValueBool())})
	}
	if len(after) > 0 {
		for _, s := range after {
			if _, err := setMachineConfig(ctx, r.client, name, s.key, s.value); err != nil {
				r.saveAndFail(ctx, resp, &plan, info, "Failed to configure machine after creation", err)
				return
			}
		}
		updated, err := machineInfo(ctx, r.client, name)
		if err != nil {
			r.saveAndFail(ctx, resp, &plan, info, "Failed to read machine", err)
			return
		}
		info = updated
	}

	if want := knownString(plan.PowerState); want == "stopped" || want == "paused" {
		updated, err := r.setPower(ctx, name, want)
		if err != nil {
			if updated == nil {
				updated = info // keep the machine in state
			}
			r.saveAndFail(ctx, resp, &plan, updated, "Failed to change power state after creation", err)
			return
		}
		info = updated
	}

	if plan.DefaultMachine.ValueBool() {
		if _, err := runOrbRetry(ctx, r.client.OrbPath, "default", name); err != nil {
			r.saveAndFail(ctx, resp, &plan, info, "Failed to set default machine", err)
			return
		}
	}

	r.applyInfo(ctx, &plan, info)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *MachineResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state MachineModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !r.configured(&resp.Diagnostics) {
		return
	}

	info, err := machineInfo(ctx, r.client, machineRef(state))
	if isNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to read machine", err.Error())
		return
	}
	r.applyInfo(ctx, &state, info)

	// default_machine is only tracked when it was requested: OrbStack picks a
	// default by itself and cannot unset it.
	if state.DefaultMachine.ValueBool() {
		def, err := defaultMachine(ctx, r.client)
		if err != nil {
			resp.Diagnostics.AddError("Failed to read default machine", err.Error())
			return
		}
		state.DefaultMachine = types.BoolValue(def == info.Record.Name)
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *MachineResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state MachineModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !r.configured(&resp.Diagnostics) {
		return
	}
	timeout, d := plan.Timeouts.Update(ctx, defaultUpdateTimeout)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	name := plan.Name.ValueString()
	if oldName := state.Name.ValueString(); oldName != name {
		if _, err := runOrbOnce(ctx, r.client.OrbPath, "rename", machineRef(state), name); err != nil {
			resp.Diagnostics.AddError("Failed to rename machine", err.Error())
			return
		}
	}

	settings, diags := changedSettings(ctx, plan, state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	needsRestart := false
	for _, st := range settings {
		restart, err := setMachineConfig(ctx, r.client, name, st.key, st.value)
		if err != nil {
			resp.Diagnostics.AddError("Failed to change machine setting", err.Error())
			return
		}
		needsRestart = needsRestart || restart
	}

	info, err := machineInfo(ctx, r.client, name)
	if err != nil {
		resp.Diagnostics.AddError("Failed to read machine", err.Error())
		return
	}
	want := knownString(plan.PowerState)
	if want == "" {
		want = powerState(info.Record.State)
	}
	if needsRestart && powerState(info.Record.State) != "stopped" {
		// Settings such as isolation only apply when the machine starts.
		if _, err := runOrbRetry(ctx, r.client.OrbPath, "restart", name); err != nil {
			resp.Diagnostics.AddError("Failed to restart machine", err.Error())
			return
		}
		if info, err = r.waitFor(ctx, name, "running"); err != nil {
			resp.Diagnostics.AddError("Machine did not become ready", err.Error())
			return
		}
	}
	if powerState(info.Record.State) != want {
		if info, err = r.setPower(ctx, name, want); err != nil {
			resp.Diagnostics.AddError("Failed to change power state", err.Error())
			return
		}
	} else if info.Record.State == "running" && info.IP4 == "" {
		// e.g. just renamed: wait for the network to be back.
		if info, err = r.waitFor(ctx, name, "running"); err != nil {
			resp.Diagnostics.AddError("Machine did not become ready", err.Error())
			return
		}
	}

	if plan.DefaultMachine.ValueBool() {
		def, err := defaultMachine(ctx, r.client)
		if err == nil && def != name {
			_, err = runOrbRetry(ctx, r.client.OrbPath, "default", name)
		}
		if err != nil {
			resp.Diagnostics.AddError("Failed to set default machine", err.Error())
			return
		}
	}

	r.applyInfo(ctx, &plan, info)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *MachineResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state MachineModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !r.configured(&resp.Diagnostics) {
		return
	}
	timeout, d := state.Timeouts.Delete(ctx, r.client.deleteTimeout())
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ref := machineRef(state)
	if _, err := runOrbRetry(ctx, r.client.OrbPath, "delete", "--force", ref); err != nil && !isNotFound(err) {
		resp.Diagnostics.AddError("Failed to delete machine", err.Error())
		return
	}
	// Make sure it is really gone before Terraform reports success.
	for {
		_, err := machineInfo(ctx, r.client, ref)
		if isNotFound(err) {
			return
		}
		if sleepErr := sleepCtx(ctx, time.Second); sleepErr != nil {
			resp.Diagnostics.AddError("Machine still exists after delete", fmt.Sprintf("machine %q: %v", ref, sleepErr))
			return
		}
	}
}

// ImportState accepts a machine name or OrbStack machine ID.
func (r *MachineResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
}

// --- helpers ---

func (r *MachineResource) configured(diags *diag.Diagnostics) bool {
	if r.client == nil {
		diags.AddError("Provider not configured", "The orbstack provider was not configured.")
		return false
	}
	return true
}

// saveAndFail stores the machine in state (so it is not orphaned) and reports an error.
func (r *MachineResource) saveAndFail(ctx context.Context, resp *resource.CreateResponse, plan *MachineModel, info *orbInfo, summary string, err error) {
	if info != nil {
		r.applyInfo(ctx, plan, info)
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
	resp.Diagnostics.AddError(summary, err.Error())
}

// setPower starts or stops a machine and waits for the new state.
func (r *MachineResource) setPower(ctx context.Context, name, want string) (*orbInfo, error) {
	fail := func(err error) (*orbInfo, error) {
		info, _ := machineInfo(context.WithoutCancel(ctx), r.client, name)
		return info, err
	}
	cmd := "start"
	switch want {
	case "stopped":
		cmd = "stop"
	case "paused":
		// Only a running machine can be paused.
		info, err := machineInfo(ctx, r.client, name)
		if err != nil {
			return nil, err
		}
		if info.Record.State == "stopped" {
			if info, err = r.setPower(ctx, name, "running"); err != nil {
				return info, err
			}
		}
		cmd = "pause"
	}
	if _, err := runOrbRetry(ctx, r.client.OrbPath, cmd, name); err != nil {
		return fail(err)
	}
	return r.waitFor(ctx, name, want)
}

// waitFor polls until the machine is in the wanted state; "running" also
// requires an IPv4 address. Transient and not-found errors while polling are
// ignored until the deadline; other errors end the wait at once. It returns
// the last info seen.
func (r *MachineResource) waitFor(ctx context.Context, name, want string) (*orbInfo, error) {
	var last *orbInfo
	var lastErr error
	for {
		info, err := machineInfo(ctx, r.client, name)
		switch {
		case err == nil:
			last, lastErr = info, nil
			// A static address may take a moment to replace the old one.
			static := info.Record.Config.StaticIP4
			if info.Record.State == want && (want != "running" || info.IP4 != "" && (static == "" || info.IP4 == static)) {
				return info, nil
			}
		case isTransient(err) || isNotFound(err) || ctx.Err() != nil:
			// Keep polling: the machine may not be registered yet.
			lastErr = err
		default:
			// Anything else (e.g. unparsable output) won't fix itself.
			if last == nil {
				last, _ = machineInfo(context.WithoutCancel(ctx), r.client, name)
			}
			return last, err
		}
		if sleepErr := sleepCtx(ctx, time.Second); sleepErr != nil {
			msg := fmt.Sprintf("timed out waiting for machine %q to be %s", name, want)
			if last != nil {
				msg += fmt.Sprintf(" (state %q, ipv4 %q)", last.Record.State, last.IP4)
			}
			if lastErr != nil {
				msg += fmt.Sprintf(": %v", lastErr)
			}
			if last == nil {
				// Return what is there, if anything, so the caller can keep it in state.
				last, _ = machineInfo(context.WithoutCancel(ctx), r.client, name)
			}
			return last, errors.New(msg)
		}
	}
}

// applyInfo copies everything OrbStack reports into the model. Configured
// inputs that OrbStack echoes in another form (image, mounts, cloud-init) are
// left as they are.
func (r *MachineResource) applyInfo(_ context.Context, m *MachineModel, info *orbInfo) {
	rec := info.Record
	m.ID = types.StringValue(rec.ID)
	m.Name = types.StringValue(rec.Name)
	if m.Image.IsNull() || m.Image.IsUnknown() {
		m.Image = types.StringValue(rec.Image.Distro + ":" + rec.Image.Version)
	}
	m.Distro = types.StringValue(rec.Image.Distro)
	if m.DefaultMachine.IsUnknown() {
		// Not configured and not tracked yet: see Read.
		m.DefaultMachine = types.BoolNull()
	}
	m.Version = types.StringValue(rec.Image.Version)
	m.Arch = types.StringValue(rec.Image.Arch)
	m.Username = types.StringValue(rec.Config.DefaultUsername)

	m.CPUs = optionalInt(rec.Config.CPULimit, 1)
	m.MemoryMiB = optionalInt(rec.Config.MemoryLimitMiB, 1)
	m.DiskGiB = optionalInt(rec.Config.DiskLimitBytes, 1<<30)

	m.Isolated = types.BoolValue(rec.Config.Isolated)
	m.IsolateNetwork = types.BoolValue(rec.Config.IsolateNetwork)
	m.ForwardSSHAgent = types.BoolValue(rec.Config.ForwardSSHAgent)
	if m.Mounts.IsUnknown() {
		m.Mounts = types.ListNull(types.StringType)
	}

	m.StaticIP = types.StringNull()
	if rec.Config.StaticIP4 != "" {
		m.StaticIP = types.StringValue(rec.Config.StaticIP4)
	}
	m.HTTPPort = optionalInt(rec.Config.HTTPPort, 1)
	m.HTTPSPort = optionalInt(rec.Config.HTTPSPort, 1)
	m.HTTPSRedirect = types.BoolPointerValue(rec.Config.HTTPSRedirect)
	m.TouchIDSudo = types.BoolValue(rec.Config.TouchIDSudo)

	m.Status = types.StringValue(rec.State)
	m.PowerState = types.StringValue(powerState(rec.State))
	m.IPAddress = types.StringValue(info.IP4)
	m.IPv6Address = types.StringValue(info.IP6)
	m.DNSName = types.StringValue(rec.Name + ".orb.local")

	home := orbHome()
	m.SSHHost = types.StringValue(orbSSHHost)
	m.SSHUser = types.StringValue(rec.Config.DefaultUsername + "@" + rec.Name)
	m.SSHPort = types.Int64Value(orbSSHPort)
	m.SSHPrivateKeyFile = types.StringValue(filepath.Join(home, "ssh", "id_ed25519"))
	m.SSHConfigFile = types.StringValue(filepath.Join(home, "ssh", "config"))

	m.CreatedAt = types.StringNull()
}

// machineRef returns the identifier to pass to orb: the OrbStack ID when
// known (it survives renames), otherwise the name. Older provider versions
// stored the name as ID, which orb accepts as well.
func machineRef(m MachineModel) string {
	if id := knownString(m.ID); id != "" {
		return id
	}
	return m.Name.ValueString()
}

func powerState(orbState string) string {
	switch orbState {
	case "stopped", "paused":
		return orbState
	}
	return "running"
}

func optionalInt(v *int64, scale int64) types.Int64 {
	if v == nil || *v == 0 {
		return types.Int64Null()
	}
	return types.Int64Value(*v / scale)
}

func knownString(v types.String) string {
	if v.IsNull() || v.IsUnknown() {
		return ""
	}
	return strings.TrimSpace(v.ValueString())
}

// userDataFile returns the path of the cloud-init file to pass to orb, writing
// inline content to a temporary file. The returned cleanup removes it.
func userDataFile(m MachineModel) (string, func(), error) {
	noop := func() {}
	if f := knownString(m.CloudInitFile); f != "" {
		abs, err := filepath.Abs(f)
		if err != nil {
			return "", noop, fmt.Errorf("cloud_init_file %q: %w", f, err)
		}
		if _, err := os.Stat(abs); err != nil {
			return "", noop, fmt.Errorf("cloud_init_file: %w", err)
		}
		return abs, noop, nil
	}
	content := m.CloudInit.ValueString()
	if m.CloudInit.IsNull() || m.CloudInit.IsUnknown() || strings.TrimSpace(content) == "" {
		return "", noop, nil
	}
	tmp, err := os.CreateTemp("", "orbstack-cloud-init-*.yaml")
	if err != nil {
		return "", noop, err
	}
	cleanup := func() { _ = os.Remove(tmp.Name()) }
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", noop, err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", noop, err
	}
	return tmp.Name(), cleanup, nil
}
