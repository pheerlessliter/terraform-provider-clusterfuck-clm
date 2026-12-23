package provider

import (
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const instant = " An RFC 3339 time in UTC."

func search(description string) filter {
	return filter{"search", "q", schema.StringAttribute{Optional: true, MarkdownDescription: description}}
}

func only(name, query, description string) filter {
	return filter{name, query, schema.BoolAttribute{Optional: true, MarkdownDescription: description}}
}

func status(description string, values ...string) filter {
	return filter{"status", "status", schema.StringAttribute{
		Optional: true, MarkdownDescription: description,
		Validators: []validator.String{stringvalidator.OneOf(values...)},
	}}
}

type ref struct {
	ID   string `json:"id" tfsdk:"id"`
	Name string `json:"name" tfsdk:"name"`
}

type certificate struct {
	ID            string   `json:"id" tfsdk:"id"`
	SHA256        string   `json:"sha256" tfsdk:"sha256"`
	Name          string   `json:"name" tfsdk:"name"`
	DNSNames      []string `json:"dnsNames" tfsdk:"dns_names"`
	Issuer        string   `json:"issuer" tfsdk:"issuer"`
	Serial        string   `json:"serial" tfsdk:"serial"`
	NotBefore     string   `json:"notBefore" tfsdk:"not_before"`
	NotAfter      string   `json:"notAfter" tfsdk:"not_after"`
	KeyType       string   `json:"keyType" tfsdk:"key_type"`
	Status        string   `json:"status" tfsdk:"status"`
	Owner         *ref     `json:"owner" tfsdk:"owner"`
	LocationCount int64    `json:"locationCount" tfsdk:"location_count"`
	FirstSeen     string   `json:"firstSeen" tfsdk:"first_seen"`
}

func certificateAttributes() attributes {
	return attributes{
		"id":             text("ID in ClusterFuck CLM."),
		"sha256":         text("Fingerprint, in lowercase hex."),
		"name":           text("Common name, or the first DNS name."),
		"dns_names":      texts("Every DNS name it covers."),
		"issuer":         text("Who issued it."),
		"serial":         text("Serial number."),
		"not_before":     text("When it starts." + instant),
		"not_after":      text("When it ends." + instant),
		"key_type":       text("Such as `ECDSA P-256`."),
		"status":         text("`valid`, `expiring`, `expired`, `revoked` or `replaced`."),
		"owner":          one("Team that owns it. Null if nobody does.", attributes{"id": text("ID of the team."), "name": text("Name of the team.")}),
		"location_count": number("How many places serve it now."),
		"first_seen":     text("When the app first saw it." + instant),
	}
}

func certificates() datasource.DataSource {
	return &list[certificate]{
		name:        "certificates",
		description: "Certificates in the inventory, soonest to end first.",
		filters: []filter{
			search("Part of a name, issuer, serial number or fingerprint."),
			status("Only certificates with this status: `valid`, `expiring`, `expired`, `revoked` or `replaced`. "+
				"A certificate is `replaced` once a newer one covers its names and nothing serves it any more.",
				"valid", "expiring", "expired", "revoked", "replaced"),
			{"owner_team_id", "ownerTeamId", schema.StringAttribute{Optional: true, MarkdownDescription: "Only certificates that this team owns."}},
			only("unowned", "unowned", "Only certificates without an owner."),
			only("location_unknown", "locationUnknown", "Only certificates that are not seen anywhere."),
		},
		item: certificateAttributes(),
	}
}

type served struct {
	ID       string `json:"id" tfsdk:"id"`
	Name     string `json:"name" tfsdk:"name"`
	Status   string `json:"status" tfsdk:"status"`
	NotAfter string `json:"notAfter" tfsdk:"not_after"`
}

func servedAttribute() schema.Attribute {
	return many("Certificates that it serves.", attributes{
		"id":        text("ID of the certificate."),
		"name":      text("Common name, or the first DNS name."),
		"status":    text("Status of the certificate."),
		"not_after": text("When it ends." + instant),
	})
}

type location struct {
	ID            string   `json:"id" tfsdk:"id"`
	Host          string   `json:"host" tfsdk:"host"`
	Port          int64    `json:"port" tfsdk:"port"`
	Status        string   `json:"status" tfsdk:"status"`
	Problem       *string  `json:"problem" tfsdk:"problem"`
	LastCheckedAt *string  `json:"lastCheckedAt" tfsdk:"last_checked_at"`
	Certificates  []served `json:"certificates" tfsdk:"certificates"`
}

func locations() datasource.DataSource {
	return &list[location]{
		name:        "locations",
		description: "Hostnames that the app checks by connecting to them.",
		filters:     []filter{search("Part of the hostname."), only("problem", "problem", "Only hostnames with a problem.")},
		item: attributes{
			"id":              text("ID in ClusterFuck CLM."),
			"host":            text("Hostname."),
			"port":            number("Port."),
			"status":          text("`pending`, `ok` or `problem`."),
			"problem":         text("What is wrong. Null if nothing is."),
			"last_checked_at": text("When it was last checked. Null before the first check." + instant),
			"certificates":    servedAttribute(),
		},
	}
}

type deployment struct {
	ID           string   `json:"id" tfsdk:"id"`
	Name         string   `json:"name" tfsdk:"name"`
	Names        []string `json:"names" tfsdk:"names"`
	Place        string   `json:"place" tfsdk:"place"`
	InUse        bool     `json:"inUse" tfsdk:"in_use"`
	Integration  string   `json:"integration" tfsdk:"integration"`
	Problem      bool     `json:"problem" tfsdk:"problem"`
	EndsAt       *string  `json:"endsAt" tfsdk:"ends_at"`
	Renewal      renewal  `json:"renewal" tfsdk:"renewal"`
	Certificates []served `json:"certificates" tfsdk:"certificates"`
}

type renewal struct {
	Automatic bool    `json:"automatic" tfsdk:"automatic"`
	State     string  `json:"state" tfsdk:"state"`
	Detail    string  `json:"detail" tfsdk:"detail"`
	Since     string  `json:"since" tfsdk:"since"`
	StartsAt  *string `json:"startsAt" tfsdk:"starts_at"`
}

func deployments() datasource.DataSource {
	f := only("problem", "problem", "Only deployments that are stuck, or serve an expired or revoked certificate.")
	return &list[deployment]{
		name:        "deployments",
		description: "Where platforms such as Akamai, Cloudflare, Netlify and AWS say they serve certificates, and how their own renewals are going. Problems come first.",
		filters:     []filter{search("Part of a name it covers, or of the integration."), f},
		item: attributes{
			"id":          text("ID in ClusterFuck CLM."),
			"name":        text("Name on the platform."),
			"names":       texts("Every name it covers."),
			"place":       text("Where on the platform."),
			"in_use":      yes("False if the platform only stores the certificate."),
			"integration": text("Name of the integration that reported it."),
			"problem":     yes("Whether it needs attention."),
			"ends_at":     text("When the certificate ends, if the platform does not share the certificate itself." + instant),
			"renewal": one("How the platform's own renewal is going.", attributes{
				"automatic": yes("False if a person has to supply each new certificate."),
				"state":     text("`idle`, `running`, `needs_action` or `failed`."),
				"detail":    text("The platform's own words. Can be empty."),
				"since":     text("When the state or detail last changed." + instant),
				"starts_at": text("When the next renewal starts, if known." + instant),
			}),
			"certificates": servedAttribute(),
		},
	}
}

type domain struct {
	ID          string  `json:"id" tfsdk:"id"`
	Name        string  `json:"name" tfsdk:"name"`
	Integration string  `json:"integration" tfsdk:"integration"`
	Status      string  `json:"status" tfsdk:"status"`
	Method      string  `json:"method" tfsdk:"method"`
	ValidUntil  *string `json:"validUntil" tfsdk:"valid_until"`
	DNS         *dns    `json:"dns" tfsdk:"dns"`
}

type dns struct {
	Zone        string   `json:"zone" tfsdk:"zone"`
	Provider    string   `json:"provider" tfsdk:"provider"`
	Nameservers []string `json:"nameservers" tfsdk:"nameservers"`
	Integration *string  `json:"integration" tfsdk:"integration"`
	Place       *string  `json:"place" tfsdk:"place"`
}

func domains() datasource.DataSource {
	return &list[domain]{
		name:        "domains",
		description: "Domain validations and where the DNS of each domain lives, soonest to end first. A domain appears once for each integration that validates it.",
		filters: []filter{
			search("Part of the domain."),
			status("Only validations with this status: `valid`, `expiring`, `expired` or `pending`.", "valid", "expiring", "expired", "pending"),
		},
		item: attributes{
			"id":          text("ID in ClusterFuck CLM."),
			"name":        text("The domain."),
			"integration": text("Name of the integration whose CA validates it."),
			"status":      text("`valid`, `expiring`, `expired` or `pending`."),
			"method":      text("How the CA validates it."),
			"valid_until": text("When the validation ends, if known." + instant),
			"dns": one("Where its DNS records live. Null until it has been looked up.", attributes{
				"zone":        text("The zone that holds the domain. Empty if it has no public nameservers."),
				"provider":    text("Who runs the nameservers, such as `Route 53`."),
				"nameservers": texts("The nameservers."),
				"integration": text("Name of the integration that hosts the zone, if it is connected."),
				"place":       text("Where in that system, such as the AWS account."),
			}),
		},
	}
}

type zone struct {
	ID          string      `json:"id" tfsdk:"id"`
	Name        string      `json:"name" tfsdk:"name"`
	Integration string      `json:"integration" tfsdk:"integration"`
	Place       string      `json:"place" tfsdk:"place"`
	Status      string      `json:"status" tfsdk:"status"`
	Nameservers []string    `json:"nameservers" tfsdk:"nameservers"`
	Public      *zonePublic `json:"public" tfsdk:"public"`
}

type zonePublic struct {
	Nameservers []string `json:"nameservers" tfsdk:"nameservers"`
	Provider    string   `json:"provider" tfsdk:"provider"`
	CheckedAt   string   `json:"checkedAt" tfsdk:"checked_at"`
}

func zones() datasource.DataSource {
	return &list[zone]{
		name:        "zones",
		description: "Public DNS zones in the connected systems, undelegated ones first. Several systems can have a zone of the same name.",
		filters: []filter{
			search("Part of the zone, the integration, the place in it, or who runs the public nameservers."),
			status("Only zones with this status: `in_use`, `undelegated` (no nameservers are set for the name), "+
				"`elsewhere` (the name has other nameservers) or `unknown`.", "in_use", "undelegated", "elsewhere", "unknown"),
		},
		item: attributes{
			"id":          text("ID in ClusterFuck CLM."),
			"name":        text("The zone."),
			"integration": text("Name of the integration that has the zone."),
			"place":       text("Where in that system, such as the AWS account. Empty if it has only one place."),
			"status":      text("`in_use`, `undelegated`, `elsewhere` or `unknown`."),
			"nameservers": texts("What the system gave the zone. Empty if it does not say."),
			"public": one("What the public DNS says about the name. Null until it has been looked up.", attributes{
				"nameservers": texts("Its nameservers. Empty if it is undelegated."),
				"provider":    text("Who runs them, such as `Route 53`."),
				"checked_at":  text("When this was looked up." + instant),
			}),
		},
	}
}

type team struct {
	ID               string   `json:"id" tfsdk:"id"`
	Name             string   `json:"name" tfsdk:"name"`
	SSOGroup         *string  `json:"ssoGroup" tfsdk:"sso_group"`
	CertificateCount int64    `json:"certificateCount" tfsdk:"certificate_count"`
	Members          []member `json:"members" tfsdk:"members"`
}

type member struct {
	ID          string `json:"id" tfsdk:"id"`
	DisplayName string `json:"displayName" tfsdk:"display_name"`
}

func teams() datasource.DataSource {
	return &list[team]{
		name:        "teams",
		description: "Teams that own certificates.",
		whole:       true,
		item: attributes{
			"id":                text("ID in ClusterFuck CLM."),
			"name":              text("Name of the team."),
			"sso_group":         text("Single sign-on group whose people are also members. Null if there is none."),
			"certificate_count": number("How many certificates it owns."),
			"members": many("Who is in it.", attributes{
				"id": text("ID of the person."), "display_name": text("Name of the person."),
			}),
		},
	}
}

type integration struct {
	ID               string            `json:"id" tfsdk:"id"`
	Kind             string            `json:"kind" tfsdk:"kind"`
	Name             string            `json:"name" tfsdk:"name"`
	Enabled          bool              `json:"enabled" tfsdk:"enabled"`
	Settings         map[string]string `json:"settings" tfsdk:"settings"`
	SyncMinutes      *int64            `json:"syncMinutes" tfsdk:"sync_minutes"`
	NextSyncAt       *string           `json:"nextSyncAt" tfsdk:"next_sync_at"`
	LastSyncAt       *string           `json:"lastSyncAt" tfsdk:"last_sync_at"`
	LastSuccessAt    *string           `json:"lastSuccessAt" tfsdk:"last_success_at"`
	Problem          *string           `json:"problem" tfsdk:"problem"`
	CertificateCount int64             `json:"certificateCount" tfsdk:"certificate_count"`
	DomainCount      int64             `json:"domainCount" tfsdk:"domain_count"`
}

func integrations() datasource.DataSource {
	return &list[integration]{
		name:        "integrations",
		description: "Connected systems and how their last sync went.",
		whole:       true,
		item: attributes{
			"id":                text("ID in ClusterFuck CLM."),
			"kind":              text("Such as `hydrantid` or `akamai`."),
			"name":              text("Name of the integration."),
			"enabled":           yes("Whether it syncs."),
			"settings":          schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Settings that are not secret. The API never returns secrets."},
			"sync_minutes":      number("Minutes between syncs. Null for the default of the app."),
			"next_sync_at":      text("When it syncs next. Null if it is turned off." + instant),
			"last_sync_at":      text("When it last synced." + instant),
			"last_success_at":   text("When a sync last worked." + instant),
			"problem":           text("What went wrong in the last sync. Null if nothing did."),
			"certificate_count": number("How many certificates it knows."),
			"domain_count":      number("How many domains it validates."),
		},
	}
}
