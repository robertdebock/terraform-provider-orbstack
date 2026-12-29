package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &MachinesGlobalsResource{}
var _ resource.ResourceWithConfigure = &MachinesGlobalsResource{}

func NewMachinesGlobalsResource() resource.Resource { return &MachinesGlobalsResource{} }

// MachinesGlobalsResource manages global settings for all Linux machines.
type MachinesGlobalsResource struct {
	client *ClientConfig
}

type MachinesGlobalsModel struct {
	ID                types.String `tfsdk:"id"`
	ExposePortsToLan  types.Bool   `tfsdk:"expose_ports_to_lan"`
	ForwardPorts      types.Bool   `tfsdk:"forward_ports"`
	ImageCacheSizeMib types.Int64  `tfsdk:"image_cache_size_mib"`
	SeparateDockIcons types.Bool   `tfsdk:"separate_dock_icons"`
	X11               types.String `tfsdk:"x11"`
	Restart           types.Bool   `tfsdk:"restart"`
	Status            types.String `tfsdk:"status"`
}

var machinesGlobalsKeys = struct{ lan, forward string }{
	"machines.expose_ports_to_lan", "machines.forward_ports",
}

func (r *MachinesGlobalsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_machine_config"
}

func (r *MachinesGlobalsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages OrbStack settings shared by all Linux machines. Settings that are not configured are left alone and read from OrbStack.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"expose_ports_to_lan": optionalComputedBool("Expose ports that machines listen on to the LAN instead of localhost only (`machines.expose_ports_to_lan`). Needs a restart."),
			"forward_ports":       optionalComputedBool("Forward ports that machines listen on to localhost on the Mac (`machines.forward_ports`). Needs a restart."),
			"image_cache_size_mib": schema.Int64Attribute{
				Optional: true, Computed: true,
				Description:   "Size limit of the machine image cache in MiB (`machines.image_cache_size_mib`); `0` is OrbStack's default.",
				Validators:    []validator.Int64{int64validator.AtLeast(0)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"separate_dock_icons": optionalComputedBool("Group windows by Linux app in the Dock (`machines.separate_dock_icons`). Needs a restart."),
			"x11": schema.StringAttribute{
				Optional: true, Computed: true,
				Description:   "X11 implementation (`machines.x11`): `native` or `satellite` (xwayland-satellite). Needs a restart.",
				Validators:    []validator.String{stringvalidator.OneOf("native", "satellite")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"restart": restartAttribute(),
			"status": schema.StringAttribute{
				Computed:    true,
				Description: "OrbStack status (`running` or `stopped`).",
			},
		},
	}
}

func (r *MachinesGlobalsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	cfg, ok := req.ProviderData.(*ClientConfig)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *ClientConfig, got: %T", req.ProviderData))
		return
	}
	r.client = cfg
}

func (r *MachinesGlobalsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data MachinesGlobalsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.ID = types.StringValue("orbstack-machines-globals")
	r.apply(ctx, &data, resp.Diagnostics.AddError)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

func (r *MachinesGlobalsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data MachinesGlobalsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.read(ctx, &data); err != nil {
		resp.Diagnostics.AddError("Failed to read machine settings", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *MachinesGlobalsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data MachinesGlobalsModel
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
func (r *MachinesGlobalsResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.State.RemoveResource(ctx)
}

func (r *MachinesGlobalsResource) apply(ctx context.Context, data *MachinesGlobalsModel, addError func(string, string)) {
	k := machinesGlobalsKeys
	want := map[string]string{}
	wantBool(want, k.lan, data.ExposePortsToLan)
	wantBool(want, k.forward, data.ForwardPorts)
	wantInt(want, "machines.image_cache_size_mib", data.ImageCacheSizeMib)
	wantBool(want, "machines.separate_dock_icons", data.SeparateDockIcons)
	wantString(want, "machines.x11", data.X11)
	_, needsRestart, err := applyOrbConfig(ctx, r.client, want)
	if err != nil {
		addError("Failed to apply machine settings", err.Error())
		return
	}
	if err := restartIfNeeded(ctx, r.client, data.Restart, needsRestart); err != nil {
		addError("Failed to restart OrbStack", err.Error())
		return
	}
	if err := r.read(ctx, data); err != nil {
		addError("Failed to read machine settings", err.Error())
	}
}

func (r *MachinesGlobalsResource) read(ctx context.Context, data *MachinesGlobalsModel) error {
	m, err := readOrbConfig(ctx, r.client)
	if err != nil {
		return err
	}
	k := machinesGlobalsKeys
	data.ExposePortsToLan = readBool(m, k.lan)
	data.ForwardPorts = readBool(m, k.forward)
	data.ImageCacheSizeMib = readInt(m, "machines.image_cache_size_mib")
	data.SeparateDockIcons = readBool(m, "machines.separate_dock_icons")
	data.X11 = readString(m, "machines.x11")
	data.Status = types.StringValue(orbStatus(ctx, r.client))
	return nil
}
