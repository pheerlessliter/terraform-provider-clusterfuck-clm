// Package provider is the Terraform provider for ClusterFuck CLM.
package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type clm struct{ version string }

func New(version string) func() provider.Provider {
	return func() provider.Provider { return &clm{version} }
}

func (p *clm) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "clm"
	resp.Version = p.version
}

func (p *clm) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads the certificate inventory of ClusterFuck CLM, requests certificates and manages its setup.",
		Attributes: map[string]schema.Attribute{
			"url": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Address of the app, such as `https://clm.example.com`. Defaults to `CLM_URL`.",
			},
			"token": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				MarkdownDescription: "API token. The viewer role is enough for data sources. Defaults to `CLM_TOKEN`, which keeps it out of your files.",
			},
		},
	}
}

func (p *clm) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	setting := func(name, env, help string) string {
		var v types.String
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(name), &v)...)
		if v.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(name), "The "+name+" is not known yet",
				"It depends on something that Terraform has not created yet. Create that first, or set "+env+".")
			return ""
		}
		value := v.ValueString()
		if value == "" {
			value = os.Getenv(env)
		}
		if value == "" && !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddAttributeError(path.Root(name), "The "+name+" is missing", help+" Set it here or in "+env+".")
		}
		return value
	}
	address := setting("url", "CLM_URL", "The provider needs the address of ClusterFuck CLM.")
	token := setting("token", "CLM_TOKEN", "Create an API token on your account page in ClusterFuck CLM.")
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := newClient(address, token, p.version)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("url"), "The url is not valid", err.Error())
		return
	}
	resp.DataSourceData, resp.ResourceData = c, c
}

func (p *clm) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		func() datasource.DataSource { return &certificateSource{} },
		func() datasource.DataSource { return &profilesSource{} },
		certificates, locations, deployments, domains, zones, teams, integrations,
	}
}

func (p *clm) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{teamResource, workflowResource, locationResource, integrationResource, certificateResource}
}
