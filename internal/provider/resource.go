package provider

import (
	"context"
	"errors"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type settings = map[string]schema.Attribute

// managed is a resource. T holds its attributes, with tfsdk tags. The functions
// get T as planned, or as it was, and leave it as it is now.
type managed[T any] struct {
	name        string
	description string
	attributes  settings
	validators  []resource.ConfigValidator

	// config is what the files say. Only it has write-only attributes.
	create func(ctx context.Context, c *client, config, now *T) error
	read   func(ctx context.Context, c *client, now *T) error
	update func(ctx context.Context, c *client, config, before, now *T) error
	remove func(ctx context.Context, c *client, now *T) error
	// adopt fills in what an import has to know. It is nil if that is the id.
	adopt func(id string, now *T) error
	fixed bool // it cannot be imported

	client *client
}

// warning is an error that does not undo what was done.
type warning struct{ title, detail string }

func (w *warning) Error() string { return w.title }

// report tells whether to go on.
func report(diags *diag.Diagnostics, title string, err error) bool {
	var w *warning
	if errors.As(err, &w) {
		diags.AddWarning(w.title, w.detail)
		return true
	}
	if err != nil {
		diags.AddError(title, err.Error())
	}
	return !diags.HasError()
}

func (m *managed[T]) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + m.name
}

func (m *managed[T]) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: m.description, Attributes: m.attributes}
}

func (m *managed[T]) ConfigValidators(context.Context) []resource.ConfigValidator {
	return m.validators
}

func (m *managed[T]) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	m.client = configured(req.ProviderData, &resp.Diagnostics)
}

func (m *managed[T]) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var config, now T
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &now)...)
	if resp.Diagnostics.HasError() || !report(&resp.Diagnostics, "Could not create the "+m.name, m.create(ctx, m.client, &config, &now)) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, now)...)
}

func (m *managed[T]) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var now T
	resp.Diagnostics.Append(req.State.Get(ctx, &now)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := m.read(ctx, m.client, &now)
	if gone(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if report(&resp.Diagnostics, "Could not read the "+m.name, err) {
		resp.Diagnostics.Append(resp.State.Set(ctx, now)...)
	}
}

func (m *managed[T]) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var config, before, now T
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &before)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &now)...)
	if resp.Diagnostics.HasError() || !report(&resp.Diagnostics, "Could not change the "+m.name, m.update(ctx, m.client, &config, &before, &now)) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, now)...)
}

func (m *managed[T]) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var now T
	resp.Diagnostics.Append(req.State.Get(ctx, &now)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := m.remove(ctx, m.client, &now); !gone(err) {
		report(&resp.Diagnostics, "Could not remove the "+m.name, err)
	}
}

func (m *managed[T]) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if m.fixed {
		resp.Diagnostics.AddError("This cannot be imported", "Read a "+m.name+" that exists already with a data source instead.")
		return
	}
	if m.adopt == nil {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
		return
	}
	var now T
	if report(&resp.Diagnostics, "Could not import the "+m.name, m.adopt(req.ID, &now)) {
		resp.Diagnostics.Append(resp.State.Set(ctx, now)...)
	}
}

func identifier() schema.Attribute {
	return schema.StringAttribute{
		Computed: true, MarkdownDescription: "ID in ClusterFuck CLM.",
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

// texts of a list or set that is not null or unknown.
func values(ctx context.Context, from interface {
	ElementsAs(context.Context, any, bool) diag.Diagnostics
}) ([]string, error) {
	out := []string{}
	if diags := from.ElementsAs(ctx, &out, false); diags.HasError() {
		return nil, errors.New(diags[0].Detail())
	}
	return out, nil
}

// optional is null for an empty text.
func optional(s *string) types.String {
	if s == nil || *s == "" {
		return types.StringNull()
	}
	return types.StringValue(*s)
}
