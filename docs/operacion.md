# Guía de operación

Para quien instala y mantiene una instancia de Cloudminati. Cada apartado remite a la guía detallada cuando la hay.

| Tarea | Dónde |
|---|---|
| Instalar en una máquina (Docker Compose) | [deploy/compose/README.md](../deploy/compose/README.md) |
| Instalar en Kubernetes (Helm) | [deploy/helm/cloudminati/README.md](../deploy/helm/cloudminati/README.md) |
| Dar de alta cuentas AWS y proyectos GCP | [deploy/onboarding/README.md](../deploy/onboarding/README.md) |
| Instalar agentes en máquinas y clusters | [docs/agente.md](agente.md) |
| Añadir un proveedor (desarrolladores) | [docs/proveedores.md](proveedores.md) |
| Escribir migraciones (desarrolladores) | [docs/migraciones.md](migraciones.md) |

## 1. Qué hay que respaldar

Todo el estado vive en PostgreSQL: inventario, histórico, usuarios, sesiones, cola de trabajos y credenciales cifradas. Los contenedores no guardan nada; recrearlos no pierde datos. Cloudminati no hace copias: son responsabilidad de quien administra la base de datos.

Para restaurar una instancia hacen falta tres cosas, y ninguna sirve sin las otras:

| Qué | Dónde está | Por qué |
|---|---|---|
| La base de datos | volumen `pgdata` (Compose), PVC de `<release>-postgresql` (Helm) o el servicio gestionado | Todo el estado. |
| La KEK, y la retirada si la copia se hizo a mitad de una rotación | `secrets/kek` (Compose) o el Secret de `kek.existingSecret` (Helm) | Descifra las credenciales de nube, de registries y el secreto de OIDC. Nunca se guarda en la BD. |
| La configuración de despliegue | `.env`, `compose.override.yaml` y los ficheros de `COMPOSE_FILE`, y `tls/` (Compose); `values.yaml` y los Secrets que nombra (Helm) | Versión, endpoints, certificados, proxies de confianza. |

La contraseña de la BD (`secrets/db_password` o el Secret de `externalDatabase.existingSecret`) solo hace falta si la BD es externa: la incluida se crea vacía con una contraseña nueva.

Guarda la KEK fuera de la máquina y separada de las copias de la BD (por ejemplo, en el gestor de secretos del equipo): quien tenga las dos puede descifrar las credenciales de nube. **Sin la KEK, una copia de la BD no recupera las credenciales y la instancia no arranca con ella**; no hay otra forma de recuperarlas.

## 2. Copia de la base de datos

`pg_dump` toma una foto coherente sin parar la instancia. El formato personalizado (`-Fc`) es el que usa la restauración de abajo. Guarda la copia fuera del directorio de la instalación, que es donde está la KEK.

Compose con la BD incluida, desde el directorio de la instalación (para que Compose lea su `.env`):

```bash
(umask 077; docker compose exec -T postgres pg_dump -U cloudminati -Fc cloudminati > /ruta/de/copias/cloudminati-$(date +%F).dump)
```

Helm con la BD incluida (release `cloudminati` en el namespace `cloudminati`):

```bash
(umask 077; kubectl -n cloudminati exec cloudminati-postgresql-0 -- pg_dump -U cloudminati -Fc cloudminati > /ruta/de/copias/cloudminati-$(date +%F).dump)
```

BD gestionada (RDS, Cloud SQL): usa las copias automáticas y la recuperación a un punto en el tiempo del servicio, o `pg_dump` desde una máquina con acceso. La BD restaurada se conecta como una externa.

Antes de cada actualización, haz una copia: la versión anterior no arranca con el esquema nuevo, así que volver atrás es restaurar.

## 3. Restaurar una instancia

Se restaura sobre una base de datos vacía, con la misma KEK y la configuración guardada. La aplicación no debe arrancar antes de la restauración: si lo hace, crea un esquema vacío y `pg_restore` choca con él.

`pg_restore` sigue adelante tras un error si no se le dice lo contrario, y una BD a medias puede parecer buena. Por eso los comandos de abajo llevan `--single-transaction --exit-on-error`: o entra todo, o nada. Comprueba que terminan sin error (`echo $?` da `0`).

### Docker Compose

