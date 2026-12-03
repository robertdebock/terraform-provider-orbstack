package provider

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ datasource.DataSource = &MachineDataSource{}
var _ datasource.DataSourceWithConfigure = &MachineDataSource{}

func NewMachineDataSource() datasource.DataSource { return &MachineDataSource{} }

type MachineDataSource struct {
	client *ClientConfig
}

type MachineDataSourceModel struct {
	Name              types.String `tfsdk:"name"`
	ID                types.String `tfsdk:"id"`
	Distro            types.String `tfsdk:"distro"`
	Version           types.String `tfsdk:"version"`
	Arch              types.String `tfsdk:"arch"`
	Username          types.String `tfsdk:"username"`
	CPUs              types.Int64  `tfsdk:"cpus"`
	MemoryMiB         types.Int64  `tfsdk:"memory_mib"`
	DiskGiB           types.Int64  `tfsdk:"disk_gib"`
	Isolated          types.Bool   `tfsdk:"isolated"`
	Status            types.String `tfsdk:"status"`
	IPAddress         types.String `tfsdk:"ip_address"`
	IPv6Address       types.String `tfsdk:"ipv6_address"`
	DNSName           types.String `tfsdk:"dns_name"`
	SSHHost           types.String `tfsdk:"ssh_host"`
	SSHUser           types.String `tfsdk:"ssh_user"`
	SSHPort           types.Int64  `tfsdk:"ssh_port"`
	SSHPrivateKeyFile types.String `tfsdk:"ssh_private_key_file"`
	SSHConfigFile     types.String `tfsdk:"ssh_config_file"`
	DefaultMachine    types.Bool   `tfsdk:"default_machine"`
	CreatedAt         types.String `tfsdk:"created_at"`
}

func (d *MachineDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_machine"
}

func (d *MachineDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	computed := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, Description: desc}
	}
	resp.Schema = schema.Schema{
		Description: "Reads an existing OrbStack machine by name or ID.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Required:    true,
				Description: "Machine name or OrbStack machine ID.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"id":                   computed("OrbStack machine ID."),
			"distro":               computed("Distribution."),
			"version":              computed("Distribution version."),
			"arch":                 computed("CPU architecture (arm64 or amd64)."),
			"username":             computed("Default user."),
			"cpus":                 schema.Int64Attribute{Computed: true, Description: "CPU core limit; null when unlimited."},
			"memory_mib":           schema.Int64Attribute{Computed: true, Description: "Memory limit in MiB; null when unlimited."},
			"disk_gib":             schema.Int64Attribute{Computed: true, Description: "Disk limit in GiB; null when unlimited."},
			"isolated":             schema.BoolAttribute{Computed: true, Description: "Whether the machine is isolated."},
			"status":               computed("Current state (running, stopped, provisioning)."),
			"ip_address":           computed("IPv4 address; empty while stopped."),
			"ipv6_address":         computed("IPv6 address; empty while stopped."),
			"dns_name":             computed("DNS name, `<name>.orb.local`."),
			"ssh_host":             computed("SSH host alias `orb` (see ssh_config_file)."),
			"ssh_user":             computed("SSH user for the `orb` host: `<username>@<name>`."),
			"ssh_port":             schema.Int64Attribute{Computed: true, Description: "Port of OrbStack's SSH server on 127.0.0.1."},
			"ssh_private_key_file": computed("Private key accepted by OrbStack's SSH server."),
			"ssh_config_file":      computed("OrbStack's SSH client config, usable with `ssh -F`."),
			"default_machine":      schema.BoolAttribute{Computed: true, Description: "Whether this is OrbStack's default machine."},
			"created_at": schema.StringAttribute{
				Computed:           true,
				Description:        "Deprecated: always null.",
				DeprecationMessage: "created_at is always null and will be removed in a future major version.",
			},
		},
	}
}

func (d *MachineDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	cfg, ok := req.ProviderData.(*ClientConfig)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("expected *ClientConfig, got %T", req.ProviderData))
		return
	}
	d.client = cfg
}

func (d *MachineDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data MachineDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The orbstack provider was not configured.")
		return
	}

	ref := data.Name.ValueString()
	info, err := machineInfo(ctx, d.client, ref)
	if isNotFound(err) {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Machine not found", fmt.Sprintf("No OrbStack machine named %q.", ref))
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to read machine", err.Error())
		return
	}
	def, err := defaultMachine(ctx, d.client)
	if err != nil {
		resp.Diagnostics.AddError("Failed to read default machine", err.Error())
		return
	}

	rec := info.Record
	home := orbHome()
	data.ID = types.StringValue(rec.ID)
	data.Distro = types.StringValue(rec.Image.Distro)
	data.Version = types.StringValue(rec.Image.Version)
	data.Arch = types.StringValue(rec.Image.Arch)
	data.Username = types.StringValue(rec.Config.DefaultUsername)
	data.CPUs = optionalInt(rec.Config.CPULimit, 1)
	data.MemoryMiB = optionalInt(rec.Config.MemoryLimitMiB, 1)
	data.DiskGiB = optionalInt(rec.Config.DiskLimitBytes, 1<<30)
	data.Isolated = types.BoolValue(rec.Config.Isolated)
	data.Status = types.StringValue(rec.State)
	data.IPAddress = types.StringValue(info.IP4)
	data.IPv6Address = types.StringValue(info.IP6)
	data.DNSName = types.StringValue(rec.Name + ".orb.local")
	data.SSHHost = types.StringValue(orbSSHHost)
	data.SSHUser = types.StringValue(rec.Config.DefaultUsername + "@" + rec.Name)
	data.SSHPort = types.Int64Value(orbSSHPort)
	data.SSHPrivateKeyFile = types.StringValue(filepath.Join(home, "ssh", "id_ed25519"))
	data.SSHConfigFile = types.StringValue(filepath.Join(home, "ssh", "config"))
	data.DefaultMachine = types.BoolValue(def == rec.Name)
	data.CreatedAt = types.StringNull()

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
