---
title: Referencia de la API
description: Todas las rutas de la API REST, con sus parámetros, el cuerpo que esperan y quién puede llamarlas.
section: api
order: 2
alt: api-reference
---

Todas las rutas van detrás de `/api`. Si es la primera vez, empieza por [Usar la API](../api/).

La columna **Acceso** indica quién puede llamarla: **público** (sin sesión), **usuario** (cualquiera con sesión) o **admin** (solo administradores). Las escrituras necesitan `X-CSRF-Token` y `Content-Type: application/json`. Un campo desconocido en el cuerpo da `400`, y el cuerpo admite hasta 1 MiB.

## Sesión y usuarios

| Ruta | Acceso | Qué hace |
|---|---|---|
| `GET /auth/status` | público | Si falta el alta inicial y si hay inicio de sesión único |
| `POST /auth/setup` | público | Alta del primer administrador, con el token de alta |
| `POST /auth/login` | público | Inicia sesión: `email`, `password` |
| `POST /auth/logout` | usuario | Cierra la sesión |
| `GET /auth/me` | usuario | Usuario actual y token CSRF |
| `POST /auth/password` | usuario | Cambia tu contraseña: `current_password`, `new_password` |
| `GET /auth/tokens` | usuario | Tus tokens para MCP |
| `POST /auth/tokens` | usuario | Crea uno: `name`, `expires_in_days`. El token solo se devuelve aquí |
| `DELETE /auth/tokens/{id}` | usuario | Lo revoca |
| `GET /auth/oidc/start` | público | Empieza el inicio de sesión único, en el navegador |
| `GET /auth/oidc/callback` | público | Vuelta del proveedor de identidad |
| `GET /users` | admin | Lista de usuarios |
| `POST /users` | admin | Crea uno: `email`, `display_name`, `role` (`admin` o `user`), `password` |
| `GET /users/{id}` | admin | Un usuario |
| `PATCH /users/{id}` | admin | Cambia `display_name`, `role`, `disabled` o `password` |
| `DELETE /users/{id}/sessions` | admin | Cierra todas sus sesiones |

## Clientes y proyectos

| Ruta | Acceso | Qué hace |
|---|---|---|
| `GET /clients` | usuario | Lista de clientes |
| `POST /clients` | admin | Crea uno: `name` |
| `GET /clients/{id}` | usuario | Un cliente |
| `PATCH /clients/{id}` | admin | Cambia `name` |
| `DELETE /clients/{id}` | admin | Lo elimina. `409` si tiene proyectos |
| `GET /clients/{id}/projects` | usuario | Sus proyectos |
| `POST /clients/{id}/projects` | admin | Crea un proyecto: `name` |
| `GET /clients/{id}/summary` | usuario | Proyectos y cuentas con recursos por tipo |
| `GET /projects` | usuario | Todos los proyectos, con su cliente |
| `GET /projects/{id}` | usuario | Un proyecto |
| `PATCH /projects/{id}` | admin | Cambia `name` |
| `DELETE /projects/{id}` | admin | Lo elimina. `409` si tiene cuentas |

## Cuentas

