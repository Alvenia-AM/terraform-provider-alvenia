# Changelog

Every notable change of the provider is listed here, newest first, in the format of [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Versions follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html): until 1.0.0, a minor version may break compatibility, and its notes say how. Each release lists the vulnerabilities it fixes, with their identifiers.

## [Unreleased]

The provider follows the API as it is after Alvenia 0.1.0-rc.3: the server must be a later version.

### Added

- Resource and data source `alvenia_cleanup_policy`: what Alvenia deletes in the repositories naming the policy, and what it keeps.
- Resource and data source `alvenia_cluster`: a Kubernetes cluster whose images the cleanup spares. The data source tells how its last scan went.
- Resource and data source `alvenia_blob_store_sharing`: the organizations below its owner a blob store serves. A warning names the repositories a withdrawn sharing leaves in it.
- `alvenia_repository`: `remote_certificate`, the client certificate a proxy presents to its remote; `signing_key_wo`, `signing_algorithm`, `signing_key_wo_version` and `signing_key_transition_days`, the key a repository signs its indexes with and its replacement; `signing_keys` and `upload_limit_bytes`, read from the server.
- Data sources `alvenia_repository` and `alvenia_blob_store`: `usage`, what each holds.

### Removed

- Breaking: `cleanup_unused_days` of `alvenia_repository`, which the API no longer has. Alvenia turned each value into a policy named `unused-<N>-days`, attached to the repository: import it as an `alvenia_cleanup_policy` and name it in `cleanup_policies`, or the next apply detaches it.

## [0.1.0-rc.2] - 2027-01-02

### Added

- Resource and data source `alvenia_organization`, for root organizations and those under a parent. Alvenia can neither rename nor move an organization: a plan doing so is refused, as replacing it would delete its memberships and the tokens issued for it.

## [0.1.0-rc.1] - 2027-01-01

### Added

- The provider, for Terraform 1.11 and OpenTofu 1.11 or later, signed in with an API token or with a username and its password. Managing users needs the password of the platform administrator: a token never carries that right.
- Resources and data sources `alvenia_blob_store`, `alvenia_repository` (hosted, proxy and group, every format), `alvenia_user`, `alvenia_organization_member` and `alvenia_repository_permission`, each resource importable.
- Secrets are write-only arguments, never stored in the state nor in the plan: the password of a user, the secret key of a blob store, the credentials a proxy sends its remote.
- A plan moving a blob store, or a repository to another blob store, is refused: Alvenia moves neither, and replacing them would lose their content.
