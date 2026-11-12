package main

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type jellyfinProvider struct{}

type providerModel struct {
	BaseURL  types.String `tfsdk:"base_url"`
	APIKey   types.String `tfsdk:"api_key"`
	Username types.String `tfsdk:"username"`
	Password types.String `tfsdk:"password"`
}

func newProvider() provider.Provider {
	return &jellyfinProvider{}
}

func (p *jellyfinProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "jellyfin"
}

func (p *jellyfinProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"base_url": schema.StringAttribute{Required: true},
			"api_key":  schema.StringAttribute{Optional: true, Sensitive: true},
			"username": schema.StringAttribute{Optional: true},
			"password": schema.StringAttribute{Optional: true, Sensitive: true},
		},
	}
}

func (p *jellyfinProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c := &client{
		baseURL: strings.TrimSuffix(config.BaseURL.ValueString(), "/"),
		apiKey:  config.APIKey.ValueString(),
	}
	if !config.Username.IsNull() {
		if err := c.login(ctx, config.Username.ValueString(), config.Password.ValueString()); err != nil {
			resp.Diagnostics.AddError("Logging in to Jellyfin", err.Error())
			return
		}
	}
	resp.ResourceData = c
}

func (p *jellyfinProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return nil
}

func (p *jellyfinProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{newAPIKeyResource, newConfigurationResource, newLibraryResource, newPluginConfigurationResource, newPluginResource, newUserResource}
}