| Ruta | Acceso | Qué hace |
|---|---|---|
| `GET /accounts` | usuario | Cuentas. Filtros: `project_id`, `status`, `provider` |
| `GET /account-list` | usuario | Cuentas con cliente y estado. Filtros: `client_id`, `project_id`, `provider`, `problems=true` |
| `POST /accounts` | admin | Registra una: `provider`, `external_id`, `name`, `project_id`, `role_arn`, `connection_id` |
| `POST /accounts/assign` | usuario | Asigna varias a un proyecto: `account_ids`, `project_id` |
| `GET /accounts/{id}` | usuario | Una cuenta |
| `PATCH /accounts/{id}` | admin | Cambia `name`, `role_arn`, `connection_id` o `enabled` |
| `DELETE /accounts/{id}` | admin | La elimina con todos sus datos |
| `POST /accounts/{id}/assign` | usuario | La mueve a otro proyecto: `project_id` |
| `GET /accounts/{id}/moves` | usuario | Historial de proyectos |
| `POST /accounts/{id}/validate` | usuario | Comprueba el acceso, servicio a servicio |
| `POST /accounts/{id}/sync` | usuario | Pone en cola una sincronización. `202` si es nueva, `200` si ya había una, `409` si la cuenta no está activa |
| `GET /accounts/{id}/syncs` | usuario | Últimas 20 sincronizaciones |
| `GET /sync-runs/{id}` | usuario | Una sincronización, con el resultado de cada parte |
| `GET /accounts/{id}/resources` | usuario | Recursos de 100 en 100. Filtros: `type`, `after`. Repite con el `after` recibido hasta que sea `0` |
| `PUT /accounts/{id}/agent-bucket` | admin | Bucket del buzón de agentes: `bucket` |

## Búsqueda y recursos

