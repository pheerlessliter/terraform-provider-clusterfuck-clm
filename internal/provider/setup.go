package provider

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// trimmed refuses what the app would quietly change.
var trimmed = stringvalidator.RegexMatches(regexp.MustCompile(`^\S(.*\S)?$`), "must not be empty or start or end with a space")

func notThere(what string) error { return &refusal{http.StatusNotFound, "There is no such " + what} }

type teamState struct {
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	MemberIDs types.Set    `tfsdk:"member_ids"`
	SSOGroup  types.String `tfsdk:"sso_group"`
}

type teamAnswer struct {
	ID       string
	Name     string
	SSOGroup *string
	Members  []struct {
		ID       string
		ViaGroup bool
	}
}

func (t *teamState) fill(a teamAnswer) {
	ids := []attr.Value{}
	for _, m := range a.Members {
		if !m.ViaGroup {
			ids = append(ids, types.StringValue(m.ID))
		}
	}
	*t = teamState{types.StringValue(a.ID), types.StringValue(a.Name), types.SetValueMust(types.StringType, ids), optional(a.SSOGroup)}
}

func teamResource() resource.Resource {
	save := func(ctx context.Context, c *client, method, path string, t *teamState) error {
		members, err := values(ctx, t.MemberIDs)
		if err != nil {
			return err
		}
		var a teamAnswer
		err = c.do(ctx, method, path, map[string]any{"name": t.Name.ValueString(), "memberIds": members, "ssoGroup": t.SSOGroup.ValueStringPointer()}, &a)
		if err == nil {
			t.ID = types.StringValue(a.ID)
		}
		return err
	}
	return &managed[teamState]{
		name:        "team",
		description: "A team that owns certificates. Needs a token of an admin. It cannot be removed while it owns certificates.",
		attributes: settings{
			"id":   identifier(),
			"name": schema.StringAttribute{Required: true, Validators: []validator.String{trimmed}, MarkdownDescription: "Name of the team."},
			"member_ids": schema.SetAttribute{
				Optional: true, Computed: true, ElementType: types.StringType, Default: setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{})),
				MarkdownDescription: "IDs of its people. Those who are only in it through `sso_group` are left out.",
			},
			"sso_group": schema.StringAttribute{Optional: true, Validators: []validator.String{trimmed}, MarkdownDescription: "Single sign-on group whose people are also members."},
		},
		create: func(ctx context.Context, c *client, _, now *teamState) error {
			return save(ctx, c, http.MethodPost, "/teams", now)
		},
		update: func(ctx context.Context, c *client, _, _, now *teamState) error {
			return save(ctx, c, http.MethodPut, "/teams/"+url.PathEscape(now.ID.ValueString()), now)
		},
		read: func(ctx context.Context, c *client, now *teamState) error {
			var all []teamAnswer
			if err := c.get(ctx, "/teams", nil, &all); err != nil {
				return err
			}
			for _, a := range all {
				if a.ID == now.ID.ValueString() {
					now.fill(a)
					return nil
				}
			}
			return notThere("team")
		},
		remove: func(ctx context.Context, c *client, now *teamState) error {
			return c.do(ctx, http.MethodDelete, "/teams/"+url.PathEscape(now.ID.ValueString()), nil, nil)
		},
	}
}

type workflowState struct {
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Automatic    types.Bool   `tfsdk:"automatic"`
	StartDays    types.Int64  `tfsdk:"start_days"`
	SecondPerson types.Bool   `tfsdk:"second_person"`
	GoesLive     types.Bool   `tfsdk:"goes_live"`
	LiveHours    *liveHours   `tfsdk:"live_hours"`
	AdminOnly    types.Bool   `tfsdk:"admin_only"`
	IsDefault    types.Bool   `tfsdk:"is_default"`
}

type liveHours struct {
	Days []string `tfsdk:"days"`
	From string   `tfsdk:"from"`
	To   string   `tfsdk:"to"`
	Zone string   `tfsdk:"zone"`
}

type workflowAnswer struct {
	ID           string       `json:"id,omitempty"`
	Name         string       `json:"name"`
	Automatic    bool         `json:"automatic"`
	StartDays    *int64       `json:"startDays"`
	SecondPerson bool         `json:"secondPerson"`
	GoesLive     bool         `json:"goesLive"`
	LiveHours    *hoursAnswer `json:"liveHours"`
	AdminOnly    bool         `json:"adminOnly"`
	IsDefault    bool         `json:"isDefault"`
}

type hoursAnswer struct {
	Days []int  `json:"days"`
	From string `json:"from"`
	To   string `json:"to"`
	Zone string `json:"zone"`
}

var weekdays = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}

