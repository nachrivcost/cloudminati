# Cloudminati con Docker Compose

Instala Cloudminati en una sola máquina: el servicio de un solo uso `migrate`, el servicio `cloudminati` con los roles `web`, `ingest` y `worker`, y PostgreSQL en contenedor (profile `bundled-db`) o una BD externa. Para Kubernetes está el chart de `deploy/helm/cloudminati`.

## Requisitos

- Linux con Docker Engine y el plugin Compose v2 (`docker compose version`).
- Salida HTTPS a las APIs de AWS y GCP y a `ghcr.io`.
- Con BD externa: PostgreSQL 16 o superior con `pg_trgm` disponible y un usuario con `CREATE` sobre la base de datos.

Tamaño de la máquina según las cuentas, medido con 200 recursos activos por cuenta:

| Cuentas | Máquina | Disco | Base de datos |
|---|---|---|---|
| Hasta 100 | 2 vCPU, 2 GB | 30 GB | En la misma máquina (`bundled-db`) |
| Hasta 1.000 | 2 vCPU, 4 GB | 30 GB | En la misma máquina (`bundled-db`) |
| Hasta 5.000 | 4 vCPU, 8 GB | 20 GB | Externa, 4 vCPU, 16 GB y 60 GB |

Entre 1.000 y 5.000 cuentas no hay medida intermedia. Con una instancia de ráfagas (t4g, t3), el escaneo de muchas imágenes a la vez gasta los créditos de CPU.

## Instalación

