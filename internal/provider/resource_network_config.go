package provider

import (
	"context"
	"fmt"
	"net/netip"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &NetworkConfigResource{}
var _ resource.ResourceWithConfigure = &NetworkConfigResource{}

func NewNetworkConfigResource() resource.Resource { return &NetworkConfigResource{} }

// NetworkConfigResource manages global OrbStack network configuration.
type NetworkConfigResource struct {
	client *ClientConfig
}

type NetworkConfigModel struct {
	ID            types.String `tfsdk:"id"`
	IPv4Subnet    types.String `tfsdk:"ipv4_subnet"`
	BridgeEnabled types.Bool   `tfsdk:"bridge_enabled"`
	ExposeSSHPort types.Bool   `tfsdk:"expose_ssh_port"`
	Restart       types.Bool   `tfsdk:"restart"`
	Status        types.String `tfsdk:"status"`
}

var networkConfigKeys = struct{ subnet, bridge, ssh string }{
	"network.subnet4", "network_bridge", "ssh.expose_port",
}

func (r *NetworkConfigResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_network_config"
}

func (r *NetworkConfigResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages OrbStack network settings. Settings that are not configured are left alone and read from OrbStack.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"ipv4_subnet": schema.StringAttribute{
				Optional: true, Computed: true,
				Description:   "IPv4 subnet of OrbStack's network in CIDR notation (`network.subnet4`), for example `192.168.138.0/23`. Needs a restart.",
				Validators:    []validator.String{cidrValidator{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"bridge_enabled":  optionalComputedBool("Route the machines' and containers' IPs from macOS (`network_bridge`). Applies without a restart."),
			"expose_ssh_port": optionalComputedBool("Expose OrbStack's SSH server (port 32222) to the LAN (`ssh.expose_port`). Needs a restart."),
			"restart":         restartAttribute(),
			"status": schema.StringAttribute{
				Computed:    true,
				Description: "OrbStack status (`running` or `stopped`).",
			},
		},
	}
}

func (r *NetworkConfigResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *NetworkConfigResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data NetworkConfigModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.ID = types.StringValue("orbstack-network-config")
	r.apply(ctx, &data, resp.Diagnostics.AddError)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

func (r *NetworkConfigResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data NetworkConfigModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.read(ctx, &data); err != nil {
		resp.Diagnostics.AddError("Failed to read network configuration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *NetworkConfigResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data NetworkConfigModel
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
func (r *NetworkConfigResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.State.RemoveResource(ctx)
}

func (r *NetworkConfigResource) apply(ctx context.Context, data *NetworkConfigModel, addError func(string, string)) {
	k := networkConfigKeys
	want := map[string]string{}
	wantString(want, k.subnet, data.IPv4Subnet)
	wantBool(want, k.bridge, data.BridgeEnabled)
	wantBool(want, k.ssh, data.ExposeSSHPort)
	_, needsRestart, err := applyOrbConfig(ctx, r.client, want)
	if err != nil {
		addError("Failed to apply network configuration", err.Error())
		return
	}
	if err := restartIfNeeded(ctx, r.client, data.Restart, needsRestart); err != nil {
		addError("Failed to restart OrbStack", err.Error())
		return
	}
	if err := r.read(ctx, data); err != nil {
		addError("Failed to read network configuration", err.Error())
	}
}

func (r *NetworkConfigResource) read(ctx context.Context, data *NetworkConfigModel) error {
	m, err := readOrbConfig(ctx, r.client)
	if err != nil {
		return err
	}
	k := networkConfigKeys
	data.IPv4Subnet = readString(m, k.subnet)
	data.BridgeEnabled = readBool(m, k.bridge)
	data.ExposeSSHPort = readBool(m, k.ssh)
	data.Status = types.StringValue(orbStatus(ctx, r.client))
	return nil
}

// cidrValidator checks for an IPv4 prefix such as 192.168.138.0/23.
type cidrValidator struct{}

func (cidrValidator) Description(context.Context) string { return "must be an IPv4 CIDR prefix" }
func (v cidrValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (cidrValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	p, err := netip.ParsePrefix(req.ConfigValue.ValueString())
	if err != nil || !p.Addr().Is4() {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid IPv4 subnet",
			fmt.Sprintf("%q is not an IPv4 CIDR prefix such as 192.168.138.0/23", req.ConfigValue.ValueString()))
	}
}
