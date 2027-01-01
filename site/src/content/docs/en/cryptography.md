---
title: Cryptographic inventory and CBOM
description: Which keys and TLS configurations Cloudminati reads, how it classifies them against quantum computers and how to export a CycloneDX CBOM.
section: guides
order: 5
alt: criptografia
---

## What it collects

Cloudminati reads the cryptography the clouds expose through their APIs, with the same read-only role as the rest of the inventory:

| Source | What it records |
|---|---|
| AWS KMS and Google Cloud KMS | Each key as a resource of type `crypto_key`: algorithm, size, curve or parameter set, usage, state and whether the customer or the provider manages it. Never the key material. |
| AWS load balancers (ALB, NLB) | Each HTTPS or TLS listener with its security policy, the TLS versions and cipher suites it accepts and whether it offers post-quantum key exchange. |
| CloudFront | The minimum TLS version of each distribution, translated with the CloudFront protocol table. A distribution with the default certificate accepts TLS 1.0. |
| Google Cloud load balancers | The SSL policy of each HTTPS or SSL proxy, or the default one (TLS 1.0 and above) when it has none. |
| Certificates | The [certificates](../search-syntax/#tls-certificates) already in the inventory, with their key and signature algorithms. |

It does not analyse application code or the TLS an application terminates itself: only what the cloud configures.

## Quantum-vulnerable keys

A large enough quantum computer would break RSA and elliptic curve cryptography, so every RSA, EC, Ed25519 or SM2 key counts as quantum-vulnerable. Symmetric keys (AES, HMAC) and the post-quantum algorithms (ML-DSA, ML-KEM, SLH-DSA) count as quantum-safe. For TLS, Cloudminati records whether TLS 1.3 offers a hybrid post-quantum key exchange (for example `X25519MLKEM768`), which protects today's traffic from being recorded now and decrypted later.

The overview of each client, project and account shows the KMS keys, the quantum-vulnerable ones, the TLS endpoints, the weak ones and those without post-quantum key exchange. Each figure opens the matching search: `key:quantum-vulnerable`, `tls:weak`, `tls:no-pq` and the rest are in the [search guide](../search-syntax/#keys-and-tls).

## TLS policy

A listener is weak when it accepts a TLS version older than the policy minimum (TLS 1.2 by default) or a cipher suite whose name contains a weak part (RC4, DES, 3DES, NULL, EXPORT and anon by default). An administrator changes it with **TLS policy** on the **Certificates** page. Like the certificate policy, it applies when you read: changing it recalculates nothing and raises no alerts.

## Export the CBOM

A CBOM (Cryptography Bill of Materials) lists the cryptographic assets of a system in a standard format. **Download CBOM**, in the Cryptography block of each overview, downloads the one of that scope in CycloneDX 1.7 JSON. It contains:

- one algorithm component per distinct algorithm, with the CycloneDX registry name, primitive, curve, classical security level and NIST quantum security level;
- one key per KMS key and one certificate per fingerprint, linked to their algorithms;
- one protocol component per TLS policy and version, with its cipher suites, their IANA identifiers and the post-quantum groups documented by each provider;
- under `evidence.occurrences` of each asset, the ARN or self link of every resource where it is found, with its client, project and account.

The same file comes from the API, and from the `get_cbom` tool of the [MCP endpoint](../ai-agents/):

```bash
curl -b cookies.txt "https://cloudminati.example.com/api/cbom?client_id=12" -o cbom.cdx.json
```

Without `client_id`, `project_id` or `account_id` it covers the whole instance. Deleted resources are left out.

## Permissions and cost

Reading keys and TLS policies needs the permissions listed in [Connect AWS accounts](../connect-aws/) and [Connect GCP projects](../connect-gcp/). An account with the previous role keeps syncing: TLS is shown as unavailable and the account page warns that the role is outdated until you update it.

KMS reads go through the key policy as well as IAM. A key whose policy does not delegate to IAM appears without its metadata, and the sync does not fail. AWS bills KMS requests above a free tier of 20,000 a month per account, shared with the account's own workloads; Cloudminati makes about one request per region and sync, plus two per customer managed key. That is an estimate, not a measurement.
