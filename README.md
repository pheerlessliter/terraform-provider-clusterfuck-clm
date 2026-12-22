# Terraform provider for ClusterFuck CLM

Reads the certificate inventory of [ClusterFuck CLM](https://github.com/pheerlessliter/clusterfuck-clm).
It is read-only for now. Resources come once the app can renew certificates.

| Data source | What it reads | Filters |
|---|---|---|
| `clm_certificates` | The inventory | `search`, `status`, `owner_team_id`, `unowned`, `location_unknown` |
| `clm_certificate` | One certificate and everywhere it has been seen | `id` or `sha256` |
| `clm_locations` | Hostnames that the app checks | `search`, `problem` |
| `clm_deployments` | Where Akamai, Cloudflare, Netlify and AWS serve certificates, and how their renewals are going | `search`, `problem` |
| `clm_domains` | Domain validations, and who hosts each domain's DNS | `search`, `status` |
| `clm_teams` | Teams that own certificates | |
| `clm_integrations` | Connected systems and their last sync | |

`terraform providers schema -json` lists every attribute.
[examples/edge-check.tf](examples/edge-check.tf) warns on every plan while something at the edge needs attention.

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

Create an API token on your account page. The viewer role is enough. Then:

```sh
export CLM_URL=https://clm.example.com
read -rs CLM_TOKEN && export CLM_TOKEN
terraform plan
```

With `dev_overrides`, skip `terraform init`.

What the data sources return is stored in the Terraform state. It holds no private keys or
integration secrets, but it does list hostnames, teams and people.

## Work on it

`go test ./...` runs real Terraform against a stand-in for the app. It downloads Terraform unless
`TF_ACC_TERRAFORM_PATH` names one.
