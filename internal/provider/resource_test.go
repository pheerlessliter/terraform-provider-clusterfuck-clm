package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// store is an app that keeps what it is given.
type store struct {
	mu       sync.Mutex
	next     int
	things   map[string][]obj // by path
	secrets  obj
	requests int
	hold     bool // the CA takes its time
	last     obj  // body of the last change
	key      string
}

func (s *store) find(kind, id string) obj {
	for _, t := range s.things[kind] {
		if t["id"] == id {
			return t
		}
	}
	return nil
}

func (s *store) certificate(names any, owner any) obj {
	s.next++
	c := obj{"id": fmt.Sprint(s.next), "names": names, "owner": owner, "newer": nil, "workflow": "default"}
	s.things["certificates"] = append(s.things["certificates"], c)
	return c
}

func (s *store) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kind, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/")
	id, part, _ := strings.Cut(rest, "/")
	in := obj{}
	json.NewDecoder(r.Body).Decode(&in)
	if r.Method != http.MethodGet {
		s.last = in
	}
	answer := func(v any) { json.NewEncoder(w).Encode(v) }
	it := s.find(kind, id)
	if id != "" && it == nil {
		w.WriteHeader(http.StatusNotFound)
		answer(obj{"code": "not_found", "message": "There is nothing with this ID"})
		return
	}
	switch kind {
	case "teams":
		if ids, ok := in["memberIds"].([]any); ok {
			members := []obj{{"id": "group-person", "viaGroup": true}}
			for _, m := range ids {
				members = append(members, obj{"id": m, "viaGroup": false})
			}
			in["members"] = members
		}
	case "integrations":
		if settings, ok := in["settings"].(map[string]any); ok {
			open := obj{"installing": "off"} // a default
			for name, v := range settings {
				if name == "token" {
					s.secrets[name] = v
				} else {
					open[name] = v
				}
			}
			in["settings"] = open
			if in["enabled"] == nil {
				in["enabled"] = true
			}
		}
	case "workflows":
		if r.Method == http.MethodPost && in["isDefault"] != false {
			panic("made the default")
		}
	case "locations":
		if r.Method == http.MethodPost {
			host, port, _ := strings.Cut(in["endpoints"].([]any)[0].(string), ":")
			for _, l := range s.things[kind] {
				if l["host"] == host {
					answer(obj{"added": 0, "alreadyKnown": 1})
					return
				}
			}
			s.next++
			s.things[kind] = append(s.things[kind], obj{"id": fmt.Sprint(s.next), "host": host, "port": json.Number(port)})
			answer(obj{"added": 1, "alreadyKnown": 0})
			return
		}
		if r.Method == http.MethodGet {
			answer(obj{"items": s.things[kind], "total": len(s.things[kind])})
			return
		}
	case "certificate-requests":
		if r.Method == http.MethodPost {
			s.requests++
			s.key = r.Header.Get("Idempotency-Key")
			it = obj{"id": fmt.Sprint("r", s.requests), "in": in, "status": "waiting", "detail": "The CA checks it.", "certificateId": nil}
			s.things[kind] = append(s.things[kind], it)
		} else if it["certificateId"] == nil && !s.hold {
			in := it["in"].(obj)
			if fmt.Sprint(in["names"]) == "[bad.example.com]" {
				it["status"], it["detail"] = "failed", "The CA said no."
			} else {
				it["status"], it["certificateId"] = "issued", s.certificate(in["names"], in["ownerTeamId"])["id"]
			}
		}
		answer(it)
		return
	case "certificates":
		switch part {
		case "owner":
			it["owner"] = in["teamId"]
		case "workflow":
			it["workflow"] = in["workflowId"]
		default:
			c := cert(1, "00")
			c["id"], c["owner"] = id, obj{"id": it["owner"], "name": "x"}
			answer(obj{"certificate": c, "pem": "PEM " + id, "renewal": obj{"newerId": it["newer"], "workflow": obj{"id": it["workflow"]}}})
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch r.Method {
	case http.MethodGet:
		answer(append([]obj{}, s.things[kind]...))
	case http.MethodPost:
		s.next++
		in["id"] = fmt.Sprint(s.next)
		s.things[kind] = append(s.things[kind], in)
		w.WriteHeader(http.StatusCreated)
		answer(in)
	case http.MethodPut:
		maps.Copy(it, in)
		answer(it)
	case http.MethodDelete:
		left := []obj{}
		for _, t := range s.things[kind] {
			if t["id"] != id {
				left = append(left, t)
			}
		}
		s.things[kind] = left
		w.WriteHeader(http.StatusNoContent)
	}
}

func keep(t *testing.T) *store {
	s := &store{things: map[string][]obj{}, secrets: obj{}}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	t.Setenv("CLM_URL", server.URL)
	t.Setenv("CLM_TOKEN", "good")
	issuePoll = time.Millisecond
	return s
}

func is(name, attribute, value string) resource.TestCheckFunc {
	return resource.TestCheckResourceAttr("clm_"+name, attribute, value)
}

func (s *store) edit(f func()) func() {
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		f()
	}
}

