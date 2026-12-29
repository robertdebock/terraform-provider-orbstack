package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &OrbStackConfigResource{}
var _ resource.ResourceWithConfigure = &OrbStackConfigResource{}

func NewOrbStackConfigResource() resource.Resource { return &OrbStackConfigResource{} }

// OrbStackConfigResource manages global OrbStack application configuration.
type OrbStackConfigResource struct {
	client *ClientConfig
}

type OrbStackConfigModel struct {
	ID                   types.String `tfsdk:"id"`
	CPU                  types.Int64  `tfsdk:"cpu"`
	MemoryMib            types.Int64  `tfsdk:"memory_mib"`
	StartAtLogin         types.Bool   `tfsdk:"start_at_login"`
	PauseOnSleep         types.Bool   `tfsdk:"pause_on_sleep"`
	RosettaEnabled       types.Bool   `tfsdk:"rosetta_enabled"`
	SetupUserAdmin       types.Bool   `tfsdk:"setup_user_admin"`
	WaitForContainerStop types.Bool   `tfsdk:"wait_for_container_stop"`
	DataDiscard          types.String `tfsdk:"data_discard"`
	AllowDataBackup      types.Bool   `tfsdk:"allow_data_backup"`
	HideSharedVolume     types.Bool   `tfsdk:"hide_shared_volume"`
	Restart              types.Bool   `tfsdk:"restart"`
	Status               types.String `tfsdk:"status"`
}

// orbstackConfigKeys maps attributes to `orb config` keys.
var orbstackConfigKeys = struct{ cpu, memory, login, sleep, rosetta, admin string }{
	"cpu", "memory_mib", "app.start_at_login", "power.pause_in_sleep", "rosetta", "setup.use_admin",
}

func (r *OrbStackConfigResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_config"
}

