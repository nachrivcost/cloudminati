---
title: Install on Kubernetes
description: Install Cloudminati on Kubernetes with the Helm chart, with one Deployment per role and a bundled or external PostgreSQL.
section: install
order: 2
alt: instalar-kubernetes
---

The Helm chart deploys the Cloudminati instance on a Kubernetes cluster. It splits the three server roles into separate Deployments so each one scales on its own, and it exposes the UI and the agent endpoint separately. If one machine is enough, [Install with Docker Compose](../install-compose/) is simpler.

This is the instance chart. The cluster agent, which inventories the workloads of a cluster, has its own chart: see [The agent](../agent/).

## Requirements

- Kubernetes 1.27 or later and Helm 3.8 or later (for OCI charts).
- A KEK, the key that encrypts the cloud credentials stored in the database. It is generated with `cloudminati keys generate` (below).
- For production, PostgreSQL 16 or later, managed (RDS, Cloud SQL) or run by an operator, with the `pg_trgm` extension available. The PostgreSQL bundled in the chart is a single pod meant for small installations.

## What it deploys

| Component | What it does | Default replicas | Port |
|---|---|---|---|
| `web` | UI and API | 2 | 8080 |
| `ingest` | Agent endpoint (`/agent/v1/` only) | 2 | 8081 |
| `worker` | Syncs, audit, image scanning and periodic tasks | 1 | Metrics only |
| `postgresql` | Bundled database (optional) | 1 | 5432 |

Every pod exposes Prometheus metrics on port 9464 (`/metrics`). The `ingest` pods, which accept connections from agents, do not mount the KEK: they never decrypt credentials.

Updates are rolling: a new pod comes up before an old one is removed (`maxSurge: 1`, `maxUnavailable: 0`).

### Verify the signature

Images and charts are signed with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) (v3) without a project key: the signature proves that GitHub Actions built them in this repository from the tag of that version, and it is recorded in Sigstore's public log. Check it before installing or upgrading:

```sh
cosign verify ghcr.io/nachrivcost/cloudminati:<version> \
  --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<version> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
cosign verify ghcr.io/nachrivcost/charts/cloudminati:<version> \
  --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<version> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

If it fails, do not install it.

## Minimal installation

Create the namespace and the KEK Secret, and install the chart with the bundled database:

```sh
kubectl create namespace cloudminati
kubectl -n cloudminati create secret generic cloudminati-kek --from-literal=kek="$(docker run --rm ghcr.io/nachrivcost/cloudminati:<version> keys generate)"
helm install cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <version> -n cloudminati --set kek.existingSecret=cloudminati-kek
```

**Keep a copy of the KEK outside the cluster and apart from the database backups.** Without it the cloud credentials cannot be read, and a database backup is useless. See [The encryption key](../encryption-key/).

### First administrator

While no user exists, each `web` pod writes a one-time token to its log to create the first administrator. The token from any replica works for 24 hours:

```sh
kubectl -n cloudminati logs -l app.kubernetes.io/instance=cloudminati,app.kubernetes.io/component=web -c web | grep setup_token
```

To create the administrator without a token, put their email in `bootstrapAdmin.email` and a Secret with the password (key `password`) in `bootstrapAdmin.existingSecret`.

## The KEK

The chart requires a KEK: without one, the installation fails. There are two ways to provide it:

- `kek.existingSecret`: the name of an existing Secret, with the key under `kek`. This is the recommended option, because it allows rotating the KEK without downtime (see [The encryption key](../encryption-key/#rotation)).
- `kek.value`: the key in the values. The chart creates the Secret and marks it so Helm does not delete it on uninstall, because losing the key means losing every stored credential.

## Exposing the endpoints

The UI and the agent endpoint are exposed separately with `web.*` and `ingest.*`, so you can make one public and keep the other private:

| Combination | UI (`web`) | Agents (`ingest`) |
|---|---|---|
| All public | `ingress.enabled: true` | `ingress.enabled: true` |
| Public UI, private agents | `ingress.enabled: true` | `ClusterIP` Service (agents in the same cluster) or internal `LoadBalancer` |
| Private UI, public agents | `ClusterIP` or internal `LoadBalancer` | `ingress.enabled: true` or external `LoadBalancer` |
| All private | `ClusterIP` or internal `LoadBalancer` | `ClusterIP` or internal `LoadBalancer` |

An example with both endpoints behind an Ingress with TLS:

```yaml
web:
  ingress:
    enabled: true
    className: nginx
    hosts: [cloudminati.example.com]
    tls:
      - secretName: cloudminati-web-tls
        hosts: [cloudminati.example.com]
ingest:
  ingress:
    enabled: true
    className: nginx
    hosts: [agents.example.com]
    tls:
      - secretName: cloudminati-agents-tls
        hosts: [agents.example.com]
config:
  trustedProxies: [10.42.0.0/16] # the pods of the Ingress controller
