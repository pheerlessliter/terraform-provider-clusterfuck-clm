package provider

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	source "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// How long an apply waits for the CA, and how often it looks.
var issueWait, issuePoll = 10 * time.Minute, 5 * time.Second

type certificateState struct {
	ID            types.String `tfsdk:"id"`
	IntegrationID types.String `tfsdk:"integration_id"`
	ProfileID     types.String `tfsdk:"profile_id"`
	OwnerTeamID   types.String `tfsdk:"owner_team_id"`
	Names         types.List   `tfsdk:"names"`
	KeyType       types.String `tfsdk:"key_type"`
	CSR           types.String `tfsdk:"csr"`
	Fields        types.Map    `tfsdk:"fields"`
	WorkflowID    types.String `tfsdk:"workflow_id"`
	CertificateID types.String `tfsdk:"certificate_id"`
	PEM           types.String `tfsdk:"pem"`
	NotAfter      types.String `tfsdk:"not_after"`
}

type requestAnswer struct {
	ID            string
	Status        string
	Detail        string
	CertificateID *string
}

func readRequest(ctx context.Context, c *client, id string) (r requestAnswer, err error) {
	return r, c.get(ctx, "/certificate-requests/"+url.PathEscape(id), nil, &r)
}

// ended tells that a request will never lead to a certificate.
func (r requestAnswer) ended() bool { return r.Status == "failed" || r.Status == "rejected" }

// refresh reads the newest certificate, because renewals replace it.
func (s *certificateState) refresh(ctx context.Context, c *client, id string) error {
	seen := map[string]bool{}
	for {
		var a struct {
			Certificate certificate
			PEM         string
			Renewal     struct {
				NewerID  *string
				Workflow struct{ ID string }
			}
		}
		if err := c.get(ctx, "/certificates/"+url.PathEscape(id), nil, &a); err != nil {
			return err
		}
		seen[id] = true
		if newer := a.Renewal.NewerID; newer != nil && !seen[*newer] {
			id = *newer
			continue
		}
		s.CertificateID, s.PEM, s.NotAfter = types.StringValue(id), types.StringValue(a.PEM), types.StringValue(a.Certificate.NotAfter)
		s.OwnerTeamID = types.StringNull()
		if a.Certificate.Owner != nil {
			s.OwnerTeamID = types.StringValue(a.Certificate.Owner.ID)
		}
		if !s.WorkflowID.IsNull() {
			s.WorkflowID = types.StringValue(a.Renewal.Workflow.ID)
		}
		return nil
	}
}

func createCertificate(ctx context.Context, c *client, _, now *certificateState) error {
	in := map[string]any{"integrationId": now.IntegrationID.ValueString(), "profileId": now.ProfileID.ValueString(), "ownerTeamId": now.OwnerTeamID.ValueString()}
	for name, v := range map[string]types.String{"csr": now.CSR, "keyType": now.KeyType, "workflowId": now.WorkflowID} {
		if !v.IsNull() {
			in[name] = v.ValueString()
		}
	}
	if !now.Names.IsNull() {
		names, err := values(ctx, now.Names)
		if err != nil {
			return err
		}
		in["names"] = names
	}
	if !now.Fields.IsNull() {
		fields := map[string]string{}
		if diags := now.Fields.ElementsAs(ctx, &fields, false); diags.HasError() {
			return errors.New(diags[0].Detail())
		}
		in["fields"] = fields
	}

	// With the same key, asking again never leads to a second certificate.
	key := rand.Text()
	var r requestAnswer
	send := func() error {
		return c.do(ctx, http.MethodPost, "/certificate-requests", in, &r, "Idempotency-Key", key)
	}
	err := send()
	var no *refusal
	if err != nil && !errors.As(err, &no) {
		err = send()
	}
	if err != nil {
		return err
	}
	now.ID, now.CertificateID, now.PEM, now.NotAfter = types.StringValue(r.ID), types.StringNull(), types.StringNull(), types.StringNull()

	deadline := time.Now().Add(issueWait)
	for r.CertificateID == nil && !r.ended() && time.Now().Before(deadline) && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-time.After(issuePoll):
		}
		// An error may pass, and the request is on its way anyway.
		if next, err := readRequest(ctx, c, r.ID); err == nil {
			r = next
		}
	}
	if r.ended() {
		return fmt.Errorf("the request %s: %s", r.Status, r.Detail)
	}
	// From here on, an error would make Terraform ask for another certificate.
	if r.CertificateID == nil {
		return &warning{"The certificate is not issued yet", "The CA has the request. " + r.Detail + " Its certificate shows after a later plan or apply."}
	}
	owner, workflow := now.OwnerTeamID, now.WorkflowID
	if err := now.refresh(ctx, c, *r.CertificateID); err != nil {
		now.CertificateID = types.StringValue(*r.CertificateID)
		err = &warning{"The new certificate could not be read", err.Error() + ". The next plan tries again."}
		now.OwnerTeamID, now.WorkflowID = owner, workflow
		return err
	}
	now.OwnerTeamID, now.WorkflowID = owner, workflow // as Terraform planned
	return nil
}

func readCertificate(ctx context.Context, c *client, now *certificateState) error {
	id := now.CertificateID.ValueString()
	if id == "" {
		r, err := readRequest(ctx, c, now.ID.ValueString())
		if err != nil {
			return err
		}
		if r.ended() {
			return notThere("certificate") // so that Terraform plans a new one
		}
		if r.CertificateID == nil {
			return nil
		}
		id = *r.CertificateID
	}
	return now.refresh(ctx, c, id)
}

