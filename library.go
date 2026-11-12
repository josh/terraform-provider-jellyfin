package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type libraryResource struct {
	client *client
}

type libraryModel struct {
	ID             types.String  `tfsdk:"id"`
	Name           types.String  `tfsdk:"name"`
	CollectionType types.String  `tfsdk:"collection_type"`
	Paths          []string      `tfsdk:"paths"`
	LibraryOptions types.Dynamic `tfsdk:"library_options"`
}

type virtualFolder struct {
	ItemID         string         `json:"ItemId"`
	Name           string         `json:"Name"`
	CollectionType string         `json:"CollectionType"`
	Locations      []string       `json:"Locations"`
	LibraryOptions map[string]any `json:"LibraryOptions"`
}

func newLibraryResource() resource.Resource {
	return &libraryResource{}
}

func (r *libraryResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_library"
}

func (r *libraryResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Version: 1,
		Attributes: map[string]schema.Attribute{
			"id":              schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name":            schema.StringAttribute{Required: true, PlanModifiers: replace},
			"collection_type": schema.StringAttribute{Required: true, PlanModifiers: replace},
			"paths":           schema.ListAttribute{Required: true, ElementType: types.StringType},
			"library_options": schema.DynamicAttribute{Optional: true},
		},
	}
}

func (r *libraryResource) UpgradeState(_ context.Context) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{
		0: {
			PriorSchema: &schema.Schema{
				Attributes: map[string]schema.Attribute{
					"id":              schema.StringAttribute{Computed: true},
					"name":            schema.StringAttribute{Required: true},
					"collection_type": schema.StringAttribute{Required: true},
					"paths":           schema.ListAttribute{Required: true, ElementType: types.StringType},
					"library_options": schema.StringAttribute{Optional: true},
				},
			},
			StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
				var prior struct {
					ID             types.String `tfsdk:"id"`
					Name           types.String `tfsdk:"name"`
					CollectionType types.String `tfsdk:"collection_type"`
					Paths          []string     `tfsdk:"paths"`
					LibraryOptions *string      `tfsdk:"library_options"`
				}
				resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
				if resp.Diagnostics.HasError() {
					return
				}
				options, err := dynamicFromJSONString(prior.LibraryOptions)
				if err != nil {
					resp.Diagnostics.AddError("Upgrading Jellyfin library state", err.Error())
					return
				}
				resp.Diagnostics.Append(resp.State.Set(ctx, &libraryModel{
					ID:             prior.ID,
					Name:           prior.Name,
					CollectionType: prior.CollectionType,
					Paths:          prior.Paths,
					LibraryOptions: options,
				})...)
			},
		},
	}
}

func (r *libraryResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData != nil {
		r.client = req.ProviderData.(*client)
	}
}

func (r *libraryResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan libraryModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	query := url.Values{
		"name":           {plan.Name.ValueString()},
		"collectionType": {plan.CollectionType.ValueString()},
		"paths":          plan.Paths,
		"refreshLibrary": {"true"},
	}
	options, err := overlay(nil, plan.LibraryOptions)
	if err == nil {
		err = r.client.post(ctx, "/Library/VirtualFolders", query, map[string]any{"LibraryOptions": options}, nil)
	}
	var folder virtualFolder
	if err == nil {
		folder, err = r.find(ctx, plan.Name.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Creating Jellyfin library", err.Error())
		return
	}
	plan.ID = types.StringValue(folder.ItemID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *libraryResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state libraryModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	folder, err := r.find(ctx, state.Name.ValueString())
	if errors.Is(err, errNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	var options types.Dynamic
	if err == nil {
		options, err = project(folder.LibraryOptions, state.LibraryOptions)
	}
	if err != nil {
		resp.Diagnostics.AddError("Reading Jellyfin library", err.Error())
		return
	}
	state.ID = types.StringValue(folder.ItemID)
	state.CollectionType = types.StringValue(folder.CollectionType)
	state.Paths = folder.Locations
	state.LibraryOptions = options
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *libraryResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state libraryModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := plan.Name.ValueString()
	var err error
	for _, p := range plan.Paths {
		if err == nil && !slices.Contains(state.Paths, p) {
			err = r.client.post(ctx, "/Library/VirtualFolders/Paths", url.Values{"refreshLibrary": {"true"}}, map[string]any{"Name": name, "PathInfo": map[string]any{"Path": p}}, nil)
		}
	}
	for _, p := range state.Paths {
		if err == nil && !slices.Contains(plan.Paths, p) {
			err = r.client.delete(ctx, "/Library/VirtualFolders/Paths", url.Values{"name": {name}, "path": {p}, "refreshLibrary": {"false"}})
		}
	}
	if err == nil && !plan.LibraryOptions.IsNull() {
		var folder virtualFolder
		folder, err = r.find(ctx, name)
		var options map[string]any
		if err == nil {
			options, err = overlay(folder.LibraryOptions, plan.LibraryOptions)
		}
		if err == nil {
			err = r.client.post(ctx, "/Library/VirtualFolders/LibraryOptions", nil, map[string]any{"Id": folder.ItemID, "LibraryOptions": options}, nil)
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Updating Jellyfin library", err.Error())
		return
	}
	plan.ID = state.ID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *libraryResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state libraryModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.delete(ctx, "/Library/VirtualFolders", url.Values{"name": {state.Name.ValueString()}, "refreshLibrary": {"false"}}); err != nil {
		resp.Diagnostics.AddError("Deleting Jellyfin library", err.Error())
	}
}

func (r *libraryResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

func (r *libraryResource) find(ctx context.Context, name string) (virtualFolder, error) {
	var folders []virtualFolder
	if err := r.client.get(ctx, "/Library/VirtualFolders", nil, &folders); err != nil {
		return virtualFolder{}, err
	}
	i := slices.IndexFunc(folders, func(f virtualFolder) bool { return f.Name == name })
	if i < 0 {
		return virtualFolder{}, fmt.Errorf("library %q: %w", name, errNotFound)
	}
	return folders[i], nil
}