func (r *OrbStackConfigResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages global OrbStack settings (resources of the OrbStack VM and app behaviour). Settings that are not configured are left alone and read from OrbStack.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"cpu": schema.Int64Attribute{
				Optional: true, Computed: true,
				Description:   "CPU cores available to OrbStack (`cpu`). Needs a restart.",
				Validators:    []validator.Int64{int64validator.AtLeast(1)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"memory_mib": schema.Int64Attribute{
				Optional: true, Computed: true,
				Description:   "Memory limit of OrbStack in MiB (`memory_mib`). Needs a restart.",
				Validators:    []validator.Int64{int64validator.AtLeast(1)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"start_at_login":          optionalComputedBool("Start OrbStack at login (`app.start_at_login`)."),
			"pause_on_sleep":          optionalComputedBool("Pause OrbStack while the Mac sleeps (`power.pause_in_sleep`). Needs a restart."),
			"rosetta_enabled":         optionalComputedBool("Use Rosetta to run amd64 code (`rosetta`). Needs a restart."),
			"setup_user_admin":        optionalComputedBool("Use admin privileges for setup (`setup.use_admin`). Needs a restart."),
			"wait_for_container_stop": optionalComputedBool("Wait for containers to stop before OrbStack stops (`app.wait_for_container_stop`)."),
			"data_discard": schema.StringAttribute{
				Optional: true, Computed: true,
				Description:   "When deleted space is returned to macOS (`data.discard`): `sync`, `async` or `off`. Needs a restart.",
				Validators:    []validator.String{stringvalidator.OneOf("sync", "async", "off")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"allow_data_backup":  optionalComputedBool("Include OrbStack's data in Time Machine backups (`data_allow_backup`)."),
			"hide_shared_volume": optionalComputedBool("Hide the OrbStack volume from the Desktop and Finder sidebar (`mount_hide_shared`). Needs a restart."),
			"restart":            restartAttribute(),
			"status": schema.StringAttribute{
				Computed:    true,
				Description: "OrbStack status (`running` or `stopped`).",
			},
		},
	}
}

func (r *OrbStackConfigResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*ClientConfig)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *ClientConfig, got: %T", req.ProviderData))
		return
	}
	r.client = client
}

func (r *OrbStackConfigResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data OrbStackConfigModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.ID = types.StringValue("orbstack-config")
	r.apply(ctx, &data, resp.Diagnostics.AddError)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

func (r *OrbStackConfigResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data OrbStackConfigModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.read(ctx, &data); err != nil {
		resp.Diagnostics.AddError("Failed to read OrbStack configuration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *OrbStackConfigResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data OrbStackConfigModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &data, resp.Diagnostics.AddError)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

// Delete stops managing the settings; OrbStack keeps their current values.
func (r *OrbStackConfigResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.State.RemoveResource(ctx)
}

func (r *OrbStackConfigResource) apply(ctx context.Context, data *OrbStackConfigModel, addError func(string, string)) {
	k := orbstackConfigKeys
	want := map[string]string{}
	wantInt(want, k.cpu, data.CPU)
	wantInt(want, k.memory, data.MemoryMib)
	wantBool(want, k.login, data.StartAtLogin)
	wantBool(want, k.sleep, data.PauseOnSleep)
	wantBool(want, k.rosetta, data.RosettaEnabled)
	wantBool(want, k.admin, data.SetupUserAdmin)
	wantBool(want, "app.wait_for_container_stop", data.WaitForContainerStop)
	wantString(want, "data.discard", data.DataDiscard)
	wantBool(want, "data_allow_backup", data.AllowDataBackup)
	wantBool(want, "mount_hide_shared", data.HideSharedVolume)
	_, needsRestart, err := applyOrbConfig(ctx, r.client, want)
	if err != nil {
		addError("Failed to apply OrbStack configuration", err.Error())
		return
	}
	if err := restartIfNeeded(ctx, r.client, data.Restart, needsRestart); err != nil {
		addError("Failed to restart OrbStack", err.Error())
		return
	}
	if err := r.read(ctx, data); err != nil {
		addError("Failed to read OrbStack configuration", err.Error())
	}
}

func (r *OrbStackConfigResource) read(ctx context.Context, data *OrbStackConfigModel) error {
	m, err := readOrbConfig(ctx, r.client)
	if err != nil {
		return err
	}
	k := orbstackConfigKeys
	data.CPU = readInt(m, k.cpu)
	data.MemoryMib = readInt(m, k.memory)
	data.StartAtLogin = readBool(m, k.login)
	data.PauseOnSleep = readBool(m, k.sleep)
	data.RosettaEnabled = readBool(m, k.rosetta)
	data.SetupUserAdmin = readBool(m, k.admin)
	data.WaitForContainerStop = readBool(m, "app.wait_for_container_stop")
	data.DataDiscard = readString(m, "data.discard")
	data.AllowDataBackup = readBool(m, "data_allow_backup")
	data.HideSharedVolume = readBool(m, "mount_hide_shared")
	data.Status = types.StringValue(orbStatus(ctx, r.client))
	return nil
}

// optionalComputedBool is a setting that is read from OrbStack when not configured.
func optionalComputedBool(description string) schema.BoolAttribute {
	return schema.BoolAttribute{
		Optional: true, Computed: true,
		Description:   description,
		PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
	}
}

func optionalComputedString(description string) schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true, Computed: true,
		Description:   description,
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

func restartAttribute() schema.BoolAttribute {
	return schema.BoolAttribute{
		Optional: true, Computed: true,
		Description: "Restart OrbStack when a changed setting only applies after a restart (default `true`). " +
			"A restart stops all machines and containers and starts the ones that were running. " +
			"With `false` the change applies at the next OrbStack start.",
		Default: booldefault.StaticBool(true),
	}
}

// restartIfNeeded restarts OrbStack when a setting asked for it, unless
// restart = false.
func restartIfNeeded(ctx context.Context, cfg *ClientConfig, restart types.Bool, needsRestart bool) error {
	if !needsRestart || (!restart.IsNull() && !restart.IsUnknown() && !restart.ValueBool()) {
		return nil
	}
	return restartOrbStack(ctx, cfg)
}
