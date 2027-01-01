---
title: Escalado y rendimiento
description: Tamaños medidos, métricas que mirar y qué ampliar según el síntoma.
section: operate
order: 4
alt: scaling
---

La instancia tiene tres roles: `web` (UI y API), `ingest` (endpoint de agentes) y `worker` (sincronizaciones, auditoría, escaneo de imágenes y tareas periódicas). En Compose los tres corren en un contenedor; en Kubernetes, cada uno en su Deployment.

## Perfiles medidos

Medidos con 200 recursos activos y 600 eliminados por cuenta, 10 máquinas con agente por cuenta y usuarios buscando a la vez:

| Cuentas | Usuarios a la vez | Máquina | Búsqueda p95 | Sync más antigua |
|---|---|---|---|---|
| 100 | 5 | 2 vCPU, 2 GB, PostgreSQL dentro | 86 ms | 50 min |
| 1.000 | 10 | 2 vCPU, 4 GB, PostgreSQL dentro | 217 ms | 50 min |
| 5.000 | 20 | 4 vCPU, 8 GB para la aplicación y PostgreSQL aparte con 4 vCPU y 16 GB | 680 ms | 50 min |

En todos los perfiles, ninguna cuenta pasó de una hora sin sincronizar y no hubo errores de búsqueda. Con 1.000 cuentas la máquina usaba 1,1 GB de memoria y la base de datos ocupaba unos 800 MB. Con 5.000, el cuello de botella fue siempre la CPU de la base de datos.

Algunas consecuencias prácticas:

- **No bajes de 2 GB.** Con solo 10 cuentas, el sistema, la aplicación y PostgreSQL ya usan unos 800 MB, y el escaneo de imágenes necesita margen.
- **Las primeras sincronizaciones tardan lo que el intervalo.** El planificador reparte las cuentas a lo largo de los 50 minutos del intervalo, así que una instancia nueva tarda eso en tenerlo todo sincronizado, aunque le sobre máquina.
- **Cuidado con las instancias de ráfagas** (t4g, t3). Una carga inicial con muchas imágenes por escanear agota los créditos de CPU: la CPU baja a su línea base y el escaneo se alarga, o se cobra el exceso si la instancia está en modo ilimitado. Para pocas cuentas sirven; con cientos de imágenes distintas, mejor una instancia sin ráfagas.
- Entre 1.000 y 5.000 cuentas no hay medida intermedia: no se ha buscado el punto en que conviene sacar la base de datos de la máquina.

## Qué mirar

Cada proceso expone métricas de Prometheus en el puerto 9464 (`/metrics`). Cómo leerlas está en [Administrar una instancia](../operacion/#métricas):

| Métrica | Qué indica |
|---|---|
| `cloudminati_sync_max_age_seconds` | Antigüedad del dato más viejo. Por encima de 3.600 s, no da tiempo a sincronizar todo en una hora. |
| `cloudminati_sync_overdue_accounts` | Cuentas sin sincronizar en la última hora. |
| `cloudminati_queue_lag_seconds` | Cuánto lleva esperando el trabajo más antiguo de la cola. Si crece, faltan workers. |
| `cloudminati_active_accounts` | Cuentas que se sincronizan periódicamente. |

## Cómo escalar

Con Compose, las variables de esta sección no están en `compose.yaml`: se añaden en `compose.override.yaml`, como explica [Variables](../variables/#en-docker-compose).

- **Syncs atrasadas y cola esperando:** más trabajos a la vez (`CLOUDMINATI_WORKER_CONCURRENCY`, 64 por defecto; `config.workerConcurrency` en Helm) o más réplicas de `worker` (`worker.replicas` o `worker.autoscaling`). Las réplicas se reparten la cola, que vive en la base de datos, y una sola hace de planificador.
- **Syncs atrasadas sin cola:** el intervalo entre syncs de una cuenta es `CLOUDMINATI_SYNC_INTERVAL` (50 minutos por defecto). No lo subas de 60 minutos si quieres datos de menos de una hora.
- **Búsquedas lentas:** casi siempre es la CPU de la base de datos. Escala PostgreSQL antes que `web`.
- **Escaneo de imágenes:** cada proceso escanea una imagen a la vez (`CLOUDMINATI_SCANNER_CONCURRENCY`), y cada escaneo necesita hasta `CLOUDMINATI_SCANNER_TMP_DIR_LIMIT` de disco temporal (10 GiB por defecto). Su memoria se limita sola según el contenedor o la máquina; `CLOUDMINATI_SCANNER_MEMORY_LIMIT` la fija, por ejemplo `2GiB`.
- **Conexiones a la base de datos:** cada proceso abre como máximo 4 conexiones o tantas como núcleos tenga, lo que sea mayor ([pgxpool](https://pkg.go.dev/github.com/jackc/pgx/v5/pgxpool#ParseConfig)). Al añadir réplicas, comprueba que caben en el `max_connections` de PostgreSQL.
