---
title: Problemas y errores comunes
description: Mensajes de error y fallos habituales, por el lugar donde aparecen, con su causa y cómo resolverlos.
section: help
order: 2
alt: troubleshooting
---

Busca aquí el mensaje que ves, o ve a la sección del sitio donde falla. Los mensajes de los logs y de la API están siempre en inglés.

## Por dónde empezar

| Qué falla | Dónde mirar primero |
|---|---|
| La instancia no arranca o no responde | `docker compose logs cloudminati migrate`, o `kubectl logs` del pod |
| Una cuenta no se sincroniza | Su ficha: **Validar acceso** y **Sincronizaciones** |
| Un agente no aparece | **Agentes**, y `docker logs cloudminati-agent` en la máquina |
| Una búsqueda no da lo esperado | Las etiquetas sobre los resultados, y [Cómo buscar](../busqueda/#si-no-sale-lo-que-esperas) |

## La instancia no arranca

### `database schema has pending migrations`

La base de datos es de una versión anterior y nadie ha aplicado las migraciones. En Compose lo hace el servicio `migrate`: mira por qué falló con `docker compose logs migrate` y repite `docker compose up -d`.

### `database schema is newer than this binary`

Has arrancado una versión más antigua que la que creó el esquema. Vuelve a la versión nueva, o [restaura la copia](../actualizar/#volver-a-la-versión-anterior) anterior a la actualización.

### Error con la extensión `pg_trgm`

La base de datos no la tiene disponible o el usuario no puede crearla. En un PostgreSQL externo, créala con un administrador: `CREATE EXTENSION pg_trgm;`.

### `the database holds credentials encrypted with keys that are not loaded`

La clave de cifrado no es la que cifró los datos. El mensaje incluye la huella de la que falta. Pon la clave original en `secrets/kek` o en el Secret de Kubernetes. Suele pasar al restaurar una copia con una clave recién generada.

### `the database holds encrypted credentials but no key-encryption key configured`

No se ha configurado ninguna clave. Comprueba que el fichero existe y que `CLOUDMINATI_KEK_FILE` apunta a él.

### `a key must be 32 random bytes in base64`

El fichero de la clave está vacío o tiene otro formato. Genérala con `keys generate`, como en la [instalación](../instalar-compose/). Si la instancia ya tenía datos, recupera la original: con una nueva no arrancará.

### `permission denied` al leer un secreto

El contenedor corre con el usuario 65532 y no puede leer el fichero. Con Compose, los ficheros de `secrets/` van con permisos `644` dentro de un directorio `700`.

### `set either X or X_FILE, not both`

Una variable está definida a la vez con su valor y con su fichero. Deja solo una de las dos.

## No puedo entrar

### No encuentro el token de alta

Sale en el log al arrancar y vale 24 horas: `docker compose logs cloudminati | grep setup_token`. Si ha caducado, reinicia el contenedor y genera otro. En Kubernetes está en los pods `web`.

### `the instance already has users`

El primer administrador ya existe. Pide a quien lo creó que te dé de alta en **Usuarios**.

### La contraseña es correcta, pero vuelve a la pantalla de inicio

La cookie de sesión solo viaja por HTTPS, salvo en `localhost`. Configura [TLS o un proxy inverso](../instalar-compose/#exponer-la-ui-y-el-endpoint-de-agentes), o entra por un túnel SSH a `localhost`.

### `invalid email or password; after several failed attempts, wait a few minutes`

Si la contraseña es la buena, el usuario está bloqueado por varios fallos seguidos. Espera hasta 30 minutos, o pide a un administrador que te ponga una nueva.

### Todos reciben `429` al iniciar sesión

Detrás de un proxy, Cloudminati ve a todos con la misma IP y comparten el límite. Indica la IP del proxy en [`CLOUDMINATI_TRUSTED_PROXIES`](../variables/#servidor-y-red).

### El inicio de sesión único rechaza a un usuario

| Causa | Solución |
|---|---|
| Su email ya es de un usuario local | Tiene que entrar con su contraseña: las dos cuentas no se unen |
| No está en ninguno de los grupos configurados | Añádelo al grupo, o permite entrar a quien no tiene grupo |
| El proveedor indica que su email no está verificado | Verifícalo en el proveedor |
| Los grupos no llegan en el token | Revisa el claim de grupos y los scopes |
| La URL de redirección no coincide | Regístrala exactamente como aparece en la configuración |

## Una cuenta de AWS no funciona

### La validación da `AccessDenied` al asumir el rol

Es el fallo más habitual al conectar una cuenta. Comprueba, por este orden:

1. Que el rol existe en **esa** cuenta y se llama como indica la conexión.
2. Que su `ExternalId` es el de **Conexiones**. Cada instancia tiene el suyo.
3. Que el rol confía en el **principal de confianza** que muestra la conexión, copiado tal cual.
4. Que la identidad hub tiene permiso `sts:AssumeRole` sobre ese rol.
5. Que ninguna política de la organización (SCP) lo impide.

### «El rol de la cuenta está desactualizado»

Al rol le falta algún permiso que se añadió después de desplegarlo. Lo demás se sigue sincronizando. [Actualiza el rol](../actualizar/#2-el-rol-de-las-cuentas).

### La conexión con la identidad del entorno no obtiene credenciales en EC2

Desde un contenedor hay un salto de red más hasta el servicio de metadatos. Sube el límite de saltos de la instancia a 2:

```sh
aws ec2 modify-instance-metadata-options --instance-id <id> --http-put-response-hop-limit 2 --http-tokens required
```

### `the role belongs to account X, not Y`

El ARN del rol es de otra cuenta. Corrígelo, o déjalo vacío para que Cloudminati lo construya con el número de la cuenta.

### `account X is already registered` o `already linked to project`

Una cuenta solo puede estar una vez. Si la ha encontrado el descubrimiento, asígnala desde **Cuentas por asignar**.

## Un proyecto de Google Cloud no funciona

### `SERVICE_DISABLED`

Lee qué proyecto nombra el mensaje. Si es el **proyecto de cuota**, activa en él las API:

```sh
gcloud services enable logging.googleapis.com sqladmin.googleapis.com --project <proyecto-de-cuota>
```

Si es el proyecto del cliente, no hay nada que arreglar: Cloudminati lo trata como un servicio sin recursos.

### `PERMISSION_DENIED` en todos los servicios

La identidad hub no tiene el rol sobre ese proyecto. Comprueba con **Identidad hub** que es la que esperas, y que el rol está concedido en la organización o en una carpeta que **contiene** el proyecto. Un permiso recién concedido tarda unos minutos en propagarse.

### El inventario funciona, pero no hay autores

Falla solo Cloud Logging. Revisa que `logging.googleapis.com` está activada en el proyecto de cuota y que tu DNS no la bloquea: algunos filtros la tienen en sus listas de telemetría.

## Una sincronización falla

| Estado o mensaje | Qué significa | Qué hacer |
|---|---|---|
| Parcial, `N of M scopes failed` | Fallaron algunas regiones o servicios. El resto está al día, y de lo que falló no se borra nada | Abre la sincronización y lee el error de cada parte |
| Error, `every scope failed` | Falló todo. Suele ser la red o la credencial | Pulsa **Validar acceso** |
| Sin acceso, `every scope was denied` | El rol ya no deja entrar. Los datos anteriores se conservan | Revisa el rol y pulsa **Validar acceso** |
| `the account is …; only active accounts are synced` | La cuenta está pendiente, desactivada o sin acceso | Asígnala, actívala o valida el acceso |
| Error de límite de peticiones | La nube está limitando las llamadas | Nada: se reintenta sola |

Si van con retraso **todas** las cuentas, el problema es de capacidad: mira [Escalado y rendimiento](../escalado/).

## Un agente no informa

Los mensajes del propio agente están en [su guía](../agente/#problemas). Los que devuelve la instancia:

| Respuesta | Causa | Solución |
|---|---|---|
| `401` | El token es incorrecto o el agente está revocado | Da de alta otro agente y cambia el fichero del token |
| `413` | El informe es demasiado grande | Comprueba que la versión del agente es la de la instancia |
| `429` | Envía demasiado a menudo, o dos agentes comparten token | Usa un token por máquina y sube el intervalo |
| `503` | La instancia está ocupada | Nada: el agente reintenta |
| `404` o una página HTML | La URL apunta a la interfaz | Usa el endpoint de agentes, puerto 8081 por defecto |
| Error de certificado | El agente no confía en tu CA | Indica el fichero en `CLOUDMINATI_CA_FILE` |

### El agente informa, pero sale «sin asociar»

La página **Agentes** da el motivo. Casi siempre la máquina aún no está en el inventario, porque su cuenta no está asignada o no se ha sincronizado. Si coinciden varias máquinas, usa **Asociar** para elegir la correcta.

## Falta el software de un recurso

La ficha indica el estado del inventario interno:

| Estado | Qué hacer |
|---|---|
| Sin agente | [Instala el agente](../agente/) |
| Agente sin reportar | Mira sus logs: lleva más de 24 horas callado |
| Pendiente de escaneo | Espera: la imagen está en cola |
| Registry inaccesible | Añade su credencial en **Conexiones**, o revisa los permisos del rol sobre el registry |
| Escaneo fallido | Lee el motivo en la ficha. Si es de tamaño o de tiempo, sube los [límites](../variables/#escaneo-de-imágenes) |
| Solo runtime | No es un fallo: de esa función solo se conoce el lenguaje |
| Tipo no soportado | No es un fallo: no se puede mirar por dentro |

### `the registry X does not answer over HTTPS`

Cloudminati no envía credenciales ni descarga imágenes por HTTP. Lo mejor es poner TLS en el registry. Si no es posible, [`CLOUDMINATI_SCANNER_ALLOW_HTTP=true`](../variables/#escaneo-de-imágenes) lo permite, y sus credenciales viajan entonces sin cifrar.

## Errores al buscar

| Mensaje | Qué hacer |
|---|---|
| `type an IP, CIDR, FQDN or name, or add a filter such as type:vm` | Falta algo que buscar. `deleted:true` no basta: usa `* deleted:true` |
| `key:, tls: and cert: search different things` | Haz una búsqueda para cada uno |
| `invalid version constraint` | Escribe la versión con números: `software:openssl < 3`. Sin `software:`, una condición que no se entiende se busca como nombre |
| `unknown certificate filter` | El mensaje lista los que existen |
| `there is no attribute named "X"` | Revisa el nombre en **Atributos** |
| `the search took too long` | Añade un filtro de cliente, tipo o cuenta |
| `too many resources of this product` | Añade un filtro de cliente o de tipo |

## `the server is busy, try again in a moment`

Hay demasiadas consultas pesadas a la vez, o una ha tardado más de 15 segundos. Si se repite con poco uso, mira la CPU de PostgreSQL.

## Pedir ayuda

Abre un [issue en GitHub](https://github.com/nachrivcost/cloudminati/issues) con la versión, cómo lo tienes desplegado, el mensaje completo y los logs de ese momento. **Quita antes los nombres de clientes, los números de cuenta y las IPs.** Para una vulnerabilidad, usa el [aviso privado](https://github.com/nachrivcost/cloudminati/security/advisories/new), no un issue.
