# Security

## Reporting a vulnerability

Report it privately through [GitHub Security Advisories](https://github.com/nachrivcost/cloudminati/security/advisories/new). Please do not open a public issue, and do not include credentials or data of third parties.

Include the version, how it is deployed (Compose, Helm, agent on a machine or on a cluster) and the steps to reproduce it. There is no bug bounty.

## Supported versions

Only the latest release gets security fixes. Upgrades are tested from the two previous releases (see `docs/migraciones.md`).

## Verifying what you install

Images, charts and release files are signed with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) (v3) without a project key: the signature proves that GitHub Actions built them in this repository from the tag of that version.

```sh
cosign verify ghcr.io/nachrivcost/cloudminati:<version> \
  --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<version> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```