1. En la máquina nueva, sigue [deploy/compose/README.md](../deploy/compose/README.md) con estos cambios:
   - Paso 1: copia solo `compose.yaml`, `compose.tls.yaml` y `.env.example`, más tu `compose.override.yaml` guardado si lo tenías.
   - Paso 2: igual.
   - Paso 3: en vez de crear `.env`, copia el guardado. `CLOUDMINATI_IMAGE` debe ser la versión de la copia o una posterior.
   - Paso 4: crea `secrets/` como dice, pero copia ahí la `kek` guardada en vez de generar una. `db_password` puede ser nueva. Copia también `tls/` si lo usabas.
   - Pasos 5 y 6: no los hagas; se sustituyen por los dos siguientes. El administrador y los usuarios vienen en la copia.
2. Arranca solo PostgreSQL, espera a que esté listo y restaura:

   ```bash
   docker compose --profile bundled-db up -d --wait postgres
   docker compose exec -T postgres pg_restore -U cloudminati -d cloudminati --no-owner --single-transaction --exit-on-error < /ruta/de/copias/cloudminati-<fecha>.dump
   ```

3. Arranca el resto: `docker compose --profile bundled-db up -d`. `migrate` aplica las migraciones que falten si la imagen es más nueva que la copia.

Con BD externa, restaura con `pg_restore --no-owner --single-transaction --exit-on-error -d <URL>` desde una máquina con acceso antes del primer `docker compose up -d`.

Si la copia se hizo a mitad de una rotación de la KEK, la instancia necesita también la clave retirada: haz la rotación de Compose del apartado 4 con esa clave en `secrets/kek-retired` antes del paso 3.

### Kubernetes

1. Crea el namespace y el Secret de la KEK con la clave guardada (el de la instalación en [el README del chart](../deploy/helm/cloudminati/README.md), con tu fichero en vez de `keys generate`):

   ```bash
   kubectl create namespace cloudminati
   kubectl -n cloudminati create secret generic cloudminati-kek --from-file=kek=./kek
   ```

2. Instala el chart con tu `values.yaml` pero sin pods de la aplicación, para que nadie cree el esquema antes de tiempo:

   ```bash
   helm install cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <versión> -n cloudminati -f values.yaml --set web.replicas=0 --set ingest.replicas=0 --set worker.replicas=0 --set worker.autoscaling.enabled=false
   ```

3. Espera a que la BD esté lista y restaura:

   ```bash
   kubectl -n cloudminati wait --for=condition=Ready pod/cloudminati-postgresql-0 --timeout=5m
   kubectl -n cloudminati exec -i cloudminati-postgresql-0 -- pg_restore -U cloudminati -d cloudminati --no-owner --single-transaction --exit-on-error < /ruta/de/copias/cloudminati-<fecha>.dump
   ```

4. Despliega los pods: `helm upgrade cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <versión> -n cloudminati -f values.yaml`.

Con BD externa, el paso 2 no hace falta: restaura en la BD vacía y luego instala. Si la copia se hizo a mitad de una rotación, pon también la clave retirada en `kek-retired` del Secret y añade `--set kek.retired=true` (apartado 4).

### Comprobar la restauración

- El servidor arranca: `docker compose ps` lo muestra `running` (en Kubernetes, los pods pasan a `Running`). Si falta la KEK o no es la de la copia, se reinicia una y otra vez y su log (`docker compose logs cloudminati`, `kubectl logs`) dice `the database holds credentials encrypted with keys that are not loaded` con la huella de la clave que espera.
- Entras con los mismos usuarios. Las sesiones que estaban abiertas cuando se hizo la copia vuelven a valer: si restauras tras un incidente, ciérralas todas con `DELETE FROM sessions;` en la BD antes de arrancar la aplicación (o usuario a usuario en «Usuarios»). También vuelven los tokens personales de `/mcp`, incluso los revocados: `DELETE FROM api_tokens;`. En ese caso, repasa además lo que cambió después de la copia: los usuarios desactivados, los roles, las contraseñas cambiadas y los agentes revocados vuelven a su estado anterior.
- En Conexiones, cada conexión con credenciales guardadas muestra su «Identidad hub». Un error que viene de AWS o GCP (por ejemplo, `InvalidClientTokenId` si la clave caducó) también demuestra que la credencial se descifró; un fallo de descifrado no llega a llamar a la nube.
- Las cuentas vuelven a sincronizarse solas en su siguiente turno, y los agentes siguen enviando con su token, que se guarda como hash en la BD. Si la instancia nueva tiene otra dirección, actualiza el DNS o `CLOUDMINATI_INGEST_URL` en los agentes.

## 4. La KEK

La KEK son 32 bytes aleatorios en base64 (`cloudminati keys generate`). Cifra las claves de datos de cada secreto (cifrado envolvente); la BD solo guarda su huella.

### Custodia