func (w *workflowState) fill(a workflowAnswer) {
	*w = workflowState{
		types.StringValue(a.ID), types.StringValue(a.Name), types.BoolValue(a.Automatic), types.Int64PointerValue(a.StartDays), types.BoolValue(a.SecondPerson),
		types.BoolValue(a.GoesLive), nil, types.BoolValue(a.AdminOnly), types.BoolValue(a.IsDefault),
	}
	if h := a.LiveHours; h != nil {
		w.LiveHours = &liveHours{nil, h.From, h.To, h.Zone}
		for _, d := range h.Days {
			w.LiveHours.Days = append(w.LiveHours.Days, weekdays[d%7])
		}
	}
}

func (w *workflowState) input() workflowAnswer {
	a := workflowAnswer{
		Name: w.Name.ValueString(), Automatic: w.Automatic.ValueBool(), StartDays: w.StartDays.ValueInt64Pointer(), SecondPerson: w.SecondPerson.ValueBool(),
		GoesLive: w.GoesLive.ValueBool(), AdminOnly: w.AdminOnly.ValueBool(),
	}
	if h := w.LiveHours; h != nil {
		a.LiveHours = &hoursAnswer{nil, h.From, h.To, h.Zone}
		for _, d := range h.Days {
			a.LiveHours.Days = append(a.LiveHours.Days, slices.Index(weekdays, d))
		}
		slices.Sort(a.LiveHours.Days)
	}
	return a
}

func findWorkflow(ctx context.Context, c *client, id string) (workflowAnswer, error) {
	var all []workflowAnswer
	if err := c.get(ctx, "/workflows", nil, &all); err != nil {
		return workflowAnswer{}, err
	}
	for _, a := range all {
		if a.ID == id {
			return a, nil
		}
	}
	return workflowAnswer{}, notThere("workflow")
}