func TestTeam(t *testing.T) {
	s := keep(t)
	run(t,
		resource.TestStep{Config: `resource "clm_team" "x" { name = "Edge" }`, Check: resource.ComposeAggregateTestCheckFunc(
			is("team.x", "member_ids.#", "0"), resource.TestCheckNoResourceAttr("clm_team.x", "sso_group"))},
		resource.TestStep{Config: `resource "clm_team" "x" {
			name       = "Edge"
			member_ids = ["b", "a"]
			sso_group  = "edge-admins"
		}`, Check: is("team.x", "member_ids.#", "2")},
		resource.TestStep{ResourceName: "clm_team.x", ImportState: true, ImportStateVerify: true},
		// Changes made in the app are undone.
		resource.TestStep{PreConfig: s.edit(func() { s.things["teams"][0]["name"] = "Renamed" }), Config: `resource "clm_team" "x" { name = "Edge" }`,
			Check: func(*terraform.State) error {
				if s.things["teams"][0]["name"] != "Edge" {
					return fmt.Errorf("still %v", s.things["teams"][0]["name"])
				}
				return nil
			}},
		// And what was removed there comes back.
		resource.TestStep{PreConfig: s.edit(func() { s.things["teams"] = nil }), Config: `resource "clm_team" "x" { name = "Edge" }`, Check: is("team.x", "id", "2")},
	)
	if len(s.things["teams"]) != 0 {
		t.Errorf("left %v", s.things["teams"])
	}
}

func TestWorkflow(t *testing.T) {
	s := keep(t)
	config := `resource "clm_workflow" "x" {
		name       = "Nights"
		automatic  = true
		start_days = 20
		goes_live  = true
		live_hours = {
			days = ["saturday", "sunday"]
			from = "22:00"
			to   = "04:00"
			zone = "Europe/Berlin"
		}
	}`
	run(t,
		resource.TestStep{Config: `resource "clm_workflow" "x" { name = "By hand" }`, Check: is("workflow.x", "automatic", "false")},
		resource.TestStep{Config: config, Check: is("workflow.x", "live_hours.days.#", "2")},
		resource.TestStep{ResourceName: "clm_workflow.x", ImportState: true, ImportStateVerify: true},
		// It stays the default if someone chose it in the app.
		resource.TestStep{PreConfig: s.edit(func() { s.things["workflows"][0]["isDefault"] = true }), Config: strings.Replace(config, "20", "30", 1),
			Check: resource.ComposeAggregateTestCheckFunc(is("workflow.x", "is_default", "true"), is("workflow.x", "start_days", "30"))},
	)
	for config, message := range map[string]string{
		`name = "x"
		start_days = 3`: "start_days needs automatic to be true",
		`name = "x "`: "must not be empty or start or end with a space",
	} {
		run(t, resource.TestStep{Config: "resource \"clm_workflow\" \"x\" {\n" + config + "\n}", ExpectError: regexp.MustCompile(strings.ReplaceAll(message, " ", `\s+`))})
	}
}

func TestLocation(t *testing.T) {
	s := keep(t)
	s.things["locations"] = []obj{{"id": "old", "host": "old.example.com", "port": 443}}
	run(t,
		resource.TestStep{Config: `resource "clm_location" "x" { host = "www.example.com" }`, Check: is("location.x", "port", "443")},
		resource.TestStep{ResourceName: "clm_location.x", ImportState: true, ImportStateId: "www.example.com:443", ImportStateVerify: true},
		resource.TestStep{Config: `resource "clm_location" "x" {
			host = "www.example.com"
			port = 8443
		}`, Check: is("location.x", "id", "2")},
	)
	run(t, resource.TestStep{Config: `resource "clm_location" "x" { host = "old.example.com" }`, ExpectError: regexp.MustCompile("is checked already")})
	if len(s.things["locations"]) != 1 {
		t.Errorf("left %v", s.things["locations"])
	}
}

