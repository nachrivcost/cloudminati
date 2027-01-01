<p align="center"><img src="web/public/favicon.svg" width="96" alt=""></p>

<h1 align="center">Cloudminati</h1>
<p align="center"><em>The all-seeing cloud.</em></p>
<p align="center"><a href="https://cloudminati.com">Website</a> · <a href="https://cloudminati.com/docs/">Documentation</a> · <a href="https://cloudminati.com/es/docs/">Documentación</a> · <a href="https://github.com/nachrivcost/cloudminati/releases">Releases</a></p>

Self-hosted multi-cloud CMDB for consultancies: find any resource across every client's AWS and GCP accounts and see who changed what, and when.

- **Search** every account at once by name, IP, CIDR, FQDN, tag or software version.
- **Change history** of each resource, with its author from CloudTrail or Cloud Audit Logs.
- **Software inventory** of container images, serverless functions, machines and clusters.
- **Certificates and encryption keys**, exportable as a CycloneDX CBOM.
- **AI agents**: read-only access over MCP with personal tokens.
- **Read-only** in your clients' clouds: one role per account, without write permissions.

To install it, follow the [quickstart](https://cloudminati.com/docs/quickstart/) (Docker Compose) or the [Kubernetes guide](https://cloudminati.com/docs/install-kubernetes/).

## Documents in this repository

The full documentation is on the website, in English and Spanish. These documents are in Spanish:

| Document | Content |
|---|---|
| [docs/operacion.md](docs/operacion.md) | Operations: backup and restore, key custody and rotation, scaling, PostgreSQL maintenance. |
| [deploy/compose/README.md](deploy/compose/README.md) | Install on one machine with Docker Compose. |
| [deploy/helm/cloudminati/README.md](deploy/helm/cloudminati/README.md) | Install on Kubernetes with Helm. |
| [deploy/onboarding/README.md](deploy/onboarding/README.md) | Onboard AWS accounts and GCP projects. |
| [docs/agente.md](docs/agente.md) | Install the agent on machines and clusters. |
| [docs/migraciones.md](docs/migraciones.md) | Database migrations and upgrade tests (developers). |
| [docs/proveedores.md](docs/proveedores.md) | Add a cloud provider (developers). |

To report a vulnerability, see [SECURITY.md](SECURITY.md).

To build it or to know how versions are numbered, see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

Cloudminati is source-available under the [Business Source License 1.1](LICENSE). You can use it free of charge in production, also to manage your clients' accounts, but you cannot offer it to third parties as a product or service. Each version becomes available under Apache 2.0 four years after it is published.

Created by [Jose Ignacio Rivero Costa](https://www.linkedin.com/in/joseignacioriverocosta/).
