# Terraform and OpenTofu provider for Alvenia

[![CI](https://github.com/Alvenia-AM/terraform-provider-alvenia/actions/workflows/ci.yml/badge.svg)](https://github.com/Alvenia-AM/terraform-provider-alvenia/actions/workflows/ci.yml) [![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/Alvenia-AM/terraform-provider-alvenia/badge)](https://scorecard.dev/viewer/?uri=github.com/Alvenia-AM/terraform-provider-alvenia) [![OpenSSF Best Practices](https://www.bestpractices.dev/projects/19154/badge)](https://www.bestpractices.dev/projects/19154) [![License: EUPL-1.2](https://img.shields.io/badge/license-EUPL--1.2-blue)](LICENSE) [![CLA assistant](https://cla-assistant.io/readme/badge/Alvenia-AM/terraform-provider-alvenia)](https://cla-assistant.io/Alvenia-AM/terraform-provider-alvenia)

Configures [Alvenia](https://github.com/Alvenia-AM/alvenia), the European artifact repository manager, as code with Terraform and OpenTofu. Changes are in [CHANGELOG.md](CHANGELOG.md), how to report a vulnerability in [SECURITY.md](.github/SECURITY.md), and the rules of the community in [CODE_OF_CONDUCT.md](.github/CODE_OF_CONDUCT.md).

**Pre-release:** the provider is on the [Terraform Registry](https://registry.terraform.io/providers/Alvenia-AM/alvenia/latest), and not yet on the OpenTofu one.

## Using it

It needs Terraform 1.11 or OpenTofu 1.11, or later: secrets are write-only arguments, never stored in the state nor in the plan. Each resource and data source is documented in [docs/](docs/index.md). A pre-release is installed only when its exact version is asked for.

```terraform
terraform {
  required_providers {
    alvenia = {
      source  = "alvenia-am/alvenia"
      version = "0.1.0-rc.2"
    }
  }
}

provider "alvenia" {
  url = "https://repo.example.org"
}

resource "alvenia_repository" "npm" {
  organization = "default"
  name         = "npm-proxy"
  format       = "npm"
  type         = "proxy"
  blob_store   = "main"
  remote_url   = "https://registry.npmjs.org"
}
```

| Environment variable | Use                                                                          |
|----------------------|------------------------------------------------------------------------------|
| `ALVENIA_URL`        | The address of the server                                                    |
| `ALVENIA_TOKEN`      | A token of an administrator of the organizations to configure                |
| `ALVENIA_USERNAME`   | An account; the platform administrator's for users and root organizations    |
| `ALVENIA_PASSWORD`   | Its password                                                                 |

## Developing

The tests run in containers, against an Alvenia started for them on a throwaway database: the server is built at the version of its Go client in `go.mod`, so both always match. They need Docker and Internet access, and take `terraform` or `tofu`, then the arguments of `go test`.

```sh
test/acceptance/run.sh tofu -run TestAccUser ./...
```

`docs/` is generated from the schemas of the provider and from `examples/`, by `go generate ./...`. The CI checks that it is up to date, that the module is tidy, runs go vet, golangci-lint, the tests with Terraform and OpenTofu and govulncheck, and checks that every file declares its licence ([REUSE](https://reuse.software)) and that every dependency is under a licence the EUPL can include. Dependencies, actions and images are pinned and kept up to date by Renovate.

Contributions are welcome: see [CONTRIBUTING.md](.github/CONTRIBUTING.md).

## License

Copyright (c) 2027 SOBER-IT. The provider is licensed under the [European Union Public Licence v1.2](LICENSE) only (EUPL-1.2), like Alvenia. Contributions are accepted under the [Contributor License Agreement](https://github.com/Alvenia-AM/alvenia/blob/main/.github/CLA.md) of Alvenia. Third-party files keep their own licences, listed in [REUSE.toml](REUSE.toml) with their texts in [LICENSES/](LICENSES).
