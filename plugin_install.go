package main

import (
	"context"
	"fmt"
	"net/url"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Jellyfin activates plugin installs and removals only after a restart, so
// changes run one at a time across every jellyfin_plugin in the provider.
var restartMu sync.Mutex

type pluginResource struct {
	client *client
}

type pluginModel struct {
	ID            types.String `tfsdk:"id"`
	Name          types.String `tfsdk:"name"`
	Version       types.String `tfsdk:"version"`
	RepositoryURL types.String `tfsdk:"repository_url"`
}

type installedPlugin struct {
	ID      string `json:"Id"`
	Name    string `json:"Name"`
	Version string `json:"Version"`
	Status  string `json:"Status"`
}

type packageInfo struct {
	Name     string `json:"name"`
	GUID     string `json:"guid"`
	Versions []struct {
		Version       string `json:"version"`
		RepositoryURL string `json:"repositoryUrl"`
	} `json:"versions"`
}

func newPluginResource() resource.Resource {
	return &pluginResource{}
}

func (r *pluginResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_plugin"
}

func (r *pluginResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"version": schema.StringAttribute{
				Optional:    true,
				Description: "Pins the plugin version. Left unset, the resource accepts whatever version is installed, so Jellyfin's own plugin updates don't show as drift.",
			},
			"repository_url": schema.StringAttribute{
				Optional:    true,
				Description: "Manifest URL of the repository to install from, when more than one repository offers the plugin.",
			},
		},
	}
}

func (r *pluginResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData != nil {
		r.client = req.ProviderData.(*client)
	}
}

func (r *pluginResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan pluginModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	installed, ok, err := r.find(ctx, plan.Name.ValueString())
	if err == nil && (!ok || !versionMatches(plan.Version, installed.Version)) {
		installed, err = r.install(ctx, plan)
	}
	if err != nil {
		resp.Diagnostics.AddError("Installing Jellyfin plugin", err.Error())
		return
	}
	plan.ID = types.StringValue(installed.ID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *pluginResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state pluginModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	installed, ok, err := r.find(ctx, state.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Reading Jellyfin plugin", err.Error())
		return
	}
	if !ok {
		resp.State.RemoveResource(ctx)
		return
	}
	state.ID = types.StringValue(installed.ID)
	if !state.Version.IsNull() {
		state.Version = types.StringValue(installed.Version)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *pluginResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan pluginModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	installed, ok, err := r.find(ctx, plan.Name.ValueString())
	if err == nil && (!ok || !versionMatches(plan.Version, installed.Version)) {
		installed, err = r.install(ctx, plan)
	}
	if err != nil {
		resp.Diagnostics.AddError("Updating Jellyfin plugin", err.Error())
		return
	}
	plan.ID = types.StringValue(installed.ID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *pluginResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state pluginModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	restartMu.Lock()
	defer restartMu.Unlock()
	installed, ok, err := r.find(ctx, state.Name.ValueString())
	if err == nil && ok {
		err = r.client.delete(ctx, "/Plugins/"+url.PathEscape(installed.ID)+"/"+url.PathEscape(installed.Version), nil)
		if err == nil {
			err = r.restart(ctx, func(_ installedPlugin, present bool) bool { return !present }, state.Name.ValueString())
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Uninstalling Jellyfin plugin", err.Error())
	}
}

func (r *pluginResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

func (r *pluginResource) install(ctx context.Context, plan pluginModel) (installedPlugin, error) {
	restartMu.Lock()
	defer restartMu.Unlock()
	name := plan.Name.ValueString()
	pkg, version, repo, err := r.resolve(ctx, name, plan.Version.ValueString(), plan.RepositoryURL.ValueString())
	if err != nil {
		return installedPlugin{}, err
	}
	query := url.Values{"assemblyGuid": {pkg.GUID}}
	if version != "" {
		query.Set("version", version)
	}
	if repo != "" {
		query.Set("repositoryUrl", repo)
	}
	if err := r.client.post(ctx, "/Packages/Installed/"+url.PathEscape(name), query, nil, nil); err != nil {
		return installedPlugin{}, err
	}
	var installed installedPlugin
	err = r.restart(ctx, func(p installedPlugin, present bool) bool {
		installed = p
		return present && p.Status == "Active" && (version == "" || p.Version == version)
	}, name)
	return installed, err
}

func (r *pluginResource) resolve(ctx context.Context, name, version, repo string) (packageInfo, string, string, error) {
	var packages []packageInfo
	if err := r.client.get(ctx, "/Packages", nil, &packages); err != nil {
		return packageInfo{}, "", "", err
	}
	for _, pkg := range packages {
		if pkg.Name != name {
			continue
		}
		if version == "" {
			return pkg, "", repo, nil
		}
		for _, v := range pkg.Versions {
			if v.Version == version && (repo == "" || v.RepositoryURL == repo) {
				return pkg, v.Version, v.RepositoryURL, nil
			}
		}
		return packageInfo{}, "", "", fmt.Errorf("plugin %q has no version %q in the configured repositories", name, version)
	}
	return packageInfo{}, "", "", fmt.Errorf("plugin %q is not offered by any configured repository", name)
}

// restart restarts Jellyfin and waits until done reports the plugin in the
// state the caller expects.
func (r *pluginResource) restart(ctx context.Context, done func(installedPlugin, bool) bool, name string) error {
	if err := r.client.post(ctx, "/System/Restart", nil, nil, nil); err != nil {
		return err
	}
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
		}
		p, ok, err := r.find(ctx, name)
		if err == nil && done(p, ok) {
			return nil
		}
	}
	return fmt.Errorf("plugin %q did not settle after restarting Jellyfin", name)
}

func (r *pluginResource) find(ctx context.Context, name string) (installedPlugin, bool, error) {
	var plugins []installedPlugin
	if err := r.client.get(ctx, "/Plugins", nil, &plugins); err != nil {
		return installedPlugin{}, false, err
	}
	for _, p := range plugins {
		if p.Name == name {
			return p, true, nil
		}
	}
	return installedPlugin{}, false, nil
}

func versionMatches(want types.String, have string) bool {
	return want.IsNull() || want.ValueString() == have
}
