package provider

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &NetworkConfigResource{}
var _ resource.ResourceWithConfigure = &NetworkConfigResource{}
var _ resource.ResourceWithModifyPlan = &NetworkConfigResource{}
var _ resource.ResourceWithValidateConfig = &NetworkConfigResource{}

var proxyRegexp = regexp.MustCompile(`^(auto|none|(http|https|socks5|socks5h)://.+)$`)

// ValidateConfig: a PAC file implies proxy = "auto".
func (r *NetworkConfigResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg NetworkConfigModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if knownString(cfg.ProxyPacURL) != "" {
		if proxy := knownString(cfg.Proxy); proxy != "" && proxy != "auto" {
			resp.Diagnostics.AddAttributeError(path.Root("proxy_pac_url"), "proxy_pac_url conflicts with proxy",
				`A PAC file only works with proxy = "auto" (or proxy unset).`)
		}
	}
}

// ModifyPlan: changing one proxy setting can change the other one.
func (r *NetworkConfigResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var config, plan, state NetworkConfigModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.Proxy.IsNull() && !plan.ProxyPacURL.Equal(state.ProxyPacURL) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("proxy"), types.StringUnknown())...)
	}
	if config.ProxyPacURL.IsNull() && !plan.Proxy.Equal(state.Proxy) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("proxy_pac_url"), types.StringUnknown())...)
	}
}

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
	ExposeDomains types.Bool   `tfsdk:"expose_domains_to_lan"`
	HTTPS         types.Bool   `tfsdk:"https"`
	HTTPSRedirect types.Bool   `tfsdk:"https_redirect"`
	Proxy         types.String `tfsdk:"proxy"`
	ProxyExclude  types.String `tfsdk:"proxy_exclude"`
	ProxyPacURL   types.String `tfsdk:"proxy_pac_url"`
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
			"bridge_enabled":        optionalComputedBool("Route the machines' and containers' IPs from macOS (`network_bridge`). Applies without a restart."),
			"expose_ssh_port":       optionalComputedBool("Expose OrbStack's SSH server (port 32222) to the LAN (`ssh.expose_port`). Needs a restart."),
			"expose_domains_to_lan": optionalComputedBool("Expose `.orb.local` domains to the LAN (`network.expose_domains_to_lan`)."),
			"https":                 optionalComputedBool("Serve `.orb.local` domains over HTTPS (`network.https`)."),
			"https_redirect":        optionalComputedBool("Redirect HTTP to HTTPS on `.orb.local` domains (`network.https_redirect`)."),
			"proxy": schema.StringAttribute{
				Optional: true, Computed: true, Sensitive: true,
				Description: "Proxy (`network_proxy`): `auto` (follow macOS), `none`, or an `http`, `https`, `socks5` or `socks5h` URL. For a PAC file use `proxy_pac_url`.",
				Validators: []validator.String{stringvalidator.RegexMatches(proxyRegexp,
					"must be auto, none, or an http, https, socks5 or socks5h URL (use proxy_pac_url for a PAC file)")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"proxy_exclude": optionalComputedString("Hosts that bypass the proxy, comma-separated in `NO_PROXY` format (`network.proxy.exclude`)."),
			"proxy_pac_url": optionalComputedString("PAC file URL (`network.proxy.pac_url`); setting it also sets `proxy` to `auto`. `\"\"` goes back to the macOS settings."),
			"restart":       restartAttribute(),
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
	wantBool(want, "network.expose_domains_to_lan", data.ExposeDomains)
	wantBool(want, "network.https", data.HTTPS)
	wantBool(want, "network.https_redirect", data.HTTPSRedirect)
	wantString(want, "network_proxy", data.Proxy)
	wantString(want, "network.proxy.exclude", data.ProxyExclude)
	wantString(want, "network.proxy.pac_url", data.ProxyPacURL)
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
	data.ExposeDomains = readBool(m, "network.expose_domains_to_lan")
	data.HTTPS = readBool(m, "network.https")
	data.HTTPSRedirect = readBool(m, "network.https_redirect")
	data.Proxy = readString(m, "network_proxy")
	data.ProxyExclude = readString(m, "network.proxy.exclude")
	data.ProxyPacURL = readString(m, "network.proxy.pac_url")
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