- Una copia fuera de la instancia, con acceso restringido a quien administra Cloudminati.
- Separada de las copias de la BD.
- Los pods `ingest`, que reciben a los agentes, no la montan.

### Rotación

Rotar la KEK vuelve a cifrar las claves de datos con una nueva; los secretos no cambian y el coste no depende de su tamaño. Durante la rotación la clave antigua va como **retirada**: solo descifra.

En Compose, con una parada de unos segundos:

```bash
cp secrets/kek secrets/kek-retired
docker run --rm ghcr.io/nachrivcost/cloudminati:<versión> keys generate > secrets/kek
docker compose stop cloudminati
docker compose run --rm -v ./secrets/kek-retired:/run/secrets/kek-retired:ro -e CLOUDMINATI_KEK_RETIRED_FILE=/run/secrets/kek-retired cloudminati keys rotate
docker compose up -d
```

`keys rotate` escribe en el log cuántos secretos ha vuelto a cifrar. Cuando el servidor arranque solo con la nueva, guarda la KEK nueva donde guardabas la antigua y borra `secrets/kek-retired` (y la copia antigua cuando caduquen las copias de la BD hechas con ella).

En Kubernetes, sin parada, con la KEK en un Secret propio (`kek.existingSecret: cloudminati-kek`). Si la pusiste en `kek.value`, pásala antes a un Secret así.

1. Pon la clave nueva en `kek` y la antigua en `kek-retired` del mismo Secret, y activa `kek.retired`:

   ```bash
   kubectl -n cloudminati create secret generic cloudminati-kek --from-literal=kek="$(docker run --rm ghcr.io/nachrivcost/cloudminati:<versión> keys generate)" --from-file=kek-retired=./kek-antigua --dry-run=client -o yaml | kubectl apply -f -
   helm upgrade cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <versión> -n cloudminati -f values.yaml --set kek.retired=true
   ```

2. Cuando los pods nuevos estén `Running`, rota desde uno de ellos: `kubectl -n cloudminati exec deploy/cloudminati-worker -c worker -- /cloudminati keys rotate`.
3. Quita `kek-retired` del Secret y despliega sin `kek.retired`.

### Si la KEK se filtra

Rotarla protege la BD de ahora, pero no las copias antiguas: quien tenga la clave filtrada y una copia anterior puede descifrar las credenciales que había en ella. Rota también las credenciales de nube guardadas (claves de acceso del hub, claves de cuentas de servicio, secreto de OIDC, credenciales de registries) y vuelve a introducirlas en la UI.

## 5. Escalado

La instancia tiene tres roles: `web` (UI y API), `ingest` (endpoint de agentes) y `worker` (syncs, auditoría, escaneo de imágenes y tareas periódicas). En Compose corren en un contenedor; en Helm, cada uno en su Deployment.

Referencia medida: 5.000 cuentas con 1 M de recursos activos se sincronizan dentro de la hora con 20 usuarios buscando a la vez (p95 de 0,62 s) en una máquina de 4 vCPU y 8 GB para la aplicación con todos los roles, y PostgreSQL aparte con 4 vCPU y 16 GB. El cuello de botella fue siempre la CPU de la base de datos.

Perfiles más pequeños, con PostgreSQL en la misma máquina: hasta 100 cuentas en 2 vCPU y 2 GB, y hasta 1.000 en 2 vCPU y 4 GB (búsqueda p95 de 0,22 s). En todos la sync más antigua se queda en unos 50 min y las primeras syncs de una instancia nueva tardan lo que el intervalo.

Qué mirar en las métricas (puerto 9464, `/metrics`):

| Métrica | Qué indica |
|---|---|
| `cloudminati_sync_max_age_seconds` | Antigüedad del dato más viejo. Por encima de 3.600 s, no da tiempo a sincronizar todo en una hora. |
| `cloudminati_sync_overdue_accounts` | Cuentas sin sync en la última hora. |
| `cloudminati_queue_lag_seconds` | Cuánto lleva esperando el trabajo más antiguo de la cola. Si crece, faltan workers. |
| `cloudminati_active_accounts` | Cuentas que se sincronizan periódicamente. |

Cómo escalar:

- **Syncs atrasadas con la cola esperando**: más trabajos a la vez (`CLOUDMINATI_WORKER_CONCURRENCY`, 64 por defecto; `config.workerConcurrency` en Helm) o más réplicas de `worker` (`worker.replicas` o `worker.autoscaling`). Las réplicas se reparten la cola en la BD; una sola hace de planificador.
- **Syncs atrasadas sin cola**: el intervalo es `CLOUDMINATI_SYNC_INTERVAL` (50 min por defecto); no lo subas de 60 min si quieres datos de menos de una hora.
- **Búsquedas lentas**: casi siempre es la CPU de la BD. Escala PostgreSQL antes que `web`.
- **Escaneo de imágenes**: uno a la vez por proceso (`CLOUDMINATI_SCANNER_CONCURRENCY`); cada escaneo necesita en disco temporal hasta `CLOUDMINATI_SCANNER_TMP_DIR_LIMIT` (10 GiB por defecto) y su memoria se limita sola según el contenedor o la máquina (`CLOUDMINATI_SCANNER_MEMORY_LIMIT` la fija, p. ej. `2GiB`).
- **Informes de agentes**: `ingest` procesa hasta cuatro informes normales y uno grande a la vez, y responde `503` a los que esperan más de 30 s; los agentes reintentan solos. Dale 1 GiB de memoria por réplica.
- **Conexiones a la BD**: cada proceso abre como máximo el mayor de 4 o su número de núcleos ([pgxpool](https://pkg.go.dev/github.com/jackc/pgx/v5/pgxpool#ParseConfig)). Al añadir réplicas, comprueba que caben en `max_connections` de PostgreSQL.

## 6. Mantenimiento de PostgreSQL

Cloudminati hace su propia limpieza:

- El histórico de cambios (`change_events`) está particionado por mes. El servidor crea las particiones de los dos meses siguientes y la tarea diaria de retención borra las que superan el plazo (página «Retención»: 365 días de histórico y 90 de recursos eliminados por defecto) con `DROP TABLE`, que no deja filas muertas.
- Los recursos eliminados que superan el plazo y los eventos de auditoría de más de 7 días se borran en lotes, y la cola borra sola los trabajos terminados. Esos borrados dejan filas muertas que limpia **autovacuum**: no lo desactives.

Lo que hace falta de tu parte:

- PostgreSQL 16 o superior con `pg_trgm` disponible; `migrate` crea las extensiones.
- Autovacuum activo con la configuración por defecto. Si una tabla acumula filas muertas, esta consulta lo muestra:

  ```sql
  SELECT relname, n_live_tup, n_dead_tup, last_autovacuum FROM pg_stat_user_tables ORDER BY n_dead_tup DESC LIMIT 10;
  ```

  Un `n_dead_tup` muy por encima de `n_live_tup` que no baja entre días indica que autovacuum no llega; en ese caso, `VACUUM (ANALYZE) <tabla>;` a mano. No uses `VACUUM FULL` con la instancia en marcha: bloquea la tabla y para las syncs y las búsquedas.
- Para cambiar de versión mayor de PostgreSQL, usa el procedimiento del servicio gestionado o `pg_dump`/`pg_restore` (apartado 3); Cloudminati no necesita nada más.

## 7. Usuarios bloqueados

Cinco contraseñas falladas seguidas bloquean al usuario un minuto, y cada fallo posterior dobla la espera hasta 30 minutos. Quien conozca el correo de un administrador puede mantenerlo bloqueado desde fuera, así que no expongas la UI a internet si no hace falta. Para desbloquearlo sin esperar, en la BD:

```sql
UPDATE users SET failed_logins = 0, locked_until = NULL WHERE email = 'admin@example.com';
```

## 8. Agentes: modos y riesgos

El detalle está en [docs/agente.md](agente.md). En resumen:

| Modo | Qué inventaría | Riesgo |
|---|---|---|
| Host (por defecto) | Paquetes del sistema y contenedores de Docker leyendo el disco, sin socket | Sin root ni escritura, pero con `CAP_DAC_READ_SEARCH`: puede leer cualquier fichero del host. |
| Host privilegiado (`CLOUDMINATI_PRIVILEGED=true`) | Además, imágenes construidas en la máquina o de registries que la instancia no ve | Monta el socket de Docker: **equivale a root en el host**. La UI marca estos agentes. |
| Cluster (chart `cloudminati-agent`) | Workloads e imágenes de un cluster de Kubernetes | Solo lectura en la API de Kubernetes: pods, nodos, replicasets, jobs y los `Certificate` de cert-manager. Listar pods deja ver los valores de `env` de sus contenedores. Los modos opcionales añaden secrets. |

Cada agente envía por HTTPS al endpoint de agentes (`https`) o deja el informe en un bucket de su propia cuenta que la instancia lee en la sync (`bucket`), para máquinas sin salida a la instancia. Un token revocado en la página «Agentes» deja de valer en el siguiente envío.
