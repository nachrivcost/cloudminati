---
title: Copias y restauración
description: Qué respaldar, cómo hacer la copia y cómo restaurar una instancia completa en Compose y en Kubernetes.
section: operate
order: 2
alt: backups
---

## Qué hay que respaldar

Todo el estado vive en PostgreSQL: inventario, histórico, usuarios, sesiones, cola de trabajos y credenciales cifradas. Los contenedores no guardan nada, así que recrearlos no pierde datos. Cloudminati no hace copias por su cuenta: son responsabilidad de quien administra la base de datos.

Para restaurar una instancia hacen falta tres cosas, y ninguna sirve sin las otras:

| Qué | Dónde está | Por qué |
|---|---|---|
| La base de datos | Volumen `pgdata` (Compose), volumen de `<release>-postgresql` (Helm) o el servicio gestionado | Todo el estado. |
| La KEK, y la retirada si la copia se hizo a mitad de una rotación | `secrets/kek` (Compose) o el Secret de `kek.existingSecret` (Helm) | Descifra las credenciales de nube, las de registries y el secreto de OIDC. Nunca se guarda en la base de datos. |
| La configuración del despliegue | `.env`, `compose.override.yaml` y los ficheros de `COMPOSE_FILE`, y `tls/` (Compose); `values.yaml` y los Secrets que nombra (Helm) | Versión, endpoints, certificados y proxies de confianza. |

La contraseña de la base de datos solo hace falta si la base de datos es externa: la incluida se crea vacía con una contraseña nueva al restaurar.

Guarda la KEK fuera de la máquina y separada de las copias de la base de datos (por ejemplo, en el gestor de secretos del equipo): quien tenga las dos puede descifrar las credenciales de nube. **Sin la KEK, una copia de la base de datos no recupera las credenciales y la instancia no arranca con ella.** No hay otra forma de recuperarlas.

## Copia de la base de datos

`pg_dump` toma una foto coherente sin parar la instancia. Usa el formato personalizado (`-Fc`), que es el que espera la restauración de abajo, y guarda la copia fuera del directorio de la instalación, que es donde está la KEK.

Compose con la base de datos incluida, desde el directorio de la instalación (para que Compose lea su `.env`):

```sh
(umask 077; docker compose exec -T postgres pg_dump -U cloudminati -Fc cloudminati > /ruta/de/copias/cloudminati-$(date +%F).dump)
```

Kubernetes con la base de datos incluida (release `cloudminati` en el namespace `cloudminati`):

```sh
(umask 077; kubectl -n cloudminati exec cloudminati-postgresql-0 -- pg_dump -U cloudminati -Fc cloudminati > /ruta/de/copias/cloudminati-$(date +%F).dump)
```

Con una base de datos gestionada (RDS, Cloud SQL), usa las copias automáticas y la recuperación a un punto en el tiempo del servicio, o `pg_dump` desde una máquina con acceso. La base de datos restaurada se conecta como una externa.

Haz una copia antes de cada [actualización](../actualizar/): la versión anterior no arranca con el esquema nuevo, así que volver atrás significa restaurar.

## Restaurar una instancia

Se restaura sobre una base de datos vacía, con la misma KEK y la configuración guardada. La aplicación no debe arrancar antes de restaurar: si lo hace, crea un esquema vacío y `pg_restore` choca con él.

`pg_restore` sigue adelante tras un error si no se le indica lo contrario, y una base de datos a medias puede parecer buena. Por eso los comandos de abajo llevan `--single-transaction --exit-on-error`: o entra todo o no entra nada. Comprueba que terminan sin error (`echo $?` devuelve `0`).

### Docker Compose

1. En la máquina nueva, prepara el directorio como en [la instalación](../instalar-compose/), con estas diferencias:
   - Copia `compose.yaml`, `compose.tls.yaml` y `.env.example`, y además tu `compose.override.yaml` si lo tenías.
   - En vez de crear `.env`, copia el guardado. `CLOUDMINATI_IMAGE` tiene que ser la versión de la copia o una posterior.
   - Crea `secrets/` con los mismos permisos, pero copia en él la `kek` guardada en vez de generar una nueva. `db_password` puede ser nueva. Copia también `tls/` si lo usabas.
   - No arranques todavía ni crees el administrador: el administrador y los usuarios vienen en la copia.
