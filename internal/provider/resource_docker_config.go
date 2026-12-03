package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &DockerConfigResource{}
var _ resource.ResourceWithConfigure = &DockerConfigResource{}

func NewDockerConfigResource() resource.Resource { return &DockerConfigResource{} }

// DockerConfigResource manages Docker engine configuration settings.
type DockerConfigResource struct {
	client *ClientConfig
}

type DockerConfigModel struct {
	ID               types.String `tfsdk:"id"`
	SetContext       types.Bool   `tfsdk:"set_context"`
	ExposePortsToLan types.Bool   `tfsdk:"expose_ports_to_lan"`
	NodeName         types.String `tfsdk:"node_name"`
	Restart          types.Bool   `tfsdk:"restart"`
	Status           types.String `tfsdk:"status"`
	DockerEndpoint   types.String `tfsdk:"docker_endpoint"`
	ContextActive    types.Bool   `tfsdk:"context_active"`
}

var dockerConfigKeys = struct{ context, lan, node string }{
	"docker.set_context", "docker.expose_ports_to_lan", "docker.node_name",
}

func (r *DockerConfigResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_docker_config"
}

func (r *DockerConfigResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages OrbStack's Docker engine settings. Settings that are not configured are left alone and read from OrbStack.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"set_context":         optionalComputedBool("Switch the Docker CLI context to `orbstack` when OrbStack starts (`docker.set_context`)."),
			"expose_ports_to_lan": optionalComputedBool("Expose published container ports to the LAN instead of localhost only (`docker.expose_ports_to_lan`). Needs a restart."),
			"node_name":           optionalComputedString("Docker node name (`docker.node_name`). Needs a restart."),
			"restart":             restartAttribute(),
			"status": schema.StringAttribute{
				Computed:    true,
				Description: "State of OrbStack's Docker engine (`running` or `stopped`).",
			},
			"docker_endpoint": schema.StringAttribute{
				Computed:    true,
				Description: "Docker socket, `unix://~/.orbstack/run/docker.sock` (expanded).",
			},
			"context_active": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether `orbstack` is the current Docker CLI context (`currentContext` in `~/.docker/config.json`).",
			},
		},
	}
}

func (r *DockerConfigResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *DockerConfigResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data DockerConfigModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.ID = types.StringValue("orbstack-docker-config")
	r.apply(ctx, &data, resp.Diagnostics.AddError)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

func (r *DockerConfigResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data DockerConfigModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.read(ctx, &data); err != nil {
		resp.Diagnostics.AddError("Failed to read Docker configuration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *DockerConfigResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data DockerConfigModel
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
func (r *DockerConfigResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.State.RemoveResource(ctx)
}

func (r *DockerConfigResource) apply(ctx context.Context, data *DockerConfigModel, addError func(string, string)) {
	k := dockerConfigKeys
	want := map[string]string{}
	wantBool(want, k.context, data.SetContext)
	wantBool(want, k.lan, data.ExposePortsToLan)
	wantString(want, k.node, data.NodeName)
	_, needsRestart, err := applyOrbConfig(ctx, r.client, want)
	if err != nil {
		addError("Failed to apply Docker configuration", err.Error())
		return
	}
	if err := restartIfNeeded(ctx, r.client, data.Restart, needsRestart); err != nil {
		addError("Failed to restart OrbStack", err.Error())
		return
	}
	if err := r.read(ctx, data); err != nil {
		addError("Failed to read Docker configuration", err.Error())
	}
}

func (r *DockerConfigResource) read(ctx context.Context, data *DockerConfigModel) error {
	m, err := readOrbConfig(ctx, r.client)
	if err != nil {
		return err
	}
	k := dockerConfigKeys
	data.SetContext = readBool(m, k.context)
	data.ExposePortsToLan = readBool(m, k.lan)
	data.NodeName = readString(m, k.node)

	// The Docker engine is OrbStack's builtin "docker" machine.
	status := "stopped"
	if info, err := machineInfo(ctx, r.client, "docker"); err == nil && info.Record.State == "running" {
		status = "running"
	}
	data.Status = types.StringValue(status)
	data.DockerEndpoint = types.StringValue("unix://" + filepath.Join(orbHome(), "run", "docker.sock"))
	data.ContextActive = types.BoolValue(dockerCurrentContext() == "orbstack")
	return nil
}

// dockerCurrentContext returns the Docker CLI's current context, honouring
// DOCKER_CONFIG; "default" when none is set.
func dockerCurrentContext() string {
	dir := os.Getenv("DOCKER_CONFIG")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "default"
		}
		dir = filepath.Join(home, ".docker")
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return "default"
	}
	var c struct {
		CurrentContext string `json:"currentContext"`
	}
	if json.Unmarshal(b, &c) != nil || c.CurrentContext == "" {
		return "default"
	}
	return c.CurrentContext
}