| Ruta | Acceso | Qué hace |
|---|---|---|
| `GET /search` | usuario | [Busca](../api/#buscar): `q`, `limit`, `cursor`, `group_by` |
| `GET /resources/{id}` | usuario | Un recurso, con IPs, FQDN, tags y atributos del proveedor |
| `GET /resources/{id}/events` | usuario | Cambios, del más reciente al más antiguo, con su autor, y el `total`. Filtros: `from` (incluido) y `to` (excluido) en RFC 3339, `limit` (hasta 200), `offset` |
| `GET /resources/{id}/inventory` | usuario | Software que contiene, hasta 5.000 elementos |
| `GET /resources/{id}/certificates` | usuario | Certificados que usa |
| `GET /resources/{id}/crypto` | usuario | Claves y configuración TLS |
| `DELETE /resources/{id}` | admin | Borra definitivamente un recurso ya eliminado. `409` si sigue activo |
| `GET /providers` | usuario | Proveedores disponibles |
| `GET /types` | usuario | Tipos de recurso y su equivalencia en cada proveedor |

## Resúmenes

| Ruta | Acceso | Qué hace |
|---|---|---|
| `GET /overview` | usuario | Resumen de todos los clientes |
| `GET /clients/{id}/overview` | usuario | Resumen de un cliente |
| `GET /projects/{id}/overview` | usuario | Resumen de un proyecto |
| `GET /accounts/{id}/overview` | usuario | Resumen de una cuenta |

## Certificados y criptografía

| Ruta | Acceso | Qué hace |
|---|---|---|
| `GET /certificates` | usuario | Certificados. Filtros: `client_id`, `project_id`, `account_id`, `status`, `q`, `limit`, `offset` |
| `GET /certificates/{key}` | usuario | Un certificado y dónde está |
| `GET /certificate-policy` | usuario | Qué se considera débil y cuándo se avisa de la caducidad |
| `PUT /certificate-policy` | admin | La cambia: `min_rsa_bits`, `weak_hashes`, `expiring_days` |
| `GET /crypto-policy` | usuario | Versión mínima de TLS y cifrados débiles |
| `PUT /crypto-policy` | admin | La cambia: `min_tls`, `weak_ciphers` |
| `GET /cbom` | usuario | CBOM en CycloneDX 1.7. Filtros: `client_id`, `project_id`, `account_id` |

## Atributos, notas y enlaces

Existen en cuatro niveles. Sustituye `{nivel}` por `clients`, `projects`, `accounts` o `resources`:

| Ruta | Acceso | Qué hace |
|---|---|---|
| `GET /{nivel}/{id}/attributes` | usuario | Valores de los atributos |
| `PUT /{nivel}/{id}/attributes/{def}` | usuario | Pone un valor: `value`. Con `null` se quita |
| `GET /{nivel}/{id}/notes` | usuario | Notas |
| `POST /{nivel}/{id}/notes` | usuario | Añade una, en Markdown: `body` |
| `GET /{nivel}/{id}/links` | usuario | Enlaces |
| `POST /{nivel}/{id}/links` | usuario | Añade uno: `title`, `url` |
| `PATCH /notes/{id}` | usuario | Edita una nota: `body` |
| `DELETE /notes/{id}` | usuario | Borra una nota |
| `DELETE /links/{id}` | usuario | Borra un enlace |
| `GET /attributes` | usuario | Atributos definidos |
| `POST /attributes` | admin | Define uno: `name`, `type` (`bool`, `text`, `number`, `date`, `enum`, `multi_enum`), `levels` (`client`, `project`, `account`, `resource`), `options` |
| `PATCH /attributes/{id}` | admin | Lo cambia. El tipo no se puede modificar |
| `DELETE /attributes/{id}` | admin | Lo elimina con sus valores |

## Conexiones y descubrimiento

| Ruta | Acceso | Qué hace |
|---|---|---|
| `GET /connections` | admin | Conexiones, sin sus credenciales |
| `POST /connections` | admin | Crea una: `provider`, `name`, `credential_mode` (`ambient`, `access_key`, `sa_key` o `wif_config`), `credential`, `default_role_name` |
| `GET /connections/{id}` | admin | Una conexión |
| `PATCH /connections/{id}` | admin | Cambia el nombre, el rol o la credencial |
| `DELETE /connections/{id}` | admin | La elimina. `409` si alguna cuenta la usa |
| `GET /connections/{id}/identity` | admin | Identidad con la que accede |
| `GET /aws/external-id` | admin | ExternalId de la instancia |
| `GET /aws/role-template` | admin | Plantilla de CloudFormation del rol |
| `GET /aws/stackset-template` | admin | Plantilla para toda la organización |
| `GET /aws/onboarding` | admin | Datos y enlaces para desplegar el rol: `connection_id` |
| `GET /discovery-sources` | admin | Orígenes de descubrimiento |
| `POST /discovery-sources` | admin | Crea uno: `kind` (`aws_org`), `external_id`, `name`, `connection_id`, `role_arn` |
| `PUT /discovery-sources/{id}/trail` | admin | Trail de la organización: `trail_uri`, `trail_account_id` |
| `POST /discovery-sources/{id}/run` | admin | Lo ejecuta ahora |
| `DELETE /discovery-sources/{id}` | admin | Lo elimina |
| `GET /registry-credentials` | admin | Credenciales de registries, sin la contraseña |
| `POST /registry-credentials` | admin | Añade una: `host`, `username`, `password` |
| `DELETE /registry-credentials/{id}` | admin | La elimina |

## Agentes

| Ruta | Acceso | Qué hace |
|---|---|---|
| `GET /agents` | admin | Agentes y su estado |
| `POST /agents` | admin | Da de alta uno: `kind` (`host` o `cluster`), `name`, `client_id`. El token solo se devuelve aquí |
| `POST /agents/{id}/revoke` | admin | Lo revoca |
| `PUT /agents/{id}/resource` | admin | Lo asocia a mano: `resource_id`, o `null` para quitarla |
| `POST /agents/{id}/auto-link` | admin | Vuelve a la asociación automática |
| `GET /agent-settings` | admin | Horas sin informes hasta darlo por obsoleto |
| `PUT /agent-settings` | admin | Las cambia: `stale_hours` |

## Ajustes

| Ruta | Acceso | Qué hace |
|---|---|---|
| `GET /retention` | admin | Plazos de retención y última limpieza |
| `PUT /retention` | admin | Los cambia: `deleted_resource_days`, `change_event_days` |
| `POST /retention/run` | admin | Lanza la limpieza ahora |
| `GET /settings/oidc` | admin | Configuración del inicio de sesión único |
| `PUT /settings/oidc` | admin | La cambia |
| `POST /settings/oidc/test` | admin | Comprueba un emisor: `issuer` |