2. Arranca solo PostgreSQL, espera a que esté listo y restaura:

   ```sh
   docker compose --profile bundled-db up -d --wait postgres
   docker compose exec -T postgres pg_restore -U cloudminati -d cloudminati --no-owner --single-transaction --exit-on-error < /ruta/de/copias/cloudminati-<fecha>.dump
   ```

3. Arranca el resto. Si la imagen es más nueva que la copia, `migrate` aplica las migraciones que falten.

   ```sh
   docker compose --profile bundled-db up -d
   ```

Con una base de datos externa, restaura desde una máquina con acceso antes del primer `docker compose up -d`:

```sh
pg_restore --no-owner --single-transaction --exit-on-error -d <URL> /ruta/de/copias/cloudminati-<fecha>.dump
```

Si la copia se hizo a mitad de una rotación de la KEK, la instancia necesita también la clave retirada: haz la rotación de Compose ([clave de cifrado](../clave-cifrado/#rotación)) con esa clave en `secrets/kek-retired` antes del paso 3.

### Kubernetes

1. Crea el namespace y el Secret de la KEK con la clave guardada:

   ```sh
   kubectl create namespace cloudminati
   kubectl -n cloudminati create secret generic cloudminati-kek --from-file=kek=./kek
   ```

2. Instala el chart con tu `values.yaml` pero sin pods de la aplicación, para que nadie cree el esquema antes de tiempo:

   ```sh
   helm install cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <versión> -n cloudminati -f values.yaml --set web.replicas=0 --set ingest.replicas=0 --set worker.replicas=0 --set worker.autoscaling.enabled=false
   ```

3. Espera a que la base de datos esté lista y restaura:

   ```sh
   kubectl -n cloudminati wait --for=condition=Ready pod/cloudminati-postgresql-0 --timeout=5m
   kubectl -n cloudminati exec -i cloudminati-postgresql-0 -- pg_restore -U cloudminati -d cloudminati --no-owner --single-transaction --exit-on-error < /ruta/de/copias/cloudminati-<fecha>.dump
   ```

4. Despliega los pods:

   ```sh
   helm upgrade cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <versión> -n cloudminati -f values.yaml
   ```

Con una base de datos externa, el paso 2 no hace falta: restaura en la base de datos vacía y después instala. Si la copia se hizo a mitad de una rotación, pon también la clave retirada en la clave `kek-retired` del Secret y añade `--set kek.retired=true`.

### Comprobar la restauración

- **El servidor arranca.** `docker compose ps` lo muestra en marcha (en Kubernetes, los pods pasan a `Running`). Si falta la KEK o no es la de la copia, se reinicia una y otra vez y su log dice `the database holds credentials encrypted with keys that are not loaded`, con la huella de la clave que espera.
- **Entras con los mismos usuarios.** Las sesiones que estaban abiertas cuando se hizo la copia vuelven a valer. Si restauras tras un incidente, ciérralas todas antes de arrancar la aplicación con `DELETE FROM sessions;` en la base de datos, o usuario a usuario en «Usuarios». También vuelven los tokens personales para agentes de IA, incluso los revocados: `DELETE FROM api_tokens;`. En ese caso, repasa además lo que cambió después de la copia: los usuarios desactivados, los roles, las contraseñas cambiadas y los agentes revocados vuelven a su estado anterior.
- **Las credenciales se descifran.** En «Conexiones», cada conexión con credenciales guardadas muestra su «Identidad hub». Un error que viene de AWS o GCP (por ejemplo, `InvalidClientTokenId` si la clave caducó) también demuestra que la credencial se descifró: un fallo de descifrado no llega a llamar a la nube.
- **Todo vuelve a funcionar solo.** Las cuentas se sincronizan en su siguiente turno, y los agentes siguen enviando con su token, que se guarda como hash en la base de datos. Si la instancia nueva tiene otra dirección, actualiza el DNS o la variable `CLOUDMINATI_INGEST_URL` de los agentes.