1. Crea un directorio en la máquina y descarga en él los ficheros de Compose de la [release](https://github.com/nachrivcost/cloudminati/releases). No uses los de tu copia del repositorio: junto a ellos puede haber ficheros de desarrollo (`.env`, `secrets/`, `compose.override.yaml`) que Compose cargaría.

   ```sh
   mkdir cloudminati && cd cloudminati
   curl -fsSL https://github.com/nachrivcost/cloudminati/releases/download/v<versión>/cloudminati-compose-<versión>.tar.gz | tar -xz --strip-components=1
   ```

2. Crea `.env`. El de cada release ya fija su imagen:

   ```sh
   cp .env.example .env
   ```

3. Genera la KEK y la contraseña de la BD:

   ```sh
   mkdir -p secrets && chmod 700 secrets
   docker run --rm ghcr.io/nachrivcost/cloudminati:<versión> keys generate > secrets/kek
   openssl rand -base64 24 | tr -d '\n' > secrets/db_password
   chmod 644 secrets/*
   ```

   Los contenedores corren con el UID 65532 y leen los secretos montados, así que los ficheros deben ser legibles por todos (`644`); el directorio `700` los protege en la máquina.

   **Guarda una copia de `secrets/kek` fuera de la máquina.** Sin ella, una copia de la BD no sirve: las credenciales de nube guardadas no se pueden descifrar.

4. Arranca:

   ```sh
   docker compose --profile bundled-db up -d
   docker compose logs cloudminati | grep setup_token
   ```

5. Abre la UI, pega el `setup_token` (válido 24 h) y crea el primer administrador. Por defecto los puertos solo escuchan en `127.0.0.1`: desde otra máquina, con un túnel (`ssh -L 8080:127.0.0.1:8080 <máquina>` y `http://localhost:8080`) o exponiéndolos con TLS (siguiente sección).

## Exponer la UI y el endpoint de agentes

La UI (8080) y el endpoint de agentes (8081) se publican por separado: la interfaz y el puerto de cada uno se eligen con `CLOUDMINATI_UI_BIND`/`CLOUDMINATI_UI_PORT` y `CLOUDMINATI_AGENT_BIND`/`CLOUDMINATI_AGENT_PORT` en `.env`. Los agentes solo envían por HTTPS, y las cookies de sesión son `Secure`: fuera de `localhost`, la UI necesita HTTPS.

### TLS integrado

Cloudminati sirve TLS en los dos endpoints con un certificado y una clave en PEM:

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

El certificado se lee al arrancar: tras renovarlo, `docker compose restart cloudminati`. Con `COMPOSE_FILE` en `.env`, Compose ya no carga `compose.override.yaml` por su cuenta; si usas uno, añádelo a la lista.

### Proxy inverso

Deja los puertos en `127.0.0.1` y pon delante un proxy que termine TLS y envíe `X-Forwarded-Proto`. Por ejemplo, Caddy en la máquina, con certificados automáticos:

```
cloudminati.example.com {
	reverse_proxy 127.0.0.1:8080
}

agentes.example.com {
	reverse_proxy /agent/v1/* 127.0.0.1:8081
}
```

Caddy añade `X-Forwarded-Proto` y `X-Forwarded-For` por defecto ([documentación](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy#defaults)). El endpoint de agentes solo necesita `/agent/v1/`.

Cloudminati solo hace caso de esas cabeceras si la conexión llega de un proxy de confianza. Con el proxy en la propia máquina, las conexiones entran desde la puerta de enlace de la red de Docker, así que en `.env`:

```
CLOUDMINATI_TRUSTED_PROXIES=172.16.0.0/12
```

Sin esa línea, el límite de intentos de login (10 seguidos y luego uno cada 6 s por dirección) cuenta a todos los usuarios como una sola dirección y no se envía HSTS. Si tus redes de Docker usan otro rango (`docker network inspect` lo muestra), pon ese. No la pongas si los puertos no están en `127.0.0.1`: cualquiera que llegue directo podría falsear su dirección.

## Base de datos externa

No uses el profile `bundled-db`. Pon la URL sin contraseña en `.env` y la contraseña en `secrets/db_password`:

```sh
echo 'CLOUDMINATI_DATABASE_URL=postgres://cloudminati@db.example.internal:5432/cloudminati?sslmode=verify-full' >> .env
docker compose up -d
```

Con `sslmode=verify-full`, el certificado de la BD debe validar contra las CA públicas de la imagen. Si el servicio usa una CA privada (como RDS o Cloud SQL), monta su certificado de CA en los servicios `migrate` y `cloudminati` con un `compose.override.yaml` y añade `sslrootcert=<ruta>` a la URL. `sslmode=require` cifra la conexión pero no comprueba quién responde: úsalo solo en una red de confianza.

## Copias de seguridad

Para restaurar una instancia hacen falta la BD, la KEK (`secrets/kek`) y la configuración (`.env`, `compose.override.yaml` si lo usas, `tls/`). Cómo hacer la copia y restaurarla: apartados 1 a 3 de [docs/operacion.md](../../docs/operacion.md). Para una copia rápida con la BD incluida:

```sh
(umask 077; docker compose exec -T postgres pg_dump -U cloudminati -Fc cloudminati > /ruta/de/copias/cloudminati-$(date +%F).dump)
```

## Actualizar

Se prueba en CI la actualización desde las dos versiones anteriores; desde una más antigua, actualiza versión a versión. Antes de empezar, haz una copia de la BD (ver «Copias de seguridad») y comprueba que tienes la KEK: sin ella la copia no sirve. Después cambia la versión de `CLOUDMINATI_IMAGE` en `.env` y:

```sh
docker compose --profile bundled-db pull
docker compose --profile bundled-db up -d
```

`migrate` corre primero y el servidor no arranca si el esquema no está al día. Los datos viven en el volumen `pgdata` y sobreviven a recrear los contenedores. La versión anterior no arranca con el esquema nuevo: para volver atrás, restaura la copia con la imagen anterior.

## Primeros pasos

- **Cuentas y proyectos**: en Conexiones, crea la identidad hub (AWS o GCP) y da de alta los roles de solo lectura en las cuentas siguiendo `deploy/onboarding/README.md`.
- **Agentes**: `docs/agente.md`.
- **Probar sin nube**: `CLOUDMINATI_SYNTHETIC_PROVIDER=true` en `.env` y cuentas del proveedor «synthetic» con ids `syn-000001` a `syn-000050`, cada una con unos 60 recursos falsos en dos regiones.

## Desarrollo

`docker compose build` construye la imagen desde el repositorio (`CLOUDMINATI_IMAGE=cloudminati:dev`).