func workflowResource() resource.Resource {
	off := func(description string) schema.Attribute {
		return schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), MarkdownDescription: description + " Defaults to false."}
	}
	clock := func(description string) schema.Attribute {
		return schema.StringAttribute{Required: true, MarkdownDescription: description,
			Validators: []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`), "must look like 22:00")}}
	}
	return &managed[workflowState]{
		name: "workflow",
		description: "A way to renew certificates. Needs a token of an admin. Changes apply to renewals that are under way too. " +
			"It cannot be removed while certificates use it.",
		attributes: settings{
			"id":        identifier(),
			"name":      schema.StringAttribute{Required: true, Validators: []validator.String{trimmed}, MarkdownDescription: "Name of the workflow."},
			"automatic": off("Whether renewals start by themselves."),
			"start_days": schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64validator.Between(1, 90)},
				MarkdownDescription: "How many days before the end they start, but never before half of the certificate's life is over. Only with `automatic`. The app decides if left out."},
			"second_person": off("Whether someone else has to approve each renewal, even if your team owns the certificate."),
			"goes_live":     off("Whether new certificates go live without asking first. A warning still asks."),
			"live_hours": schema.SingleNestedAttribute{Optional: true, MarkdownDescription: "The only hours for going live. Any time if left out.", Attributes: settings{
				"days": schema.SetAttribute{Required: true, ElementType: types.StringType, MarkdownDescription: "The days on which the hours begin, such as `saturday`.",
					Validators: []validator.Set{setvalidator.SizeAtLeast(1), setvalidator.ValueStringsAre(stringvalidator.OneOf(weekdays...))}},
				"from": clock("Such as `22:00`."),
				"to":   clock("Such as `04:00`. On the next day, if it is not after `from`."),
				"zone": schema.StringAttribute{Required: true, MarkdownDescription: "Time zone, such as `Europe/Berlin`."},
			}},
			"admin_only": off("Whether only admins can put certificates in or take them out."),
			"is_default": schema.BoolAttribute{Computed: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "Whether it is for certificates without a workflow of their own. Choose that one in the app."},
		},
		validators: []resource.ConfigValidator{onlyAutomatic{}},
		create: func(ctx context.Context, c *client, _, now *workflowState) error {
			var a workflowAnswer
			err := c.do(ctx, http.MethodPost, "/workflows", now.input(), &a)
			now.ID, now.IsDefault = types.StringValue(a.ID), types.BoolValue(a.IsDefault)
			return err
		},
		update: func(ctx context.Context, c *client, _, _, now *workflowState) error {
			// Someone may have made it the default since the plan.
			is, err := findWorkflow(ctx, c, now.ID.ValueString())
			if err != nil {
				return err
			}
			in := now.input()
			in.IsDefault = is.IsDefault
			return c.do(ctx, http.MethodPut, "/workflows/"+url.PathEscape(now.ID.ValueString()), in, nil)
		},
		read: func(ctx context.Context, c *client, now *workflowState) error {
			a, err := findWorkflow(ctx, c, now.ID.ValueString())
			if err == nil {
				now.fill(a)
			}
			return err
		},
		remove: func(ctx context.Context, c *client, now *workflowState) error {
			return c.do(ctx, http.MethodDelete, "/workflows/"+url.PathEscape(now.ID.ValueString()), nil, nil)
		},
	}
}

// onlyAutomatic refuses days that the app would drop.
type onlyAutomatic struct{}

func (onlyAutomatic) Description(context.Context) string {
	return "start_days needs automatic to be true"
}
func (v onlyAutomatic) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v onlyAutomatic) ValidateResource(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var days types.Int64
	var automatic types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("start_days"), &days)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("automatic"), &automatic)...)
	if !days.IsNull() && !automatic.IsUnknown() && !automatic.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("start_days"), "It does not start by itself", v.Description(ctx))
	}
}

type locationState struct {
	ID   types.String `tfsdk:"id"`
	Host types.String `tfsdk:"host"`
	Port types.Int64  `tfsdk:"port"`
}

func (l *locationState) endpoint() string {
	return net.JoinHostPort(l.Host.ValueString(), strconv.FormatInt(l.Port.ValueInt64(), 10))
}

func findLocation(ctx context.Context, c *client, l *locationState) error {
	found, err := pages[location](ctx, c, "/locations", url.Values{"q": {l.Host.ValueString()}})
	if err != nil {
		return err
	}
	for _, f := range found {
		if f.Host == l.Host.ValueString() && f.Port == l.Port.ValueInt64() {
			l.ID = types.StringValue(f.ID)
			return nil
		}
	}
	return notThere("hostname")
}

func locationResource() resource.Resource {
	return &managed[locationState]{
		name:        "location",
		description: "A hostname that the app checks by connecting to it. Import one that exists already as `host:port`.",
		attributes: settings{
			"id": identifier(),
			"host": schema.StringAttribute{Required: true, MarkdownDescription: "Hostname or IP address, in lowercase.",
				Validators:    []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z0-9_:]([a-z0-9_.:-]*[a-z0-9_:])?$`), "must be a hostname or IP address in lowercase, without a port")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"port": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(443), MarkdownDescription: "Port. Defaults to 443.",
				Validators:    []validator.Int64{int64validator.Between(1, 65535)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}},
		},
		create: func(ctx context.Context, c *client, _, now *locationState) error {
			var done struct{ Added int }
			if err := c.do(ctx, http.MethodPost, "/locations", map[string]any{"endpoints": []string{now.endpoint()}}, &done); err != nil {
				return err
			}
			if done.Added == 0 {
				return fmt.Errorf("%s is checked already. Bring it into Terraform with: terraform import ADDRESS %[1]s", now.endpoint())
			}
			return findLocation(ctx, c, now)
		},
		read: findLocation,
		update: func(context.Context, *client, *locationState, *locationState, *locationState) error {
			return errors.New("a hostname cannot be changed")
		},
		remove: func(ctx context.Context, c *client, now *locationState) error {
			return c.do(ctx, http.MethodDelete, "/locations/"+url.PathEscape(now.ID.ValueString()), nil, nil)
		},
		adopt: func(id string, now *locationState) error {
			host, port, err := net.SplitHostPort(id)
			number, err2 := strconv.ParseInt(port, 10, 64)
			if err != nil || err2 != nil {
				return fmt.Errorf("%q does not look like www.example.com:443", id)
			}
			now.Host, now.Port = types.StringValue(host), types.Int64Value(number)
			return nil
		},
	}
}

type integrationState struct {
	ID             types.String `tfsdk:"id"`
	Kind           types.String `tfsdk:"kind"`
	Name           types.String `tfsdk:"name"`
	Enabled        types.Bool   `tfsdk:"enabled"`
	SyncMinutes    types.Int64  `tfsdk:"sync_minutes"`
	Settings       types.Map    `tfsdk:"settings"`
	Secrets        types.Map    `tfsdk:"secrets_wo"`
	SecretsVersion types.Int64  `tfsdk:"secrets_wo_version"`
}

