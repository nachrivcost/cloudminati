---
title: Encryption key (KEK)
description: What the KEK protects, how to keep it, how to rotate it and what to do if it leaks.
section: operate
order: 3
alt: clave-cifrado
---

The KEK (key-encryption key) is 32 random bytes in base64, generated with `cloudminati keys generate`. Each stored secret is encrypted with its own data key, and the KEK encrypts those data keys (envelope encryption). The database only stores the KEK's fingerprint, never the key.

## Custody

- One copy outside the instance, with access limited to whoever administers Cloudminati.
- Kept apart from the database backups.
- The `ingest` pods, which accept the agents, do not mount it.

## Rotation

Rotating the KEK re-encrypts the data keys with the new one. The secrets themselves do not change, so the cost does not depend on their size. During the rotation, the old key is loaded as **retired**: it is only used to decrypt.

On Compose, with a few seconds of downtime:

```sh
cp secrets/kek secrets/kek-retired
docker run --rm ghcr.io/nachrivcost/cloudminati:<version> keys generate > secrets/kek
docker compose stop cloudminati
docker compose run --rm -v ./secrets/kek-retired:/run/secrets/kek-retired:ro -e CLOUDMINATI_KEK_RETIRED_FILE=/run/secrets/kek-retired cloudminati keys rotate
docker compose up -d
```

`keys rotate` logs how many secrets it re-encrypted. Once the server starts with only the new key, store it wherever you kept the old one and delete `secrets/kek-retired`. Keep the old copy until the database backups made with it expire.

On Kubernetes the rotation needs no downtime, with the KEK in a Secret of its own (`kek.existingSecret: cloudminati-kek`). If you set it in `kek.value`, move it to such a Secret first.

1. Put the new key under `kek` and the old one under `kek-retired` in the same Secret, and enable `kek.retired`:

   ```sh
   kubectl -n cloudminati create secret generic cloudminati-kek --from-literal=kek="$(docker run --rm ghcr.io/nachrivcost/cloudminati:<version> keys generate)" --from-file=kek-retired=./old-kek --dry-run=client -o yaml | kubectl apply -f -
   helm upgrade cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <version> -n cloudminati -f values.yaml --set kek.retired=true
   ```

2. Once the new pods are `Running`, rotate from one of them:

   ```sh
   kubectl -n cloudminati exec deploy/cloudminati-worker -c worker -- /cloudminati keys rotate
   ```

3. Remove `kek-retired` from the Secret and deploy again without `kek.retired`.

## If the KEK leaks

Rotating it protects the current database, but not older backups: whoever holds the leaked key and an older backup can decrypt the credentials in it. So, besides rotating the KEK, rotate the stored cloud credentials (hub access keys, service account keys, OIDC secret, registry credentials) and enter them again in the UI.
