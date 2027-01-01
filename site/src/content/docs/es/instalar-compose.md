---
title: Instalar con Docker Compose
description: Instala Cloudminati en una sola máquina con Docker Compose, con PostgreSQL incluido o una base de datos externa.
section: install
order: 1
alt: install-compose
---

Docker Compose es la forma más sencilla de instalar Cloudminati: una sola máquina con tres servicios. `migrate` aplica el esquema y termina, `cloudminati` ejecuta la UI, la API, el endpoint de agentes y los trabajos de sincronización, y `postgres` es la base de datos incluida (opcional, con el profile `bundled-db`). Si prefieres Kubernetes, sigue [Instalar en Kubernetes](../instalar-kubernetes/).

## Requisitos

- Linux con Docker Engine y el plugin Compose v2 (`docker compose version` lo muestra).
- Salida HTTPS a las APIs de AWS y GCP y a `ghcr.io`.
- Si usas una base de datos externa: PostgreSQL 16 o superior, con la extensión `pg_trgm` disponible y un usuario con privilegio `CREATE` sobre la base de datos.

Las imágenes se publican para amd64 y arm64.

### Tamaño de la máquina

Medido con 200 recursos activos por cuenta:

| Cuentas | Máquina | Disco | Base de datos |
|---|---|---|---|
| Hasta 100 | 2 vCPU, 2 GB | 30 GB | En la misma máquina (`bundled-db`) |
| Hasta 1.000 | 2 vCPU, 4 GB | 30 GB | En la misma máquina (`bundled-db`) |
| Hasta 5.000 | 4 vCPU, 8 GB | 20 GB | Externa, con 4 vCPU, 16 GB y 60 GB |

Entre 1.000 y 5.000 cuentas no hay una medida intermedia. Evita las instancias de ráfagas (t4g, t3) si vas a escanear muchas imágenes a la vez: el escaneo agota los créditos de CPU. Más detalle en [Escalado y rendimiento](../escalado/).

### Verificar la firma

Las imágenes y los charts se firman con [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) (v3) sin una clave del proyecto: la firma demuestra que los construyó GitHub Actions en este repositorio a partir del tag de esa versión, y queda anotada en el registro público de Sigstore. Compruébalo antes de instalar o actualizar:

```sh
cosign verify ghcr.io/nachrivcost/cloudminati:<versión> \
  --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<versión> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Si falla, no lo instales.

## Instalación

1. Crea un directorio en la máquina y descarga en él los ficheros de Compose de la versión. Salen de la [release de GitHub](https://github.com/nachrivcost/cloudminati/releases), cuyas notas explican cómo comprobar su firma:

   ```sh
   mkdir cloudminati && cd cloudminati
   curl -fsSL https://github.com/nachrivcost/cloudminati/releases/download/v<versión>/cloudminati-compose-<versión>.tar.gz | tar -xz --strip-components=1
   ```

2. Crea el fichero `.env`. El de cada release ya fija su imagen, así que ninguna actualización llega sin que la hayas preparado:

   ```sh
   cp .env.example .env
   ```

3. Genera la clave de cifrado (KEK) y la contraseña de la base de datos:

   ```sh
   mkdir -p secrets && chmod 700 secrets
   docker run --rm ghcr.io/nachrivcost/cloudminati:<versión> keys generate > secrets/kek
   openssl rand -base64 24 | tr -d '\n' > secrets/db_password
   chmod 644 secrets/*
   ```

   Los contenedores corren con el UID 65532 y leen los secretos montados, así que los ficheros tienen que ser legibles por todos (`644`). El directorio con permisos `700` es lo que los protege en la máquina.

   **Guarda una copia de `secrets/kek` fuera de la máquina.** La KEK cifra las credenciales de nube guardadas en la base de datos: sin ella, una copia de la base de datos no sirve. Ver [La clave de cifrado](../clave-cifrado/).

4. Arranca y busca el token de alta inicial en el log:

   ```sh
   docker compose --profile bundled-db up -d
   docker compose logs cloudminati | grep setup_token
   ```

   Si no muestra nada, el servidor aún está arrancando: repite el segundo comando a los pocos segundos.

5. Abre la UI, pega el `setup_token` (vale 24 horas) y crea el primer administrador.

Por defecto los dos puertos solo escuchan en `127.0.0.1`. Para entrar desde otra máquina, usa un túnel SSH o expónlos con TLS como se explica en la sección siguiente:

```sh
ssh -L 8080:127.0.0.1:8080 <máquina>
```

Con el túnel abierto, la UI está en `http://localhost:8080`.

## Exponer la UI y el endpoint de agentes

La UI (puerto 8080) y el endpoint de agentes (puerto 8081) se publican por separado, para que puedas dejar uno privado y abrir el otro. La interfaz y el puerto de cada uno se eligen en `.env`:

| Variable | Por defecto |
|---|---|
| `CLOUDMINATI_UI_BIND` | `127.0.0.1` |
| `CLOUDMINATI_UI_PORT` | `8080` |
| `CLOUDMINATI_AGENT_BIND` | `127.0.0.1` |
| `CLOUDMINATI_AGENT_PORT` | `8081` |

Fuera de `localhost` hace falta HTTPS: los agentes solo envían por HTTPS y las cookies de sesión llevan el atributo `Secure`, que el navegador solo envía por HTTPS (o a `localhost`). Hay dos formas de ponerlo: TLS integrado o un proxy inverso.

### TLS integrado

Cloudminati sirve TLS en los dos endpoints con un certificado y una clave en PEM. Pon el certificado con su cadena en `tls/cert.pem` y la clave en `tls/key.pem`, añade `compose.tls.yaml` y abre las interfaces:

```sh
mkdir -p tls && chmod 700 tls
cp <certificado con la cadena> tls/cert.pem
cp <clave> tls/key.pem
chmod 644 tls/*
cat >> .env <<'EOF'
COMPOSE_FILE=compose.yaml:compose.tls.yaml
CLOUDMINATI_UI_BIND=0.0.0.0
CLOUDMINATI_AGENT_BIND=0.0.0.0
EOF
docker compose --profile bundled-db up -d
```

El certificado se lee al arrancar: después de renovarlo, reinicia el servicio.

```sh
docker compose restart cloudminati
```

Con `COMPOSE_FILE` en `.env`, Compose deja de cargar `compose.override.yaml` por su cuenta. Si usas uno, añádelo a la lista.

### Proxy inverso

La otra opción es dejar los puertos en `127.0.0.1` y poner delante un proxy que termine TLS y envíe la cabecera `X-Forwarded-Proto`. Por ejemplo, Caddy en la misma máquina, con certificados automáticos:

```text
cloudminati.example.com {
	reverse_proxy 127.0.0.1:8080
}

agentes.example.com {
	reverse_proxy /agent/v1/* 127.0.0.1:8081
}
```

Caddy añade `X-Forwarded-Proto` y `X-Forwarded-For` por defecto ([documentación de Caddy](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy#defaults)). El endpoint de agentes solo necesita la ruta `/agent/v1/`.

Cloudminati solo hace caso de esas cabeceras si la conexión llega de un proxy de confianza. Con el proxy en la propia máquina, las conexiones entran desde la puerta de enlace de la red de Docker, así que añade a `.env`:

```sh
CLOUDMINATI_TRUSTED_PROXIES=172.16.0.0/12
```

Sin esa línea, el límite de intentos de inicio de sesión (10 seguidos y después uno cada 6 segundos por dirección) cuenta a todos los usuarios como una sola dirección, y no se envía la cabecera HSTS. Si tus redes de Docker usan otro rango, pon ese (`docker network inspect` lo muestra). No la pongas si los puertos no escuchan solo en `127.0.0.1`: cualquiera que llegue directamente podría falsear su dirección.

## Base de datos externa

Para usar una base de datos gestionada (RDS, Cloud SQL) o un servidor propio, no actives el profile `bundled-db`. Pon la URL sin contraseña en `.env` y la contraseña en `secrets/db_password`:

```sh
echo 'CLOUDMINATI_DATABASE_URL=postgres://cloudminati@db.example.internal:5432/cloudminati?sslmode=verify-full' >> .env
docker compose up -d
```

La contraseña nunca va en la URL: Cloudminati la añade al conectar a partir del fichero.

Con `sslmode=verify-full`, el certificado de la base de datos tiene que validar contra las CA públicas que trae la imagen. Si el servicio usa una CA privada (como RDS o Cloud SQL), monta su certificado de CA en los servicios `migrate` y `cloudminati` con un `compose.override.yaml` y añade `sslrootcert=<ruta>` a la URL. `sslmode=require` cifra la conexión pero no comprueba quién responde: úsalo solo en una red de confianza.

`migrate` crea las extensiones que necesita la primera vez que se ejecuta.

## Otras variables

Todas las variables de `.env` son opcionales. Además de las de arriba, `.env.example` incluye:

| Variable | Para qué sirve |
|---|---|
| `CLOUDMINATI_COOKIE_SECURE` | `true` por defecto. Ponla a `false` solo para entrar en la UI por HTTP sin cifrar desde otra máquina. |
| `CLOUDMINATI_AWS_ROLE_TEMPLATE_URL` | URL en S3 de la plantilla del rol de AWS, para los enlaces de creación rápida de CloudFormation. Ver [Conectar AWS](../conectar-aws/). |
| `CLOUDMINATI_SYNTHETIC_PROVIDER` | Con `true`, activa un proveedor de pruebas con 50 cuentas falsas (`syn-000001` a `syn-000050`), unos 60 recursos cada una en dos regiones. Sirve para probar la instancia sin nube. |

## Copias de seguridad

Para restaurar una instancia hacen falta tres cosas: la base de datos, la KEK (`secrets/kek`) y la configuración (`.env`, `compose.override.yaml` si lo usas, y `tls/`). Para una copia rápida con la base de datos incluida, desde el directorio de la instalación:

```sh
(umask 077; docker compose exec -T postgres pg_dump -U cloudminati -Fc cloudminati > /ruta/de/copias/cloudminati-$(date +%F).dump)
```

La restauración completa está en [Copias y restauración](../copias/).

## Actualizar

La actualización se prueba desde las dos versiones anteriores. Si vienes de una más antigua, actualiza versión a versión.

1. Haz una copia de la base de datos y comprueba que tienes la KEK: sin ella la copia no sirve.
2. Cambia la versión de `CLOUDMINATI_IMAGE` en `.env`.
3. Descarga la imagen y recrea los contenedores:

   ```sh
   docker compose --profile bundled-db pull
   docker compose --profile bundled-db up -d
   ```

`migrate` se ejecuta primero, y el servidor no arranca si el esquema no está al día. Los datos viven en el volumen `pgdata` y sobreviven a recrear los contenedores. La versión anterior no arranca con el esquema nuevo: para volver atrás hay que restaurar la copia con la imagen anterior. El procedimiento completo, con el rol de las cuentas y los agentes, está en [Actualizar](../actualizar/).

## Siguientes pasos

- [Configuración inicial](../configuracion-inicial/) para usuarios, SSO y políticas.
- [Conectar AWS](../conectar-aws/) y [Conectar GCP](../conectar-gcp/) para dar de alta cuentas y proyectos.
- [El agente](../agente/) para inventariar el software de máquinas y clusters.
- [Administrar una instancia](../operacion/) para copias, clave de cifrado y mantenimiento.
