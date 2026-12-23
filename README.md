# Terraform provider for ClusterFuck CLM

Reads the certificate inventory of [ClusterFuck CLM](https://github.com/pheerlessliter/clusterfuck-clm),
requests certificates, and manages teams, workflows, hostnames and integrations.

| Data source | What it reads | Filters |
|---|---|---|
| `clm_certificates` | The inventory | `search`, `status`, `owner_team_id`, `unowned`, `location_unknown` |
| `clm_certificate` | One certificate and everywhere it has been seen | `id` or `sha256` |
| `clm_locations` | Hostnames that the app checks | `search`, `problem` |
| `clm_deployments` | Where Akamai, Cloudflare, Netlify and AWS serve certificates, and how their renewals are going | `search`, `problem` |
| `clm_domains` | Domain validations, and who hosts each domain's DNS | `search`, `status` |
| `clm_zones` | DNS zones in the connected systems, and whether the world uses them | `search`, `status` |
| `clm_teams` | Teams that own certificates | |
| `clm_integrations` | Connected systems and their last sync | |
| `clm_profiles` | What can be requested from a CA | `integration_id` (required) |

| Resource | What it manages | Token |
|---|---|---|
| `clm_certificate` | A certificate that is requested from a CA, and renewed by the app | Member of the owning team, or operator |
| `clm_location` | A hostname that the app checks | Member |
| `clm_team` | A team, its people and its single sign-on group | Admin |
| `clm_workflow` | A way to renew certificates | Admin |
| `clm_integration` | A connected system | Admin |

`terraform providers schema -json` lists every attribute.
[examples/edge-check.tf](examples/edge-check.tf) warns on every plan while something at the edge needs attention.

[examples/request](examples/request/main.tf) goes from connecting a CA to a certificate.

## Good to know

- **The app renews certificates, not Terraform.** `clm_certificate` follows along, so its
  `certificate_id`, `pem` and `not_after` change after a renewal.
- **Removing a `clm_certificate` only makes Terraform forget it.** It stays valid, and keeps its team
  and workflow. So removing those too is refused until the certificate has others.
- An apply waits up to 10 minutes for the CA. If that is not enough, the request goes on, and a later plan
  picks up the certificate. It is never requested twice.
- Private keys never reach Terraform. The owning team downloads them in the app, or you send a `csr`.
- The secrets of an integration are never in the state. This needs Terraform 1.11. They are only sent
  again when `secrets_wo_version` changes.
- Not here yet: people, the default workflow, and the owner or workflow of certificates that were not
  requested with Terraform. The app and its API can do all of that.

`terraform import` takes the ID, or `host:port` for a `clm_location`. A `clm_certificate` cannot be imported.

## Use it

The provider is not in the Terraform registry yet, so build it and point Terraform at it:

```sh
go build -o ~/clm-provider/terraform-provider-clusterfuck-clm .
```

```hcl
# ~/.terraformrc
provider_installation {
  dev_overrides { "pheerlessliter/clusterfuck-clm" = "/home/you/clm-provider" }
  direct {}
}
```

Create an API token on your account page. The viewer role is enough for data sources. Then:

```sh
export CLM_URL=https://clm.example.com
read -rs CLM_TOKEN && export CLM_TOKEN
terraform plan
```

With `dev_overrides`, skip `terraform init`.

What the data sources and resources return is stored in the Terraform state. It holds no private keys or
integration secrets, but it does list hostnames, teams and people.

## Work on it

`go test ./...` runs real Terraform against a stand-in for the app. It downloads Terraform unless
`TF_ACC_TERRAFORM_PATH` names one.
