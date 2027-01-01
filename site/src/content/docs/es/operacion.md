---
title: Administrar una instancia
description: De qué te ocupas tú y de qué se ocupa Cloudminati, qué revisar y cada cuánto, cómo saber si está sana y cómo mantener PostgreSQL.
section: operate
order: 1
alt: operations
---

Esta página resume el trabajo de quien mantiene la instancia y enlaza con el detalle de cada tarea.

## Reparto de tareas

| Cloudminati lo hace solo | Te toca a ti |
|---|---|
| Sincronizar cada cuenta, por defecto cada 50 minutos | [Copias de la base de datos](../copias/) |
| Descubrir cuentas nuevas de una organización de AWS, cada 6 horas | Guardar la [clave de cifrado](../clave-cifrado/) fuera de la instancia |
| Borrar a diario lo que supera los plazos de retención | Asignar las cuentas nuevas a un proyecto |
| Crear por adelantado las particiones del histórico | [Actualizar](../actualizar/) la instancia y los agentes |
| Reintentar los trabajos que fallan | Renovar los certificados TLS y rotar las credenciales de las conexiones |

## Rutina recomendada

| Cada cuánto | Qué revisar | Dónde |
|---|---|---|
| A diario | Que la copia de la noche terminó y ocupa lo esperado | Tu sistema de copias |
| A diario | Cuentas con problemas de acceso o de sincronización | **Cuentas → Solo con problemas** |
| Cada semana | Cuentas nuevas sin asignar | **Cuentas por asignar** |
| Cada semana | Agentes obsoletos, rechazados o sin asociar | **Agentes** |
| Cada mes | Usuarios que ya no deberían entrar | **Usuarios** |
| Cada trimestre | Restaurar una copia en otra máquina, para saber que sirve | [Copias y restauración](../copias/) |
| Al salir una versión | Leer sus notas y planificar el cambio | [Actualizar](../actualizar/) |

## Comprobar que está sana

**Estado de los procesos.** Los tres puertos responden en `/healthz`:

```sh
curl -fsS http://127.0.0.1:8080/healthz
docker compose ps
```

En Kubernetes, `kubectl -n cloudminati get pods` tiene que mostrar todos los pods en `Running`.

**Frescura de los datos.** La página de inicio indica la sincronización más antigua. Por encima de una hora, algo se está retrasando: mira [Escalado y rendimiento](../escalado/).

**Logs.** En Compose, `docker compose logs --since 1h cloudminati`. En Kubernetes, uno por rol:

```sh
kubectl -n cloudminati logs -l app.kubernetes.io/instance=cloudminati,app.kubernetes.io/component=worker -c worker --since=1h
```

Los secretos no aparecen en los logs. Para más detalle, sube el nivel con [`CLOUDMINATI_LOG_LEVEL`](../variables/).

## Métricas

Cada proceso sirve métricas de Prometheus en el puerto 9464, en `/metrics`. El `compose.yaml` no publica ese puerto. Para que lo lea un Prometheus de la misma máquina, añade a `compose.override.yaml`:

```yaml
services:
  cloudminati:
    ports:
      - "127.0.0.1:9464:9464"
```

En Kubernetes, si activas `networkPolicy.enabled`, indica en `networkPolicy.metricsFrom` desde dónde se pueden leer. Qué significa cada métrica está en [Escalado y rendimiento](../escalado/#qué-mirar).

Conviene avisar al menos de estas situaciones:

| Condición | Significado |
|---|---|
| `cloudminati_sync_max_age_seconds > 3600` durante 15 minutos | Hay datos de más de una hora |
| `cloudminati_queue_lag_seconds > 600` durante 15 minutos | La cola no avanza: faltan workers o están parados |
| `/healthz` no responde | El proceso está caído |

Los umbrales de la cola son un punto de partida: ajústalos a tu instancia.

## Mantenimiento de PostgreSQL

Cloudminati hace su propia limpieza:

- El histórico de cambios está particionado por mes. El servidor crea por adelantado las particiones de los dos meses siguientes, y la tarea diaria de retención borra con `DROP TABLE` las que superan el plazo, lo que no deja filas muertas. Los plazos se configuran en la página «Retención»: por defecto, 365 días de histórico de cambios y 90 días de recursos eliminados.
- Los recursos eliminados fuera de plazo y los eventos de auditoría de más de 7 días se borran por lotes, y la cola borra sola los trabajos terminados. Esos borrados dejan filas muertas que limpia **autovacuum**: no lo desactives.

Lo que hace falta por tu parte:

- PostgreSQL 16 o superior con la extensión `pg_trgm` disponible. `migrate` crea las extensiones.
- Autovacuum activo con la configuración por defecto. Si una tabla acumula filas muertas, esta consulta lo muestra:

  ```sql
  SELECT relname, n_live_tup, n_dead_tup, last_autovacuum FROM pg_stat_user_tables ORDER BY n_dead_tup DESC LIMIT 10;
  ```

  Un `n_dead_tup` muy por encima de `n_live_tup` que no baja de un día para otro indica que autovacuum no llega. En ese caso, lanza `VACUUM (ANALYZE) <tabla>;` a mano. No uses `VACUUM FULL` con la instancia en marcha: bloquea la tabla y para las sincronizaciones y las búsquedas.
- Para cambiar de versión mayor de PostgreSQL, usa el procedimiento del servicio gestionado o `pg_dump` y `pg_restore` como en la [restauración](../copias/). Cloudminati no necesita nada más.

## Agentes: modos y riesgos

Los agentes inventarían el software de máquinas y clusters. Cada modo pide un nivel de acceso distinto, y conviene elegirlo sabiendo qué concede:

| Modo | Qué inventaría | Riesgo |
|---|---|---|
| Host (por defecto) | Paquetes del sistema y contenedores de Docker, leyendo el disco sin el socket de Docker | Sin root ni escritura, pero con la capacidad `CAP_DAC_READ_SEARCH`: puede leer cualquier fichero del host. |
| Host privilegiado (`CLOUDMINATI_PRIVILEGED=true`) | Además, imágenes construidas en la máquina o de registries que la instancia no alcanza | Monta el socket de Docker: **equivale a root en el host**. La página «Agentes» marca estos agentes como «Privilegiado». |
| Cluster (chart `cloudminati-agent`) | Cargas de trabajo e imágenes de un cluster de Kubernetes | Solo lectura en la API de Kubernetes: pods, nodos, replicasets, jobs y los `Certificate` de cert-manager. Listar pods deja ver los valores de `env` de sus contenedores. Los modos opcionales añaden secrets. |

Cada agente envía su informe por HTTPS al endpoint de agentes (transporte `https`) o lo deja en un bucket de su propia cuenta, que la instancia lee durante la sincronización (transporte `bucket`), para máquinas sin salida hacia la instancia. Un token revocado en la página «Agentes» deja de valer en el siguiente envío. Todo el detalle en [El agente](../agente/).