```

Worth knowing:

- The agent Ingress only routes `/agent/v1/`.
- With an Ingress, set `config.trustedProxies` to the range of the Ingress controller pods (or the cluster pod CIDR). Without it, the sign-in rate limit counts every client as the controller's address, and the HSTS header is not sent. Keep the range as narrow as you can: whoever connects from inside it can claim any client address.
- An internal or external load balancer is chosen with your provider's annotations in `service.annotations` (with `service.type: LoadBalancer`), and its sources are restricted with `service.loadBalancerSourceRanges`. With the AWS Load Balancer Controller (`service.beta.kubernetes.io/aws-load-balancer-type: external`), the NLB is internal by default and becomes public with `service.beta.kubernetes.io/aws-load-balancer-scheme: internet-facing` ([EKS documentation](https://docs.aws.amazon.com/eks/latest/userguide/network-load-balancing.html)).

### TLS in the pods

Agents only send over HTTPS. If there is no Ingress with TLS in front (for example, with a `LoadBalancer` that forwards TCP), put the certificate in the pods themselves: create a Secret of type `kubernetes.io/tls` and name it in `tls.existingSecret`. The `web` and `ingest` pods then serve HTTPS, and the Service port is renamed `https`.

```sh
kubectl -n cloudminati create secret tls cloudminati-tls --cert=cert.pem --key=key.pem
```

## External database

Disable the bundled PostgreSQL and set the URL without the password. The password goes in a Secret (key `password` by default, configurable with `externalDatabase.existingSecretKey`) or in `externalDatabase.password`:

```yaml
postgresql:
  bundled: false
externalDatabase:
  url: postgres://cloudminati@db.example.internal:5432/cloudminati?sslmode=verify-full
  existingSecret: cloudminati-db
```

The chart rejects a URL with the password in it. The user needs the `CREATE` privilege on the database: the migrations create any missing extensions.

### Bundled PostgreSQL

With `postgresql.bundled: true` (the default), the chart creates a one-pod StatefulSet with the official PostgreSQL 17 image and a 20 GiB volume (`postgresql.persistence.size`). The password is generated at install time and kept across upgrades. The volume and the password Secret are kept on uninstall: the data directory holds the first password, and a new one would lock the instance out.

## Hub cloud identity

Cloudminati reads client accounts by assuming roles from an identity of its own, the hub. On Kubernetes it can be the pod's own identity: set the annotation in `serviceAccount.annotations` (`eks.amazonaws.com/role-arn` with IRSA, `iam.gke.io/gcp-service-account` with GKE Workload Identity). EKS Pod Identity needs no annotation. Details in [Connect AWS](../connect-aws/) and [Connect GCP](../connect-gcp/).

To go out through a proxy or set the AWS region, add environment variables to every pod with `env` (for example, `HTTPS_PROXY` or `AWS_REGION`). They also reach the `ingest` pods, which face the agents: do not put cloud credentials there.

## Security

- Every pod meets the Pod Security `restricted` profile: no root, read-only root filesystem, no capabilities and no Kubernetes API token.
- `networkPolicy.enabled: true` creates NetworkPolicies that restrict ingress to each endpoint (`web.networkPolicyFrom`, `ingest.networkPolicyFrom`; empty allows any source) and to the metrics (`networkPolicy.metricsFrom`; empty allows none). The bundled database only accepts connections from the instance pods. Egress is not restricted, because the AWS and GCP APIs have no fixed address ranges.
- The scanner only pulls images from registries on internal networks if they are listed in `config.scannerAllowedNetworks` (CIDR prefixes); other internal networks are refused. It only uses registries over HTTPS, unless `config.scannerAllowHTTP` is `true`, which also sends the credentials in clear.

## Availability and scaling

- **PodDisruptionBudget:** enabled for `web` and `ingest` (`pdb.maxUnavailable: 1`), so a node drain does not leave them without replicas. Disabled by default for `worker`.
- **HorizontalPodAutoscaler:** only for `worker`, with `worker.autoscaling.enabled: true`. It scales between `minReplicas` (1) and `maxReplicas` (4) with a 70 % CPU target. It needs the cluster's metrics server.
- **Image scanning:** each `worker` pod has a 12 GiB scratch volume (`worker.scratchSize`) for image layers. Keep it above the scanner limit, 10 GiB by default.
- **Worker settings:** `config.workerConcurrency` (jobs at once per process, 64 by default) and `config.syncInterval` (time between syncs of an account, 50 minutes by default).

When to scale each role and which metrics to watch: [Scaling and performance](../scaling/).

## Migrations and upgrades

Each pod runs `cloudminati migrate` in an init container before it starts. Runs from several pods at once are serialised with a lock in the database. If a migration fails, the new pods stay in `Init` and the old ones keep serving: each version's schema works with the previous version's code.

To upgrade:

1. Back up the database and check that you have the KEK: without it the backup is useless.
2. Upgrade with the same values file used for the installation:

   ```sh
   helm upgrade cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <version> -n cloudminati -f values.yaml
   ```

3. Check that the new pods go from `Init` to `Running`.

Upgrades are tested from the two previous versions; if you are on an older one, upgrade one version at a time. The previous version does not start with the new schema, so `helm rollback` is not enough to go back: you have to restore the database backup. The full procedure, with the role of the accounts and the agents, is in [Upgrade](../upgrade/).

Every chart value, with its explanation, is in the chart's `values.yaml`:

```sh
helm show values oci://ghcr.io/nachrivcost/charts/cloudminati --version <version>
```
