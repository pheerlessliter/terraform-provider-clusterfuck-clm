package provider

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type attributes = map[string]schema.Attribute

// list is a data source for one list of the API. T holds an item, with json
// tags for the API and tfsdk tags for Terraform.
type list[T any] struct {
	name        string // also the path in the API, and the attribute with the items
	description string
	filters     []filter
	item        attributes
	whole       bool // the API answers with everything at once, not in pages

	client *client
}

type filter struct {
	name, query string
	attribute   schema.Attribute
}

func (l *list[T]) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + l.name
}

func (l *list[T]) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: l.description, Attributes: attributes{l.name: many("Everything that matches.", l.item)}}
	for _, f := range l.filters {
		resp.Schema.Attributes[f.name] = f.attribute
	}
}

func (l *list[T]) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	l.client = configured(req, &resp.Diagnostics)
}

func (l *list[T]) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	query := url.Values{}
	for _, f := range l.filters {
		var v attr.Value
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(f.name), &v)...)
		switch v := v.(type) {
		case types.String:
			if v.ValueString() != "" {
				query.Set(f.query, v.ValueString())
			}
		case types.Bool:
			if v.ValueBool() {
				query.Set(f.query, "true")
			}
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	var items []T
	var err error
	if l.whole {
		err = l.client.get(ctx, "/"+l.name, query, &items)
	} else {
		items, err = pages[T](ctx, l.client, "/"+l.name, query)
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read the "+l.name, err.Error())
		return
	}
	resp.State.Raw = req.Config.Raw
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(l.name), items)...)
}

// configured returns nil while Terraform only validates.
func configured(req datasource.ConfigureRequest, diags *diag.Diagnostics) *client {
	if req.ProviderData == nil {
		return nil
	}
	c, ok := req.ProviderData.(*client)
	if !ok {
		diags.AddError("Provider bug", fmt.Sprintf("Unexpected provider data %T", req.ProviderData))
	}
	return c
}

func text(description string) schema.Attribute {
	return schema.StringAttribute{Computed: true, MarkdownDescription: description}
}

func number(description string) schema.Attribute {
	return schema.Int64Attribute{Computed: true, MarkdownDescription: description}
}

func yes(description string) schema.Attribute {
	return schema.BoolAttribute{Computed: true, MarkdownDescription: description}
}

func texts(description string) schema.Attribute {
	return schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: description}
}

func one(description string, of attributes) schema.Attribute {
	return schema.SingleNestedAttribute{Computed: true, MarkdownDescription: description, Attributes: of}
}

func many(description string, of attributes) schema.Attribute {
	return schema.ListNestedAttribute{Computed: true, MarkdownDescription: description, NestedObject: schema.NestedAttributeObject{Attributes: of}}
}
