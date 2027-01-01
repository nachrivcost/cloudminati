---
title: Agent
description: Install the read-only agent to inventory the software of your Docker machines and Kubernetes clusters.
section: connect
order: 3
alt: agente
---

## What the agent does

Cloud APIs tell you which machines and clusters exist, but not what runs inside them. The agent sends Cloudminati that internal inventory: the operating system, packages, runtimes and containers of a machine, or the workloads and image digests of a Kubernetes cluster. It only reads: it opens no ports, does not modify the host and sends no secrets.

| Where | How it is installed | What it sends |
|---|---|---|
| Machine with Docker | `docker run` | Host packages and running containers |
| Kubernetes cluster | Helm chart | Workloads and their image digests |

Each agent chooses how its report travels:

- **`https`** (default): it sends the report to your instance's agent endpoint with a token. The machine or cluster needs outbound HTTPS to that endpoint.
- **`bucket`**: it leaves the report in a bucket in its own AWS account or GCP project, and Cloudminati reads it on every sync. Useful for networks without internet access. It uses no token, only the identity of the machine or pod.

## Images, versions and signature

- Image: `ghcr.io/nachrivcost/cloudminati-agent:<version>`, for amd64 and arm64.
- Chart: `oci://ghcr.io/nachrivcost/charts/cloudminati-agent`, version `<version>`.

Use the same version as your instance: a newer agent can send fields the instance rejects.

### Verify the signature

Images and charts are signed with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) (v3) without a project key: the signature proves that GitHub Actions built them in this repository from the tag of that version, and it is recorded in Sigstore's public log. Check it before installing or upgrading:

```bash
cosign verify ghcr.io/nachrivcost/cloudminati-agent:<version> \
  --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<version> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
cosign verify ghcr.io/nachrivcost/charts/cloudminati-agent:<version> \
  --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<version> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

If verification fails (no signature, or signed by someone else), do not install it. To pin what you verified, install by the digest that `cosign verify` prints (`cloudminati-agent@sha256:…`).

Each image also carries its SBOM (SPDX) and provenance as BuildKit attestations, one per architecture:

```bash
docker buildx imagetools inspect ghcr.io/nachrivcost/cloudminati-agent:<version> --format '{{ json .SBOM }}'
```

## Machines with Docker

**Requirements:** Linux with Docker 25 or later and kernel 5.12 or later. Check with `docker version --format '{{.Server.Version}}'` and `uname -r`. With older versions the host mount is not read-only and the agent refuses to start. Amazon Linux 2 (kernel 5.10) does not qualify.

The agent runs as UID 65532, with no capabilities other than `DAC_READ_SEARCH` (read host files without being able to write them), and the host's root file system mounted read-only.

### `https` transport

1. In Cloudminati, go to **Agents** → **Add agent**, type **Machine**. Copy the token (`coa_…`): it is shown only once.
2. On the machine, store the token so that only the agent's user can read it:

   ```bash
   sudo install -d -m 0755 /etc/cloudminati
   echo 'coa_…' | sudo install -m 0400 -o 65532 -g 65532 /dev/stdin /etc/cloudminati/agent-token
   ```

3. Start the agent:

   ```bash
   docker run -d --name cloudminati-agent --restart unless-stopped --uts host \
     --read-only --tmpfs /tmp --cap-drop ALL --cap-add DAC_READ_SEARCH \
     --security-opt no-new-privileges --security-opt label=disable \
     -v /:/host:ro -v /etc/cloudminati/agent-token:/run/token:ro \
     -e CLOUDMINATI_INGEST_URL=https://<agent-endpoint> \
     ghcr.io/nachrivcost/cloudminati-agent:<version>
   ```

   Do not remove options or add `--init`: each one is part of the read-only guarantee, and with `--init` the agent loses the capability it needs.

4. Check that it sent its first report (it can take up to 2 minutes after start):

   ```bash
   docker logs cloudminati-agent
   ```

   In **Agents** it turns "Active" and links itself to its machine if Cloudminati inventories it (by instance id, IP or hostname). Otherwise, link it by hand with **Link**.

If the endpoint uses a certificate from a private CA, mount its PEM and add to the command:

```bash
-v /path/ca.pem:/run/ca.pem:ro -e CLOUDMINATI_CA_FILE=/run/ca.pem
```

### `bucket` transport

First prepare the bucket and the machine's permissions: on [AWS](../connect-aws/#agent-mailbox-optional) or on [GCP](../connect-gcp/#agent-mailbox-optional). Then run the same command without token or endpoint:

```bash
docker run -d --name cloudminati-agent --restart unless-stopped --uts host \
  --read-only --tmpfs /tmp --cap-drop ALL --cap-add DAC_READ_SEARCH \
  --security-opt no-new-privileges --security-opt label=disable \
  -v /:/host:ro \
  -e CLOUDMINATI_BUCKET=s3://cloudminati-agents-<account-id> \
  ghcr.io/nachrivcost/cloudminati-agent:<version>
