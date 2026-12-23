package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

type obj = map[string]any

const (
	when        = "2027-01-31T12:00:00Z"
	fingerprint = "abababababababababababababababababababababababababababababababab"
)

func cert(id int, sha256 string) obj {
	return obj{
		"id": strconv.Itoa(id), "sha256": sha256, "name": fmt.Sprintf("www%d.example.com", id), "dnsNames": []string{"www.example.com"},
		"issuer": "Test CA", "serial": "01", "notBefore": when, "notAfter": when, "keyType": "ECDSA P-256", "status": "valid",
		"owner": nil, "locationCount": 1, "firstSeen": when,
	}
}

// app answers like ClusterFuck CLM, and records the last query of each list.
func app(t *testing.T) (string, map[string]string) {
	seen := map[string]string{}
	lists := map[string][]obj{}
	for i := range 501 { // one more than fits on a page
		lists["certificates"] = append(lists["certificates"], cert(i, fmt.Sprintf("%064x", i)))
	}
	lists["certificates"][500] = cert(500, fingerprint)
	lists["certificates"][0]["owner"] = obj{"id": "7", "name": "Edge"}
	served := []obj{{"id": "1", "name": "www.example.com", "status": "expired", "notAfter": when}}
	lists["locations"] = []obj{{"id": "1", "host": "www.example.com", "port": 443, "status": "problem", "problem": "Expired",
		"lastCheckedAt": when, "certificates": served, "canDelete": true}}
	lists["deployments"] = []obj{{"id": "1", "name": "edge", "names": []string{"www.example.com"}, "place": "production", "inUse": true,
		"integration": "Akamai", "problem": true, "endsAt": nil, "certificates": served,
		"renewal": obj{"automatic": true, "state": "failed", "detail": "Add a CAA record", "since": when, "startsAt": nil}}}
	lists["domains"] = []obj{
		{"id": "1", "name": "example.com", "integration": "HydrantID", "status": "expiring", "method": "dns", "validUntil": when,
			"dns": obj{"zone": "example.com", "provider": "Route 53", "nameservers": []string{"ns1.example."}, "integration": nil, "place": nil}},
		{"id": "2", "name": "example.net", "integration": "HydrantID", "status": "pending", "method": "dns", "validUntil": nil, "dns": nil},
	}
	lists["zones"] = []obj{
		{"id": "1", "name": "old.example", "integration": "MarkMonitor", "place": "", "status": "undelegated", "nameservers": []string{},
			"public": obj{"nameservers": []string{}, "provider": "", "checkedAt": when}},
		{"id": "2", "name": "new.example", "integration": "NS1", "place": "", "status": "unknown", "nameservers": []string{"dns1.p01.nsone.net"}, "public": nil},
	}
	mux := http.NewServeMux()
	answer := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }
	for name, items := range lists {
		mux.HandleFunc("/api/v1/"+name, func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			offset, _ := strconv.Atoi(q.Get("offset"))
			limit, _ := strconv.Atoi(q.Get("limit"))
			q.Del("offset")
			q.Del("limit")
			seen[name] = q.Encode()
			found := []obj{}
			for _, i := range items {
				if name != "certificates" || strings.Contains(i["sha256"].(string)+i["name"].(string), q.Get("q")) {
					found = append(found, i)
				}
			}
			answer(w, obj{"total": len(found), "items": found[offset:min(offset+limit, len(found))]})
		})
	}
	mux.HandleFunc("/api/v1/certificates/500", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, obj{"certificate": cert(500, fingerprint), "subject": "CN=www", "signatureAlgorithm": "ECDSA-SHA256", "pem": "PEM",
			"revokedAt": nil, "canSetOwner": false, "sightings": []obj{{"source": "scan", "integration": nil, "locationId": "1", "deploymentId": nil,
				"location": "www.example.com:443", "firstSeen": when, "lastSeen": when, "current": true, "inUse": true}}})
	})
	mux.HandleFunc("/api/v1/teams", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, []obj{{"id": "7", "name": "Edge", "ssoGroup": nil, "certificateCount": 3, "members": []obj{{"id": "1", "displayName": "Kim", "viaGroup": false}}}})
	})
	mux.HandleFunc("/api/v1/integrations", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, []obj{{"id": "1", "kind": "akamai", "name": "Akamai", "enabled": true, "settings": obj{"host": "x"}, "syncing": false, "syncMinutes": 360, "nextSyncAt": when,
			"lastSyncAt": when, "lastSuccessAt": nil, "problem": "Access denied", "certificateCount": 1, "domainCount": 0}})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		answer(w, obj{"code": "not_found", "message": "There is no such certificate"})
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL, seen
}

