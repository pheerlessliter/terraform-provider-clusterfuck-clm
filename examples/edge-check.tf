# Warns on every plan and apply while something at the edge needs attention.
# It never blocks an apply. Use a precondition instead if it should.

terraform {
  required_providers {
    clm = { source = "pheerlessliter/clusterfuck-clm" }
  }
}

provider "clm" {} # reads CLM_URL and CLM_TOKEN

check "hostnames_serve_good_certificates" {
  data "clm_locations" "problems" {
    problem = true
  }
  assert {
    condition     = length(data.clm_locations.problems.locations) == 0
    error_message = join("\n", [for l in data.clm_locations.problems.locations : "${l.host}:${l.port}: ${l.problem}"])
  }
}

check "platforms_renew_their_certificates" {
  data "clm_deployments" "problems" {
    problem = true
  }
  assert {
    condition     = length(data.clm_deployments.problems.deployments) == 0
    error_message = join("\n", [for d in data.clm_deployments.problems.deployments : "${d.name} on ${d.integration}: ${d.renewal.detail}"])
  }
}

data "clm_domains" "ending" {
  status = "expiring"
}

output "validations_to_redo" {
  description = "Domains whose validation ends soon, and who hosts their DNS"
  value       = { for d in data.clm_domains.ending.domains : "${d.name} (${d.integration})" => try(d.dns.provider, "unknown") }
}