func integrationResource() resource.Resource {
	// all joins the settings with the secrets, which only config has.
	all := func(ctx context.Context, config, now *integrationState, secret bool) (map[string]string, error) {
		out := map[string]string{}
		// Reading a null map would make out nil.
		if !now.Settings.IsNull() {
			if diags := now.Settings.ElementsAs(ctx, &out, false); diags.HasError() {
				return nil, errors.New(diags[0].Detail())
			}
		}
		if secret && !config.Secrets.IsNull() {
			secrets := map[string]string{}
			if diags := config.Secrets.ElementsAs(ctx, &secrets, false); diags.HasError() {
				return nil, errors.New("a secret has no value")
			}
			maps.Copy(out, secrets)
		}
		return out, nil
	}
	return &managed[integrationState]{
		name: "integration",
		description: "A connected system. Needs a token of an admin. The data source `clm_integrations` tells how its syncs go. " +
			"Removing it deletes its credentials and keeps the certificates that it found.",
		attributes: settings{
			"id": identifier(),
			"kind": schema.StringAttribute{Required: true, MarkdownDescription: "Such as `hydrantid`, `akamai` or `slack`. `GET /api/v1/integration-kinds` lists them with their settings.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"name":    schema.StringAttribute{Required: true, Validators: []validator.String{trimmed}, MarkdownDescription: "Name of the integration."},
			"enabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), MarkdownDescription: "Whether it syncs. Defaults to true. A new one always starts with a sync."},
			"sync_minutes": schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64validator.Between(5, 43200)},
				MarkdownDescription: "Minutes between syncs, or between messages if it sends alerts. From 5 to 43200, which is 30 days. The app decides if left out."},
			"settings": schema.MapAttribute{Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Settings that are not secret. Those that you leave out get their default, and are not watched for changes made in the app."},
			"secrets_wo": schema.MapAttribute{Optional: true, WriteOnly: true, Sensitive: true, ElementType: types.StringType,
				MarkdownDescription: "Secret settings. They never get into the state, so change `secrets_wo_version` along with them. Needs Terraform 1.11."},
			"secrets_wo_version": schema.Int64Attribute{Optional: true, MarkdownDescription: "Any number. The secrets are only sent for a new integration, and when this changes."},
		},
		create: func(ctx context.Context, c *client, config, now *integrationState) error {
			in, err := all(ctx, config, now, true)
			if err != nil {
				return err
			}
			var a integration
			if err := c.do(ctx, http.MethodPost, "/integrations", map[string]any{"kind": now.Kind.ValueString(), "name": now.Name.ValueString(), "settings": in, "syncMinutes": now.SyncMinutes.ValueInt64Pointer()}, &a); err != nil {
				return err
			}
			now.ID = types.StringValue(a.ID)
			if now.Enabled.ValueBool() {
				return nil
			}
			// Secrets that are left out stay as they are.
			if in, err = all(ctx, config, now, false); err != nil {
				return err
			}
			if err := c.do(ctx, http.MethodPut, "/integrations/"+url.PathEscape(a.ID), map[string]any{"name": a.Name, "enabled": false, "settings": in, "syncMinutes": now.SyncMinutes.ValueInt64Pointer()}, nil); err != nil {
				now.Enabled = types.BoolValue(true)
				return &warning{"The integration is still on", "It was created, but could not be turned off: " + err.Error() + ". The next apply tries again."}
			}
			return nil
		},
		update: func(ctx context.Context, c *client, config, before, now *integrationState) error {
			in, err := all(ctx, config, now, !before.SecretsVersion.Equal(now.SecretsVersion))
			if err != nil {
				return err
			}
			return c.do(ctx, http.MethodPut, "/integrations/"+url.PathEscape(now.ID.ValueString()),
				map[string]any{"name": now.Name.ValueString(), "enabled": now.Enabled.ValueBool(), "settings": in, "syncMinutes": now.SyncMinutes.ValueInt64Pointer()}, nil)
		},
		read: func(ctx context.Context, c *client, now *integrationState) error {
			var found []integration
			if err := c.get(ctx, "/integrations", nil, &found); err != nil {
				return err
			}
			for _, a := range found {
				if a.ID != now.ID.ValueString() {
					continue
				}
				imported := now.Kind.IsNull()
				watched, err := all(ctx, now, now, false)
				if err != nil {
					return err
				}
				changed := map[string]attr.Value{}
				for name, value := range a.Settings {
					was, ok := watched[name]
					if ok && strings.TrimSpace(was) == value {
						value = was
					}
					if ok || imported && value != "" {
						changed[name] = types.StringValue(value)
					}
				}
				if !now.Settings.IsNull() || imported {
					now.Settings = types.MapValueMust(types.StringType, changed)
				}
				now.Kind, now.Name, now.Enabled = types.StringValue(a.Kind), types.StringValue(a.Name), types.BoolValue(a.Enabled)
				now.SyncMinutes = types.Int64PointerValue(a.SyncMinutes)
				return nil
			}
			return notThere("integration")
		},
		remove: func(ctx context.Context, c *client, now *integrationState) error {
			return c.do(ctx, http.MethodDelete, "/integrations/"+url.PathEscape(now.ID.ValueString()), nil, nil)
		},
	}
}
