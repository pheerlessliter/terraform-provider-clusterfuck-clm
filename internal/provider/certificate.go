package provider

import (
	"context"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// certificateSource is one certificate and everywhere it has been seen.
type certificateSource struct{ client *client }

type certificateDetail struct {
	certificate
	Subject            string     `json:"subject" tfsdk:"subject"`
	SignatureAlgorithm string     `json:"signatureAlgorithm" tfsdk:"signature_algorithm"`
	PEM                string     `json:"pem" tfsdk:"pem"`
	RevokedAt          *string    `json:"revokedAt" tfsdk:"revoked_at"`
	Sightings          []sighting `json:"sightings" tfsdk:"sightings"`
}

type sighting struct {
	Source      string  `json:"source" tfsdk:"source"`
	Integration *string `json:"integration" tfsdk:"integration"`
	Location    *string `json:"location" tfsdk:"location"`
	Current     bool    `json:"current" tfsdk:"current"`
	InUse       bool    `json:"inUse" tfsdk:"in_use"`
	FirstSeen   string  `json:"firstSeen" tfsdk:"first_seen"`
	LastSeen    string  `json:"lastSeen" tfsdk:"last_seen"`
}

func (*certificateSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_certificate"
}

func (*certificateSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	a := certificateAttributes()
	a["id"] = schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "ID in ClusterFuck CLM. Set this or `sha256`."}
	a["sha256"] = schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Fingerprint in hex. Set this or `id`."}
	a["subject"] = text("Full subject.")
	a["signature_algorithm"] = text("How it is signed.")
	a["pem"] = text("The certificate as PEM. It holds no private key.")
	a["revoked_at"] = text("When it was revoked. Null if it was not." + instant)
	a["sightings"] = many("Everywhere it has been seen.", attributes{
		"source":      text("`scan`, `import` or `integration`."),
		"integration": text("Name of the integration that reported it."),
		"location":    text("Hostname that was checked, or name of the deployment."),
		"current":     yes("False once a later check no longer finds it there."),
		"in_use":      yes("False if a platform only stores it."),
		"first_seen":  text("When it was first seen there." + instant),
		"last_seen":   text("When it was last seen there." + instant),
	})
	resp.Schema = schema.Schema{MarkdownDescription: "One certificate and everywhere it has been seen.", Attributes: a}
}

func (*certificateSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("sha256"))}
}

func (s *certificateSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	s.client = configured(req.ProviderData, &resp.Diagnostics)
}

func (s *certificateSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id, sha256 types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("sha256"), &sha256)...)
	if resp.Diagnostics.HasError() {
		return
	}
	find := id.ValueString()
	if find == "" {
		// Accept what openssl prints: AB:CD:…
		fingerprint := strings.ToLower(strings.ReplaceAll(sha256.ValueString(), ":", ""))
		found, err := pages[certificate](ctx, s.client, "/certificates", url.Values{"q": {fingerprint}})
		if err != nil {
			resp.Diagnostics.AddError("Could not look for the certificate", err.Error())
			return
		}
		for _, c := range found {
			if c.SHA256 == fingerprint {
				find = c.ID
			}
		}
		if find == "" {
			resp.Diagnostics.AddAttributeError(path.Root("sha256"), "No such certificate", "No certificate in the inventory has this fingerprint.")
			return
		}
	}
	var answer struct {
		Certificate certificate
		certificateDetail
	}
	if err := s.client.get(ctx, "/certificates/"+url.PathEscape(find), nil, &answer); err != nil {
		resp.Diagnostics.AddError("Could not read the certificate", err.Error())
		return
	}
	detail := answer.certificateDetail
	detail.certificate = answer.Certificate
	if !sha256.IsNull() {
		detail.SHA256 = sha256.ValueString() // Terraform wants back what it was given
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, detail)...)
}
