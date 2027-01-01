---
title: Variables de configuración
description: Todas las variables de la instancia, sus valores por defecto y cómo aplicarlas en Docker Compose y en Kubernetes.
section: install
order: 4
alt: configuration
---

Hay dos clases de ajustes. Los de **uso** (usuarios, conexiones, políticas, retención) se cambian en la interfaz y viven en la base de datos: los explica [Configuración inicial](../configuracion-inicial/). Los de **despliegue**, que son los de esta página, se leen al arrancar: después de cambiar uno hay que recrear los contenedores.

## Cómo aplicarlas

### En Docker Compose

`compose.yaml` pasa al contenedor estas variables desde `.env`:

`CLOUDMINATI_LOG_FORMAT`, `CLOUDMINATI_COOKIE_SECURE`, `CLOUDMINATI_TRUSTED_PROXIES`, `CLOUDMINATI_SCANNER_ALLOWED_NETWORKS`, `CLOUDMINATI_SCANNER_ALLOW_HTTP`, `CLOUDMINATI_AWS_ROLE_TEMPLATE_URL`, `CLOUDMINATI_SYNTHETIC_PROVIDER`, `CLOUDMINATI_DATABASE_URL`, `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_REGION` y `HTTPS_PROXY`.

**Cualquier otra variable puesta en `.env` no llega al contenedor.** Para las demás, crea un `compose.override.yaml` en el mismo directorio:

```yaml
services:
  cloudminati:
    environment:
      CLOUDMINATI_LOG_LEVEL: debug
      CLOUDMINATI_WORKER_CONCURRENCY: "96"
```

Aplica el cambio y comprueba que ha llegado:

```sh
docker compose --profile bundled-db up -d
docker compose config cloudminati | grep CLOUDMINATI_
```

Si tu `.env` define `COMPOSE_FILE` (por ejemplo, para usar TLS), Compose deja de cargar el override por su cuenta. Añádelo a la lista:

```sh
COMPOSE_FILE=compose.yaml:compose.tls.yaml:compose.override.yaml
```

### En Kubernetes

Los ajustes habituales tienen su propio valor en el chart, dentro de `config`: `logLevel`, `logFormat`, `cookieSecure`, `trustedProxies`, `scannerAllowedNetworks`, `scannerAllowHTTP`, `awsRoleTemplateURL`, `syncInterval` y `workerConcurrency`. Para las demás variables usa `env`, que llega a todos los pods:

```yaml
config:
  logLevel: debug
  workerConcurrency: 96
env:
  - name: CLOUDMINATI_SCANNER_TIMEOUT
    value: 20m
```

No pongas credenciales de nube en `env`: también llegan a los pods `ingest`, que atienden a los agentes.

## Servidor y red

| Variable | Por defecto | Para qué |
|---|---|---|
| `CLOUDMINATI_ROLES` | los tres | Roles del proceso, separados por comas: `web`, `ingest`, `worker`. |
| `CLOUDMINATI_WEB_ADDR` | `:8080` | Dirección de la interfaz y la API. |
| `CLOUDMINATI_INGEST_ADDR` | `:8081` | Dirección del endpoint de agentes. |
| `CLOUDMINATI_METRICS_ADDR` | `:9464` | Dirección de las métricas. |
| `CLOUDMINATI_TLS_CERT_FILE`, `CLOUDMINATI_TLS_KEY_FILE` | | Certificado y clave en PEM para servir HTTPS. Van las dos o ninguna. |
| `CLOUDMINATI_TRUSTED_PROXIES` | | Direcciones o rangos CIDR de los proxies cuyas cabeceras `X-Forwarded-For` y `X-Forwarded-Proto` se aceptan. |
| `CLOUDMINATI_COOKIE_SECURE` | `true` | Con `false`, la sesión funciona por HTTP sin cifrar. Úsalo solo en pruebas. |
| `CLOUDMINATI_LOG_LEVEL` | `info` | `debug`, `info`, `warn` o `error`. |
| `CLOUDMINATI_LOG_FORMAT` | `json` | `json` o `text`. El `compose.yaml` lo pone en `text`. |
| `HTTPS_PROXY`, `NO_PROXY` | | Proxy de salida. |

## Base de datos y clave de cifrado