func TestIntegration(t *testing.T) {
	s := keep(t)
	config := func(host, token string, version int, enabled bool) string {
		return fmt.Sprintf(`resource "clm_integration" "x" {
			kind               = "akamai"
			name               = "Akamai"
			enabled            = %t
			settings           = { host = %q }
			secrets_wo         = { token = %q }
			secrets_wo_version = %d
		}`, enabled, host, token, version)
	}
	secret := func(want string) resource.TestCheckFunc {
		return func(state *terraform.State) error {
			if s.secrets["token"] != want {
				return fmt.Errorf("the secret is %v", s.secrets["token"])
			}
			if strings.Contains(fmt.Sprint(state), "hunter") {
				return fmt.Errorf("the secret is in the state")
			}
			return nil
		}
	}
	interval := func(want any) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if got := s.things["integrations"][0]["syncMinutes"]; got != want {
				return fmt.Errorf("syncs every %v minutes", got)
			}
			return nil
		}
	}
	run(t, resource.TestStep{Config: strings.Replace(config("a", "x", 1, true), "settings ", "sync_minutes = 4\nsettings ", 1), ExpectError: regexp.MustCompile(`between 5 and\s+43200`)})
	run(t,
		resource.TestStep{Config: config("a", "hunter1", 1, false), Check: resource.ComposeAggregateTestCheckFunc(secret("hunter1"), is("integration.x", "settings.%", "1"),
			func(*terraform.State) error {
				if s.things["integrations"][0]["enabled"] != false {
					return fmt.Errorf("it is on")
				}
				return nil
			})},
		// A new secret alone is not noticed, as documented.
		resource.TestStep{Config: config("b", "hunter2", 1, true), Check: secret("hunter1")},
		resource.TestStep{Config: config("b", "hunter2", 2, true), Check: secret("hunter2")},
		resource.TestStep{PreConfig: s.edit(func() { s.things["integrations"][0]["settings"] = obj{"host": "changed", "installing": "off"} }),
			Config: config("b", "hunter2", 2, true), Check: func(*terraform.State) error {
				if got := s.last["settings"].(obj)["host"]; got != "b" {
					return fmt.Errorf("host is %v", got)
				}
				return nil
			}},
		// So is an interval that was set in the app, or that goes back to the default.
		resource.TestStep{PreConfig: s.edit(func() { s.things["integrations"][0]["syncMinutes"] = 5 }), Config: config("b", "hunter2", 2, true), Check: interval(nil)},
		resource.TestStep{Config: strings.Replace(config("b", "hunter2", 2, true), "settings ", "sync_minutes = 1440\nsettings ", 1),
			Check: resource.ComposeAggregateTestCheckFunc(interval(1440.0), is("integration.x", "sync_minutes", "1440"))},
		resource.TestStep{ResourceName: "clm_integration.x", ImportState: true, ImportStateVerify: true,
			ImportStateVerifyIgnore: []string{"secrets_wo_version", "settings"}},
	)
}

func TestIntegrationWithOnlySecrets(t *testing.T) {
	s := keep(t)
	run(t, resource.TestStep{Config: `resource "clm_integration" "x" {
		kind       = "cloudflare"
		name       = "Cloudflare"
		secrets_wo = { token = "hunter" }
	}`, Check: resource.TestCheckNoResourceAttr("clm_integration.x", "settings.%")})
	if s.secrets["token"] != "hunter" {
		t.Errorf("the secret is %v", s.secrets["token"])
	}
}

func TestCertificate(t *testing.T) {
	s := keep(t)
	config := func(name, owner, workflow string) string {
		return fmt.Sprintf(`resource "clm_certificate" "x" {
			integration_id = "ca"
			profile_id     = "ov"
			owner_team_id  = %q
			names          = [%q]
			fields         = { cost_center = "1" }
			%s
		}`, owner, name, workflow)
	}
	run(t,
		resource.TestStep{Config: config("a.example.com", "edge", ""), Check: resource.ComposeAggregateTestCheckFunc(
			is("certificate.x", "id", "r1"), is("certificate.x", "certificate_id", "1"), is("certificate.x", "pem", "PEM 1"), is("certificate.x", "not_after", when))},
		// The app renewed it, and Terraform only takes note.
		resource.TestStep{PreConfig: s.edit(func() { s.things["certificates"][0]["newer"] = s.certificate(nil, "edge")["id"] }),
			Config: config("a.example.com", "edge", ""), Check: is("certificate.x", "certificate_id", "2")},
		resource.TestStep{Config: config("a.example.com", "web", `workflow_id = "nights"`), Check: func(*terraform.State) error {
			if c := s.things["certificates"][1]; c["owner"] != "web" || c["workflow"] != "nights" || s.requests != 1 {
				return fmt.Errorf("got %v after %d requests", c, s.requests)
			}
			return nil
		}},
		resource.TestStep{Config: config("b.example.com", "web", ""), Check: is("certificate.x", "id", "r2")},
	)
	if s.requests != 2 || s.key == "" || len(s.things["certificates"]) != 3 {
		t.Errorf("%d requests, %d certificates", s.requests, len(s.things["certificates"]))
	}
	run(t, resource.TestStep{Config: config("bad.example.com", "web", ""), ExpectError: regexp.MustCompile(`The CA said no`)})
	run(t, resource.TestStep{Config: `resource "clm_certificate" "x" {
		integration_id = "ca"
		profile_id     = "ov"
		owner_team_id  = "edge"
	}`, ExpectError: regexp.MustCompile(`Exactly one of these attributes must be configured`)})
}

// A slow CA must not lead to a second request.
func TestSlowCertificate(t *testing.T) {
	s := keep(t)
	s.hold = true
	wait := issueWait
	issueWait = 20 * time.Millisecond
	defer func() { issueWait = wait }()
	config := `resource "clm_certificate" "x" {
		integration_id = "ca"
		profile_id     = "ov"
		owner_team_id  = "edge"
		csr            = "PEM"
	}`
	run(t,
		resource.TestStep{Config: config, Check: resource.TestCheckNoResourceAttr("clm_certificate.x", "certificate_id")},
		resource.TestStep{PreConfig: s.edit(func() { s.hold = false }), Config: config, Check: is("certificate.x", "certificate_id", "1")},
	)
	if s.requests != 1 {
		t.Errorf("%d requests", s.requests)
	}
}
