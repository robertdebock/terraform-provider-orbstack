package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &K8sResource{}
var _ resource.ResourceWithConfigure = &K8sResource{}

func NewK8sResource() resource.Resource { return &K8sResource{} }

type K8sResource struct {
	client *ClientConfig
}

type K8sModel struct {
	ID             types.String `tfsdk:"id"`
	Enabled        types.Bool   `tfsdk:"enabled"`
	ExposeServices types.Bool   `tfsdk:"expose_services"`
	UseDomain      types.Bool   `tfsdk:"kubeconfig_use_domain"`
	TLSSAN         types.String `tfsdk:"tls_san"`
	Restart        types.Bool   `tfsdk:"restart"`
	Status         types.String `tfsdk:"status"`
	KubeconfigPath types.String `tfsdk:"kubeconfig_path"`
}

const (
	k8sStartTimeout = 5 * time.Minute
	k8sStopTimeout  = 2 * time.Minute
)

func (r *K8sResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_k8s_config"
}

func (r *K8sResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Enables or disables OrbStack's Kubernetes cluster. Destroying the resource disables Kubernetes.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"enabled": schema.BoolAttribute{
				Required:    true,
				Description: "Run Kubernetes (`orb start k8s` / `orb stop k8s`, which also set `k8s.enable`). Applies without a restart; waits until the API server is up or down.",
			},
			"expose_services":       optionalComputedBool("Expose Kubernetes services to the LAN instead of localhost only (`k8s.expose_services`). Needs a restart."),
			"kubeconfig_use_domain": optionalComputedBool("Use the `k8s.orb.local` domain as the API server address in kubeconfig (`k8s.kubeconfig_use_domain`). Needs a restart."),
			"tls_san":               optionalComputedString("Extra names or IPs for the API server certificate, comma-separated (`k8s.tls_san`). Needs a restart."),
			"restart":               restartAttribute(),
			"status": schema.StringAttribute{
				Computed:    true,
				Description: "`running`, `stopped` (enabled, API server not reachable) or `disabled`.",
			},
			"kubeconfig_path": schema.StringAttribute{
				Computed:      true,
				Description:   "Kubeconfig that holds OrbStack's `orbstack` context (`~/.kube/config`, or the first path in `KUBECONFIG`).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *K8sResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *K8sResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data K8sModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.ID = types.StringValue("orbstack-k8s")
	r.apply(ctx, &data, resp.Diagnostics.AddError)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

func (r *K8sResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data K8sModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.read(ctx, &data); err != nil {
		resp.Diagnostics.AddError("Failed to read Kubernetes configuration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *K8sResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data K8sModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &data, resp.Diagnostics.AddError)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

// Delete disables Kubernetes.
func (r *K8sResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.setRunning(ctx, false); err != nil {
		resp.Diagnostics.AddError("Failed to disable Kubernetes", err.Error())
	}
}

func (r *K8sResource) apply(ctx context.Context, data *K8sModel, addError func(string, string)) {
	want := map[string]string{}
	wantBool(want, "k8s.expose_services", data.ExposeServices)
	wantBool(want, "k8s.kubeconfig_use_domain", data.UseDomain)
	wantString(want, "k8s.tls_san", data.TLSSAN)
	_, needsRestart, err := applyOrbConfig(ctx, r.client, want)
	if err != nil {
		addError("Failed to apply Kubernetes configuration", err.Error())
		return
	}
	if err := restartIfNeeded(ctx, r.client, data.Restart, needsRestart); err != nil {
		addError("Failed to restart OrbStack", err.Error())
		return
	}
	if err := r.setRunning(ctx, data.Enabled.ValueBool()); err != nil {
		addError("Failed to change Kubernetes", err.Error())
		return
	}
	if err := r.read(ctx, data); err != nil {
		addError("Failed to read Kubernetes configuration", err.Error())
	}
}

// setRunning starts or stops Kubernetes and waits for the API server.
func (r *K8sResource) setRunning(ctx context.Context, run bool) error {
	enabled, err := k8sEnabled(ctx, r.client)
	if err != nil {
		return err
	}
	if !run {
		if enabled {
			if _, err := runOrbRetry(ctx, r.client.OrbPath, "stop", "k8s"); err != nil {
				return err
			}
		}
		return waitK8sAPI(ctx, false, k8sStopTimeout)
	}
	if enabled && !k8sAPIUp() {
		// Enabled but not running (e.g. k8s.enable set without a restart):
		// `orb start k8s` does nothing then, so stop it first.
		if _, err := runOrbRetry(ctx, r.client.OrbPath, "stop", "k8s"); err != nil {
			return err
		}
		enabled = false
	}
	if !enabled {
		if _, err := runOrbRetry(ctx, r.client.OrbPath, "start", "k8s"); err != nil {
			return err
		}
	}
	return waitK8sAPI(ctx, true, k8sStartTimeout)
}

func (r *K8sResource) read(ctx context.Context, data *K8sModel) error {
	m, err := readOrbConfig(ctx, r.client)
	if err != nil {
		return err
	}
	enabled := m["k8s.enable"] == "true"
	data.Enabled = types.BoolValue(enabled)
	data.ExposeServices = readBool(m, "k8s.expose_services")
	data.UseDomain = readBool(m, "k8s.kubeconfig_use_domain")
	data.TLSSAN = readString(m, "k8s.tls_san")
	data.Status = types.StringValue(k8sStatus(enabled))
	data.KubeconfigPath = types.StringValue(kubeconfigPath())
	return nil
}