func updateCertificate(ctx context.Context, c *client, _, before, now *certificateState) error {
	latest := *before
	if err := readCertificate(ctx, c, &latest); err != nil {
		return err
	}
	if latest.CertificateID.IsNull() {
		return errors.New("the certificate is not issued yet, so nothing about it can be changed")
	}
	now.CertificateID, now.PEM, now.NotAfter = latest.CertificateID, latest.PEM, latest.NotAfter
	at := "/certificates/" + url.PathEscape(latest.CertificateID.ValueString())
	// The workflow goes first, because the owner that is handing it over may
	// not change it afterwards.
	if !now.WorkflowID.IsNull() && !now.WorkflowID.Equal(before.WorkflowID) {
		if err := c.do(ctx, http.MethodPut, at+"/workflow", map[string]any{"workflowId": now.WorkflowID.ValueString()}, nil); err != nil {
			return err
		}
	}
	if !now.OwnerTeamID.Equal(before.OwnerTeamID) {
		return c.do(ctx, http.MethodPut, at+"/owner", map[string]any{"teamId": now.OwnerTeamID.ValueString()}, nil)
	}
	return nil
}

func certificateResource() resource.Resource {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	computed := func(description string) schema.Attribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: description}
	}
	return &managed[certificateState]{
		name: "certificate",
		description: "Requests a certificate from a CA. The app renews it later, by the rules of its workflow, and this resource follows along. " +
			"A change to what is in it requests a new one. Removing it here only makes Terraform forget it: the certificate stays valid and in the inventory.",
		attributes: settings{
			"id":             identifier(),
			"integration_id": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "ID of the integration with the CA. It must allow requests."},
			"profile_id":     schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "Kind of certificate, from the data source `clm_profiles`."},
			"owner_team_id":  schema.StringAttribute{Required: true, MarkdownDescription: "ID of the team that owns it."},
			"names": schema.ListAttribute{Optional: true, ElementType: types.StringType, PlanModifiers: []planmodifier.List{listplanmodifier.RequiresReplace()},
				MarkdownDescription: "Hostnames, the main one first. Set this or `csr`."},
			"key_type": schema.StringAttribute{Optional: true, PlanModifiers: replace, MarkdownDescription: "`ECDSA P-256`, `ECDSA P-384`, `RSA 2048`, `RSA 3072` or `RSA 4096`. Defaults to `ECDSA P-256`. Only with `names`.",
				Validators: []validator.String{stringvalidator.OneOf("ECDSA P-256", "ECDSA P-384", "RSA 2048", "RSA 3072", "RSA 4096"), stringvalidator.ConflictsWith(path.MatchRoot("csr"))}},
			"csr": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				MarkdownDescription: "Signing request as PEM, if you keep the private key. Without it, the app makes and keeps the key, and the owning team downloads it there. Terraform never sees it."},
			"fields": schema.MapAttribute{Optional: true, ElementType: types.StringType, PlanModifiers: []planmodifier.Map{mapplanmodifier.RequiresReplace()},
				MarkdownDescription: "What else the CA needs for this profile, by name."},
			"workflow_id":    schema.StringAttribute{Optional: true, MarkdownDescription: "ID of the workflow for its renewals. If left out, it starts with the default one and changes in the app are left alone."},
			"certificate_id": computed("ID of the current certificate. Changes with each renewal. Null until the CA has issued it."),
			"pem":            computed("The current certificate as PEM, without its chain."),
			"not_after":      computed("When the current certificate ends." + instant),
		},
		validators: []resource.ConfigValidator{resourcevalidator.ExactlyOneOf(path.MatchRoot("names"), path.MatchRoot("csr"))},
		create:     createCertificate,
		read:       readCertificate,
		update:     updateCertificate,
		remove: func(_ context.Context, _ *client, now *certificateState) error {
			return &warning{"The certificate is still there", "Terraform forgets it, but it stays valid until it ends, and the app may still renew it."}
		},
		fixed: true,
	}
}

// profilesSource is what can be requested from a CA.
type profilesSource struct{ client *client }

type profile struct {
	ID     string `json:"id" tfsdk:"id"`
	Name   string `json:"name" tfsdk:"name"`
	Fields []struct {
		Name     string   `json:"name" tfsdk:"name"`
		Label    string   `json:"label" tfsdk:"label"`
		Options  []string `json:"options" tfsdk:"options"`
		Required bool     `json:"required" tfsdk:"required"`
	} `json:"fields" tfsdk:"fields"`
}

func (*profilesSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_profiles"
}

func (*profilesSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = source.Schema{MarkdownDescription: "What can be requested from a CA. Needs a token of a member, and asks the CA each time.", Attributes: attributes{
		"integration_id": source.StringAttribute{Required: true, MarkdownDescription: "ID of an integration that allows requests."},
		"profiles": many("Everything that the CA offers.", attributes{
			"id":   text("For `profile_id` of a `clm_certificate`."),
			"name": text("What the CA calls it."),
			"fields": many("What else the CA needs, for `fields` of a `clm_certificate`.", attributes{
				"name": text("Name to use."), "label": text("What it means."), "options": texts("The only values allowed, if there are any."), "required": yes("Whether it is needed."),
			}),
		}),
	}}
}

func (s *profilesSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	s.client = configured(req.ProviderData, &resp.Diagnostics)
}

func (s *profilesSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("integration_id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var found []profile
	if err := s.client.get(ctx, "/integrations/"+url.PathEscape(id.ValueString())+"/profiles", nil, &found); err != nil {
		resp.Diagnostics.AddError("Could not read the profiles", err.Error())
		return
	}
	resp.State.Raw = req.Config.Raw
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profiles"), found)...)
}