| Variable | Por defecto | Para qué |
|---|---|---|
| `CLOUDMINATI_DATABASE_URL` | | URL de PostgreSQL, sin la contraseña. |
| `CLOUDMINATI_DATABASE_PASSWORD` | | Contraseña de la base de datos. |
| `CLOUDMINATI_KEK` | fichero `/run/secrets/cloudminati-kek` | [Clave de cifrado](../clave-cifrado/) de las credenciales guardadas. |
| `CLOUDMINATI_KEK_RETIRED` | | Clave anterior, solo mientras se rota. |

Estas cuatro y `CLOUDMINATI_BOOTSTRAP_ADMIN_PASSWORD` admiten la forma `<variable>_FILE`, con la ruta de un fichero que contiene el valor. Es la recomendada para los secretos. Si defines las dos formas de una misma variable, el servidor no arranca.

## Primer administrador

| Variable | Para qué |
|---|---|
| `CLOUDMINATI_BOOTSTRAP_ADMIN_EMAIL` | Crea este administrador en el primer arranque, sin el token de configuración. |
| `CLOUDMINATI_BOOTSTRAP_ADMIN_PASSWORD` | Su contraseña. |

Solo tienen efecto si la instancia no tiene usuarios.

## Sincronización

| Variable | Por defecto | Para qué |
|---|---|---|
| `CLOUDMINATI_SYNC_INTERVAL` | `50m` | Tiempo entre dos sincronizaciones de una cuenta. Mínimo, `1m`. |
| `CLOUDMINATI_WORKER_CONCURRENCY` | `64` | Trabajos simultáneos por proceso. |
| `CLOUDMINATI_AWS_ROLE_TEMPLATE_URL` | | URL en S3 de la plantilla del rol, para los enlaces de creación rápida de CloudFormation. |
| `CLOUDMINATI_SYNTHETIC_PROVIDER` | `false` | Activa un proveedor de prueba con cuentas ficticias. |

## Escaneo de imágenes

| Variable | Por defecto | Para qué |
|---|---|---|
| `CLOUDMINATI_SCANNER_CONCURRENCY` | `1` | Imágenes escaneadas a la vez por proceso. |
| `CLOUDMINATI_SCANNER_MAX_IMAGE_SIZE` | `4GiB` | Tamaño comprimido máximo. Las mayores no se escanean. |
| `CLOUDMINATI_SCANNER_TMP_DIR_LIMIT` | `10GiB` | Disco temporal máximo por escaneo. |
| `CLOUDMINATI_SCANNER_MEMORY_LIMIT` | automático | Memoria máxima de un escaneo, por ejemplo `2GiB`. |
| `CLOUDMINATI_SCANNER_TIMEOUT` | `10m` | Tiempo máximo por imagen. |
| `CLOUDMINATI_SCANNER_DIR` | el temporal del sistema | Directorio de trabajo. |
| `CLOUDMINATI_SCANNER_PLATFORM` | `linux/amd64` | Plataforma que se escanea de una imagen multiarquitectura. |
| `CLOUDMINATI_SCANNER_ALLOWED_NETWORKS` | | Rangos CIDR internos desde los que se pueden descargar imágenes. Las demás redes internas se rechazan. |
| `CLOUDMINATI_SCANNER_ALLOW_HTTP` | `false` | Admite registries que solo responden por HTTP. Sus credenciales viajan entonces sin cifrar. |

## Fichero de configuración y prioridad

En lugar de variables se puede usar un fichero YAML, indicado con `--config` o `CLOUDMINATI_CONFIG`. Si un ajuste está en varios sitios gana, por este orden, la opción de la línea de comandos, la variable de entorno, el fichero y el valor por defecto.

## Comandos del binario

En la imagen, el binario es `/cloudminati` y ya es el punto de entrada del contenedor:

| Comando | Qué hace |
|---|---|
| `server` | Arranca el servidor. Con `--roles` se eligen los roles. |
| `migrate` | Aplica las migraciones pendientes de la base de datos y termina. |
| `keys generate` | Escribe una clave de cifrado nueva. |
| `keys rotate` | Vuelve a cifrar los secretos guardados con la clave nueva. |
| `scan <imagen@digest>` | Escanea una imagen y muestra el resultado, para diagnosticar un escaneo. |

Las variables del agente son otras y están en la [guía del agente](../agente/#variables-del-agente).
