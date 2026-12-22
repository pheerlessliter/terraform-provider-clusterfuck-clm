# Connects a CA, gives a team a workflow, and requests a certificate that the
# app then renews by itself.

terraform {
  required_version = ">= 1.11" # for secrets_wo
  required_providers {
    clm = { source = "pheerlessliter/clusterfuck-clm" }
  }
}

provider "clm" {} # reads CLM_URL and CLM_TOKEN, here of an admin

variable "hydrantid_key" {
  type      = string
  sensitive = true
  ephemeral = true # keeps it out of plans too
}

resource "clm_team" "edge" {
  name      = "Edge"
  sso_group = "edge-engineers"
}

resource "clm_workflow" "weekend_nights" {
  name       = "Weekend nights"
  automatic  = true
  start_days = 30
  goes_live  = true
  live_hours = {
    days = ["friday", "saturday"]
    from = "22:00"
    to   = "04:00"
    zone = "America/New_York"
  }
}

resource "clm_integration" "hydrantid" {
  kind               = "hydrantid"
  name               = "HydrantID"
  settings           = { environment = "production", keyId = "my-key-id", issuing = "on" }
  secrets_wo         = { key = var.hydrantid_key }
  secrets_wo_version = 1 # raise it when the key changes
}

data "clm_profiles" "hydrantid" {
  integration_id = clm_integration.hydrantid.id
}

resource "clm_certificate" "api" {
  integration_id = clm_integration.hydrantid.id
  profile_id     = one([for p in data.clm_profiles.hydrantid.profiles : p.id if p.name == "Public TLS"])
  owner_team_id  = clm_team.edge.id
  workflow_id    = clm_workflow.weekend_nights.id
  names          = ["api.example.com", "www.api.example.com"]
}

# The app also checks what the hostname really serves.
resource "clm_location" "api" {
  host = "api.example.com"
}

output "ends" {
  value = clm_certificate.api.not_after
}