func run(t *testing.T, steps ...resource.TestStep) {
	t.Helper()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"clm": providerserver.NewProtocol6WithError(New("test")()),
		},
		Steps: steps,
	})
}

func TestDataSources(t *testing.T) {
	address, seen := app(t)
	t.Setenv("CLM_URL", address+"/")
	t.Setenv("CLM_TOKEN", "good")
	is := func(source, attribute, value string) resource.TestCheckFunc {
		return resource.TestCheckResourceAttr("data.clm_"+source, attribute, value)
	}
	null := func(source, attribute string) resource.TestCheckFunc {
		return resource.TestCheckNoResourceAttr("data.clm_"+source, attribute)
	}
	run(t, resource.TestStep{
		Config: `
			data "clm_certificates" "all" {}
			data "clm_locations" "bad" { problem = true }
			data "clm_deployments" "bad" {
				search  = "www"
				problem = false
			}
			data "clm_domains" "ending" { status = "expiring" }
			data "clm_zones" "undelegated" { status = "undelegated" }
			data "clm_teams" "all" {}
			data "clm_integrations" "all" {}
			data "clm_certificate" "by_id" { id = "500" }
			data "clm_certificate" "by_fingerprint" { sha256 = "` + strings.TrimSuffix(strings.Repeat("AB:", 32), ":") + `" }
		`,
		Check: resource.ComposeAggregateTestCheckFunc(
			is("certificates.all", "certificates.#", "501"),
			is("certificates.all", "certificates.0.owner.name", "Edge"),
			null("certificates.all", "certificates.1.owner.name"),
			is("certificates.all", "certificates.500.sha256", fingerprint),
			is("locations.bad", "locations.0.problem", "Expired"),
			is("locations.bad", "locations.0.port", "443"),
			is("locations.bad", "locations.0.certificates.0.status", "expired"),
			is("deployments.bad", "deployments.0.renewal.detail", "Add a CAA record"),
			null("deployments.bad", "deployments.0.renewal.starts_at"),
			is("domains.ending", "domains.0.dns.provider", "Route 53"),
			null("domains.ending", "domains.1.dns.provider"),
			is("zones.undelegated", "zones.0.integration", "MarkMonitor"),
			is("zones.undelegated", "zones.0.public.nameservers.#", "0"),
			null("zones.undelegated", "zones.1.public.checked_at"),
			is("teams.all", "teams.0.members.0.display_name", "Kim"),
			is("integrations.all", "integrations.0.settings.host", "x"),
			is("integrations.all", "integrations.0.problem", "Access denied"),
			is("integrations.all", "integrations.0.sync_minutes", "360"),
			is("certificate.by_id", "sha256", fingerprint),
			is("certificate.by_id", "sightings.0.location", "www.example.com:443"),
			is("certificate.by_fingerprint", "id", "500"),
			is("certificate.by_fingerprint", "pem", "PEM"),
		),
	})
	if seen["locations"] != "problem=true" || seen["deployments"] != "q=www" || seen["domains"] != "status=expiring" || seen["zones"] != "status=undelegated" {
		t.Errorf("filters did not reach the API: %v", seen)
	}
	run(t, resource.TestStep{Config: `data "clm_certificates" "mine" {
		search           = "www1.example.com"
		status           = "expiring"
		owner_team_id    = "7"
		unowned          = true
		location_unknown = true
	}`, Check: is("certificates.mine", "certificates.#", "1")})
	if want := "locationUnknown=true&ownerTeamId=7&q=www1.example.com&status=expiring&unowned=true"; seen["certificates"] != want {
		t.Errorf("got %s", seen["certificates"])
	}
}

func TestMistakes(t *testing.T) {
	address, _ := app(t)
	t.Setenv("CLM_URL", address)
	t.Setenv("CLM_TOKEN", "good")
	fails := func(config, message string) {
		t.Helper()
		run(t, resource.TestStep{Config: config, ExpectError: regexp.MustCompile(strings.ReplaceAll(message, " ", `\s+`))})
	}
	fails(`data "clm_certificates" "x" { status = "fine" }`, "value must be one of")
	fails(`data "clm_certificate" "x" {}`, "Exactly one of these attributes must be configured")
	fails(`data "clm_certificate" "x" { id = "9" }`, "There is no such certificate")
	fails(`data "clm_certificate" "x" { sha256 = "abab" }`, "No certificate in the inventory has this fingerprint")
	fails(`provider "clm" { token = "old" }
		data "clm_teams" "x" {}`, "token was not accepted")
	fails(`provider "clm" { url = "clm.example.com" }
		data "clm_teams" "x" {}`, "is not a web address")
	t.Setenv("CLM_TOKEN", "")
	fails(`data "clm_teams" "x" {}`, "The token is missing")
}
