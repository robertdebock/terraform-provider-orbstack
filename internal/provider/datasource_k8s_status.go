package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ datasource.DataSource = &K8sStatusDataSource{}
var _ datasource.DataSourceWithConfigure = &K8sStatusDataSource{}

func NewK8sStatusDataSource() datasource.DataSource { return &K8sStatusDataSource{} }

type K8sStatusDataSource struct {
	client *ClientConfig
}

type K8sStatusModel struct {
	Enabled        types.Bool   `tfsdk:"enabled"`
	ExposeServices types.Bool   `tfsdk:"expose_services"`
	Status         types.String `tfsdk:"status"`
	KubeconfigPath types.String `tfsdk:"kubeconfig_path"`
	Context        types.String `tfsdk:"context"`
	Nodes          types.List   `tfsdk:"nodes"`
	Version        types.String `tfsdk:"version"`
}

func (d *K8sStatusDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_k8s_status"
}

func (d *K8sStatusDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads the state of OrbStack's Kubernetes cluster.",
		Attributes: map[string]schema.Attribute{
			"enabled":         schema.BoolAttribute{Computed: true, Description: "Whether Kubernetes is enabled (`k8s.enable`)."},
			"expose_services": schema.BoolAttribute{Computed: true, Description: "Whether services are exposed to the LAN (`k8s.expose_services`)."},
			"status":          schema.StringAttribute{Computed: true, Description: "`running`, `stopped` or `disabled`."},
			"kubeconfig_path": schema.StringAttribute{Computed: true, Description: "Kubeconfig that holds the `orbstack` context."},
			"context":         schema.StringAttribute{Computed: true, Description: "Kubeconfig context name, `orbstack`."},
			"nodes":           schema.ListAttribute{ElementType: types.StringType, Computed: true, Description: "Node names; empty unless running."},
			"version":         schema.StringAttribute{Computed: true, Description: "Kubernetes server version (e.g. `v1.36.5+orb1`); empty unless running."},
		},
	}
}

func (d *K8sStatusDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*ClientConfig)
	if !ok {
		resp.Diagnostics.AddError("Unexpected DataSource Configure Type", fmt.Sprintf("Expected *ClientConfig, got: %T", req.ProviderData))
		return
	}
	d.client = client
}

func (d *K8sStatusDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	m, err := readOrbConfig(ctx, d.client)
	if err != nil {
		resp.Diagnostics.AddError("Failed to read Kubernetes configuration", err.Error())
		return
	}
	enabled := m["k8s.enable"] == "true"
	data := K8sStatusModel{
		Enabled:        types.BoolValue(enabled),
		ExposeServices: readBool(m, "k8s.expose_services"),
		Status:         types.StringValue(k8sStatus(enabled)),
		KubeconfigPath: types.StringValue(kubeconfigPath()),
		Context:        types.StringValue(k8sContext),
		Version:        types.StringValue(""),
	}
	var nodes []string
	if data.Status.ValueString() == "running" {
		// The API server may accept connections before it answers; report
		// what is available instead of failing.
		nodes, _ = k8sNodes(ctx)
		if v, err := k8sServerVersion(ctx); err == nil {
			data.Version = types.StringValue(v)
		}
	}
	list, diags := types.ListValueFrom(ctx, types.StringType, append([]string{}, nodes...))
	resp.Diagnostics.Append(diags...)
	data.Nodes = list
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
