---
title: Clave de cifrado (KEK)
description: Qué protege la KEK, cómo custodiarla, cómo rotarla y qué hacer si se filtra.
section: operate
order: 3
alt: encryption-key
---

La KEK (clave de cifrado de claves) son 32 bytes aleatorios en base64, generados con `cloudminati keys generate`. Cada secreto guardado se cifra con su propia clave de datos, y la KEK cifra esas claves de datos (cifrado envolvente). La base de datos solo guarda la huella de la KEK, nunca la clave.

## Custodia

- Una copia fuera de la instancia, con acceso restringido a quien administra Cloudminati.
- Separada de las copias de la base de datos.
- Los pods `ingest`, que reciben a los agentes, no la montan.

## Rotación

Rotar la KEK vuelve a cifrar las claves de datos con la nueva. Los secretos en sí no cambian, así que el coste no depende de su tamaño. Durante la rotación, la clave antigua se carga como **retirada**: solo sirve para descifrar.

En Compose, con una parada de unos segundos:

```sh
cp secrets/kek secrets/kek-retired
docker run --rm ghcr.io/nachrivcost/cloudminati:<versión> keys generate > secrets/kek
docker compose stop cloudminati
docker compose run --rm -v ./secrets/kek-retired:/run/secrets/kek-retired:ro -e CLOUDMINATI_KEK_RETIRED_FILE=/run/secrets/kek-retired cloudminati keys rotate
docker compose up -d
```

`keys rotate` escribe en el log cuántos secretos ha vuelto a cifrar. Cuando el servidor arranque solo con la clave nueva, guárdala donde guardabas la antigua y borra `secrets/kek-retired`. Conserva la copia antigua hasta que caduquen las copias de la base de datos hechas con ella.

En Kubernetes la rotación se hace sin parada, con la KEK en un Secret propio (`kek.existingSecret: cloudminati-kek`). Si la pusiste en `kek.value`, pásala antes a un Secret así.

1. Pon la clave nueva en `kek` y la antigua en `kek-retired` del mismo Secret, y activa `kek.retired`:

   ```sh
   kubectl -n cloudminati create secret generic cloudminati-kek --from-literal=kek="$(docker run --rm ghcr.io/nachrivcost/cloudminati:<versión> keys generate)" --from-file=kek-retired=./kek-antigua --dry-run=client -o yaml | kubectl apply -f -
   helm upgrade cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <versión> -n cloudminati -f values.yaml --set kek.retired=true
   ```

2. Cuando los pods nuevos estén en `Running`, rota desde uno de ellos:

   ```sh
   kubectl -n cloudminati exec deploy/cloudminati-worker -c worker -- /cloudminati keys rotate
   ```

3. Quita `kek-retired` del Secret y vuelve a desplegar sin `kek.retired`.

## Si la KEK se filtra

Rotarla protege la base de datos actual, pero no las copias antiguas: quien tenga la clave filtrada y una copia anterior puede descifrar las credenciales que había en ella. Así que, además de rotar la KEK, rota las credenciales de nube guardadas (claves de acceso del hub, claves de cuentas de servicio, secreto de OIDC, credenciales de registries) y vuelve a introducirlas en la UI.