```

On GCP, `gs://cloudminati-agents-<project-id>`. Bucket agents have no token: their first report registers them, and they show up in **Agents** after the account's next sync. There they are viewed, linked and revoked like any other. If a report is rejected, the agent shows the reason.

Every machine with write access to the bucket can replace the report of any other in the same account. If the machines of an account do not trust each other, use the `https` transport, where each one has its own token.

### Privileged mode (optional)

Only if you need to inventory images built on the machine itself or from registries the instance cannot reach. **It is equivalent to giving the agent root on the host**: mounting the socket with `:ro` protects nothing. Add to the command:

```bash
-v /var/run/docker.sock:/var/run/docker.sock --group-add "$(stat -c %g /var/run/docker.sock)" \
-e CLOUDMINATI_PRIVILEGED=true --tmpfs /tmp:size=4g
```

`/tmp` must fit the largest image, which is exported there to be scanned. The UI flags these agents as "Privileged".

### Update and uninstall

To update, remove the container and run the command again with the new version, always after upgrading the instance ([Upgrade](../upgrade/#3-the-agents)):

```bash
docker rm -f cloudminati-agent
```

To uninstall, also remove the token:

```bash
sudo rm -r /etc/cloudminati
```

When you uninstall, revoke the agent in **Agents** to invalidate its token. Revoking also unlinks it: its inventory is no longer shown on the machine.

### The agent's client

When you create an agent you can choose its client: it will only link to machines and clusters in that client's accounts. Without a client, it searches all of them. If your instance has several clients, always choose one, because whoever holds the token could pose as a machine of another client.

## Kubernetes clusters

**Requirements:** Kubernetes 1.27 or later and Helm 3.8 or later.

The chart creates a one-replica Deployment, with no ports and no Service, that meets the Pod Security *restricted* profile. Its ClusterRole only lets it list pods, nodes, replicasets, jobs and cert-manager `Certificate` resources, and read the `kube-system` namespace; secrets only with the optional modes below. Listing pods gives access to the `env` values of their containers: the agent only decodes name and image, but whoever compromises its pod could read them.

### `https` transport

1. In Cloudminati, **Agents** → **Add agent**, type **Cluster**. Copy the token.
2. Install:

   ```bash
   kubectl create namespace cloudminati
   kubectl -n cloudminati create secret generic cloudminati-agent-token --from-literal=token='coa_…'
   helm install cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <version> \
     -n cloudminati --set ingest.url=https://<agent-endpoint> --set token.existingSecret=cloudminati-agent-token
   ```

   With a private CA, add `--set-file ingest.caBundle=ca.pem`.

### `bucket` transport

No token: the pod uses the identity of its ServiceAccount (`cloudminati-agent` in the `cloudminati` namespace with the commands below).

**EKS with Pod Identity** (needs the `eks-pod-identity-agent` add-on). Create an IAM role with this trust relationship and the account's `CloudminatiAgentWriter` policy:

```json
{"Version": "2012-10-17", "Statement": [{"Effect": "Allow",
  "Principal": {"Service": "pods.eks.amazonaws.com"}, "Action": ["sts:AssumeRole", "sts:TagSession"]}]}
```

```bash
aws eks create-pod-identity-association --cluster-name <cluster> --namespace cloudminati \
  --service-account cloudminati-agent --role-arn arn:aws:iam::<account-id>:role/<role>
helm install cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <version> \
  -n cloudminati --create-namespace --set transport=bucket --set bucket.name=s3://cloudminati-agents-<account-id> \
  --set bucket.region=<bucket-region>
```

**EKS with IRSA:** the same role with the trust of the cluster's OIDC provider, and in the chart:

```bash
--set 'serviceAccount.annotations.eks\.amazonaws\.com/role-arn=arn:aws:iam::<account-id>:role/<role>'
```

**GKE with Workload Identity** (enabled on the cluster and the node pool). Grant the Kubernetes ServiceAccount access to the bucket directly:

```bash
gcloud storage buckets add-iam-policy-binding gs://cloudminati-agents-<project-id> --role roles/storage.objectUser \
  --member "principal://iam.googleapis.com/projects/<project-number>/locations/global/workloadIdentityPools/<project-id>.svc.id.goog/subject/ns/cloudminati/sa/cloudminati-agent"
helm install cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <version> \
  -n cloudminati --create-namespace --set transport=bucket --set bucket.name=gs://cloudminati-agents-<project-id>
```

### Check, update and uninstall

```bash
kubectl -n cloudminati logs deploy/cloudminati-agent
helm upgrade cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <new-version> -n cloudminati --reuse-values
helm uninstall cloudminati-agent -n cloudminati
```

The cluster is linked automatically by its ARN or self-link, by its name or, on EKS, by the instances of its nodes. To help linking, set `--set cluster.name=<name>` or `--set cluster.id=<ARN or self-link>`.

### Scan with the cluster's `imagePullSecrets` (optional)

By default, the instance scans images by pulling them from their registry. Images from a registry only the cluster can reach, or from a third-party private registry with no credentials in the instance, are left as inaccessible. With this mode, the agent reads the pods' `imagePullSecrets` and scans inside the cluster the images that need them:

```bash
helm upgrade cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <version> -n cloudminati --reuse-values --set imageScan.pullSecrets.enabled=true
```

- **Permissions:** the ClusterRole gains `get` on secrets in every namespace (never `list`). The agent only requests the secrets the pods name and only uses those of type `kubernetes.io/dockerconfigjson` and `kubernetes.io/dockercfg`, with the kubelet's rules to match registry and path. Whoever compromises the agent's pod could read any secret whose name they know: enable it only if you need it.
- **What leaves the cluster:** only each image's packages (name, version, type and path) and its operating system; never the secret or file contents. The instance keeps that inventory apart and only uses it if it cannot read the image itself.
- **Resources:** each image is downloaded to an `emptyDir` at `/tmp` (`imageScan.pullSecrets.tmpSize`, 6Gi by default; the compressed image can take up to a third of it) and the memory limit becomes `imageScan.pullSecrets.memoryLimit` (1Gi by default). Each digest is scanned once while the pod lives; if the pod restarts, images are scanned again.
- Images without a secret that matches their registry (public ones, or ECR with the nodes' role) are still scanned by the instance. A registry with a certificate from a private CA cannot be read from the agent yet.
- **HTTPS:** the agent only sends the credential to a registry with TLS. For an internal one without TLS, `--set imageScan.pullSecrets.allowHTTP=true`: the credential travels in clear over the cluster network.

### Cluster TLS certificates

The agent reads cert-manager `Certificate` resources when the CRD exists: names, requested key algorithm and expiry date, without a fingerprint. To also send the fingerprint, issuer and signature algorithm of each `tls.crt`, and to see the TLS secrets cert-manager does not manage:

```bash
helm upgrade cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <version> -n cloudminati --reuse-values --set certificates.readTLSSecrets=true
```

- **Permissions:** the ClusterRole gains `list` on secrets in every namespace, because the API cannot restrict `list` to one type. The agent only requests `kubernetes.io/tls` secrets; the response includes `tls.key`, which the agent discards as it reads it.
- **What leaves the cluster:** only certificate metadata (SHA-256 fingerprint, subject, issuer, SANs, dates and algorithms), never the key or the secret contents.

## Agent variables

| Variable | Default | Use |
|---|---|---|
| `CLOUDMINATI_INGEST_URL` | | Agent endpoint (`https`). Required when there is no bucket. |
| `CLOUDMINATI_AGENT_TOKEN_FILE` | `/run/token` | File with the token. |
| `CLOUDMINATI_CA_FILE` | | PEM of a private CA for the endpoint. |
| `CLOUDMINATI_BUCKET` | | `s3://name` or `gs://name`: `bucket` transport. |
| `CLOUDMINATI_BUCKET_REGION` | the machine's Region | Region of the S3 bucket. |
| `CLOUDMINATI_REPORT_INTERVAL` | `6h` | Time between reports; minimum `10m`. |
| `CLOUDMINATI_REPORT_PATHS` | `true` | Include each package's path. |
| `CLOUDMINATI_PRIVILEGED` | `false` | Privileged mode through the Docker socket. |
| `CLOUDMINATI_DOCKER_DATA_ROOT` | the one in `daemon.json` | Docker's `data-root` if it is not the standard one. |
| `CLOUDMINATI_CERT_PATHS` | empty | Absolute host paths, comma separated, searched for TLS certificates besides `/etc/ssl`, `/etc/pki`, `/etc/letsencrypt`, `/etc/nginx`, `/etc/apache2`, `/etc/httpd`, `/etc/haproxy`, `/opt` and `/srv`. Only their metadata is sent; keys are never opened. |
| `CLOUDMINATI_CLUSTER_ID` | | Cluster agent: EKS ARN or GKE self-link, to link it. |
| `CLOUDMINATI_CLUSTER_NAME` | | Cluster agent: cluster name, to link it. |
| `CLOUDMINATI_PULL_SECRETS` | `false` | Cluster agent: scan with the `imagePullSecrets`. |
| `CLOUDMINATI_SCAN_TMP_LIMIT` | `6Gi` | Temporary space of one scan in that mode. |
| `CLOUDMINATI_SCAN_MEMORY_LIMIT` | automatic | Maximum memory of the scan, for example `2Gi`. By default, three quarters of the container's limit or half of the machine, between 384 MiB and 4 GiB. |

The Helm chart sets the cluster agent's variables from its values. To see the report without sending it, add `--dry-run` after the image in the `docker run` command.

## Troubleshooting

| Message | Cause |
|---|---|
| `unsafe container: the agent could modify the host` | The host is not read-only: Docker older than 25, kernel older than 5.12, an option removed from the command, or a socket with `0666` permissions. The log names the path. |
| `restricted: true` in the report | The container does not have `DAC_READ_SEARCH` in effect (Docker 20.10, or `--cap-add` removed). Applications in private paths and the containers are missing. |
| `read the agent token` | The file does not exist or is not owned by UID 65532. |
| `report failed; retrying` | The endpoint does not answer or rejects the report; the reason follows. It retries with growing waits up to 30 minutes. |
| `the scan needed more than … of memory`, `the scan used more than … of temporary space` | The scan went over its limits and no report is sent. If the machine has a lot of software, raise `CLOUDMINATI_SCAN_MEMORY_LIMIT` or the size of `/tmp` (`--tmpfs /tmp:size=2g`); otherwise, look for a tampered file. |
| `pull secret not read` | `imagePullSecrets` mode: the secret the pod names does not exist, or the ClusterRole lacks `get` on secrets. |
| `image not scanned in the cluster` | The registry rejected every matching credential, the image does not fit in `tmpSize`, or the scan took longer than 10 minutes. |

An agent that stops reporting turns "Stale" in **Agents** after 24 hours without reports; the threshold can be changed on the same page.
