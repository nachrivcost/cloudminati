---
title: Inicio rápido
description: De cero a la primera búsqueda con Docker Compose y una cuenta de AWS o un proyecto de Google Cloud.
section: start
order: 2
alt: quickstart
---

Esta guía instala Cloudminati en una sola máquina con Docker Compose, conecta una cuenta de AWS y termina con tu primera búsqueda. Resume [Instalar con Docker Compose](../instalar-compose/) y [Conectar AWS](../conectar-aws/); para producción (TLS, proxy inverso, base de datos externa, copias) sigue esas guías completas.

Si vas a empezar por **Google Cloud**, sigue los pasos 1 a 4, sustituye el 5 y el 6 por [Conectar GCP](../conectar-gcp/) y continúa en el 7. Si solo quieres ver la herramienta, haz los pasos 1 a 4 y ve a [Probar sin nube](#probar-sin-nube).

## Requisitos

- Una máquina Linux con Docker Engine y el plugin Compose v2 (`docker compose version`). Para hasta 100 cuentas basta con 2 vCPU, 2 GB de memoria y 30 GB de disco.
- Salida HTTPS a las APIs de AWS y GCP y a `ghcr.io`.
- Una cuenta de AWS en la que puedas crear un rol de IAM, y otra (o la misma) para la identidad hub.

## 1. Prepara el directorio

Crea un directorio en la máquina, descarga en él los ficheros de Compose de la versión que vas a instalar y crea el `.env`:

```sh
mkdir cloudminati && cd cloudminati
curl -fsSL https://github.com/nachrivcost/cloudminati/releases/download/v<versión>/cloudminati-compose-<versión>.tar.gz | tar -xz --strip-components=1
cp .env.example .env
```

El `.env.example` de cada versión ya fija su imagen.

## 2. Genera los secretos

La KEK es la clave que cifra las credenciales cloud en la base de datos. La contraseña de la base de datos es para el PostgreSQL incluido.

```sh
mkdir -p secrets && chmod 700 secrets
docker run --rm ghcr.io/nachrivcost/cloudminati:<versión> keys generate > secrets/kek
openssl rand -base64 24 | tr -d '\n' > secrets/db_password
chmod 644 secrets/*
```

Los contenedores corren con un usuario sin privilegios y necesitan leer estos ficheros, por eso son `644`; el directorio `700` los protege en la máquina.

Guarda una copia de `secrets/kek` fuera de la máquina. Sin ella, una copia de la base de datos no sirve para recuperar las credenciales.

## 3. Arranca

```sh
docker compose --profile bundled-db up -d
docker compose logs cloudminati | grep setup_token
```

El profile `bundled-db` levanta PostgreSQL en un contenedor. Antes del servidor corre un contenedor `migrate` que crea el esquema. El log muestra un `setup_token`, válido durante 24 horas, para crear el primer administrador. Si el segundo comando no muestra nada, el servidor aún está arrancando: repítelo a los pocos segundos.

## 4. Crea el primer administrador

Por defecto los puertos solo escuchan en `127.0.0.1`, y las cookies de sesión exigen HTTPS salvo en `localhost`. Para esta prueba, abre un túnel desde tu equipo:

```sh
ssh -L 8080:127.0.0.1:8080 <máquina>
```

Abre `http://localhost:8080`, pega el `setup_token` y crea el administrador con tu email y una contraseña. La interfaz está en inglés y en español; el idioma se elige en la pantalla de inicio de sesión o en el menú de usuario, y el navegador lo recuerda. Para dejar la interfaz accesible de forma permanente, configura TLS o un proxy inverso como explica [Instalar con Docker Compose](../instalar-compose/).

## 5. Crea la identidad hub de AWS

Cloudminati entra en cada cuenta asumiendo un rol de solo lectura con una identidad hub. Fuera de AWS, lo más sencillo es un usuario IAM en una cuenta de la consultora cuya única política sea asumir ese rol:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": "sts:AssumeRole",
      "Resource": "arn:aws:iam::*:role/CloudminatiReadOnly"
    }
  ]
}
```

Crea una access key para ese usuario. En Cloudminati, ve a «Conexiones», pulsa «Nueva conexión AWS», elige «Access key de un usuario IAM hub» y pega la clave. Se guarda cifrada y no se vuelve a mostrar.

En la misma página verás el **ExternalId** de tu instancia y, en la conexión, el **principal de confianza** (el ARN del usuario hub). Los necesitas en el paso siguiente.

## 6. Crea el rol de solo lectura en la cuenta

Descarga la plantilla de CloudFormation desde el enlace «plantilla CloudFormation del rol» de «Conexiones» (o usa `deploy/onboarding/aws/cloudminati-role.yaml` del repositorio) y despliégala en la cuenta que quieres inventariar:

```sh
aws cloudformation deploy --stack-name CloudminatiReadOnly --region us-east-1 --template-file cloudminati-role.yaml --capabilities CAPABILITY_NAMED_IAM --parameter-overrides ExternalId=<external-id> TrustedPrincipalArn=<arn-del-hub>
```

La plantilla crea el rol `CloudminatiReadOnly`, con permisos de solo lectura sobre los servicios inventariados y `cloudtrail:LookupEvents` para el histórico. Para desplegarlo en toda una organización hay un StackSet: ver [Conectar AWS](../conectar-aws/).

## 7. Crea el cliente, el proyecto y vincula la cuenta

1. En «Clientes», pulsa «Nuevo cliente».
2. Dentro del cliente, pulsa «Nuevo proyecto».
3. Dentro del proyecto, pulsa «Vincular cuenta», elige AWS y escribe el ID de la cuenta (12 dígitos).

Al vincularla, Cloudminati valida el acceso y encola la primera sincronización. En la página de la cuenta verás el resultado de cada servicio y, en «Sincronizaciones», el estado de cada ejecución. Si la validación falla, la misma página muestra el ExternalId, el principal de confianza y la plantilla para crear el rol.

## 8. Tu primera búsqueda

Cuando termine la primera sincronización, ve a «Búsqueda» y prueba:

```text
*
type:vm
10.0.0.0/16
*.amazonaws.com
```

`*` devuelve todos los recursos activos; `type:vm`, las máquinas virtuales; un CIDR, los recursos con alguna IP en ese rango, y `*.amazonaws.com`, los recursos con un FQDN terminado en ese dominio. Cada resultado muestra su cliente, proyecto, cuenta, proveedor y región. Las demás formas de buscar están en [Cómo buscar](../busqueda/).

## Probar sin nube

Si solo quieres ver la interfaz, añade `CLOUDMINATI_SYNTHETIC_PROVIDER=true` al `.env` y recrea el contenedor con `docker compose --profile bundled-db up -d`. Aparece el proveedor «Sintético»: vincula cuentas con los identificadores `syn-000001` a `syn-000050` y cada una tendrá unos 60 recursos de prueba en dos regiones, sin necesidad de credenciales.

## Siguientes pasos

- [Conectar AWS](../conectar-aws/) y [Conectar GCP](../conectar-gcp/): descubrimiento de organizaciones, StackSet y Terraform.
- [Agente](../agente/): inventario interno de máquinas y clusters.
- [Conocer la interfaz](../interfaz/) y [Cómo buscar](../busqueda/): el menú y la búsqueda, con ejemplos.
- [Configuración inicial](../configuracion-inicial/): usuarios, SSO y políticas.
- [Administrar una instancia](../operacion/): copias, clave de cifrado y mantenimiento.
