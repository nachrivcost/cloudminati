---
title: Usar la API
description: Cómo iniciar sesión, hacer la primera consulta, escribir datos, recorrer páginas y tratar los errores de la API REST.
section: api
order: 1
alt: api
---

Todo lo que hace la interfaz lo hace a través de una API REST, y tú puedes usar la misma desde un script. Devuelve JSON y está bajo `/api`, en la misma dirección que la interfaz.

Esta página explica cómo usarla. La lista completa de rutas está en la [referencia de la API](../referencia-api/).

## ¿API o MCP?

| Quieres… | Usa |
|---|---|
| Que un agente de IA consulte el inventario | El [servidor MCP](../agentes-ia/), con un token personal |
| Un script o una integración propia | La API REST, con usuario y contraseña |

> Los **tokens personales** (`cmt_…`) solo abren el servidor MCP. La API REST no los acepta: usa la misma sesión que el navegador.

## 1. Crea un usuario para el script

En **Usuarios → Nuevo usuario**, crea uno local con una contraseña larga y solo para eso. Dale el rol **Usuario** salvo que tenga que administrar. Los usuarios del inicio de sesión único no sirven, porque no tienen contraseña en Cloudminati.

El rol Usuario puede leer el inventario de **todos los clientes** y también asignar cuentas, sincronizarlas y editar notas y atributos. Crear clientes, proyectos y cuentas exige el rol **Administrador**. No existe un rol de solo lectura.

## 2. Inicia sesión

```sh
export CM=https://cloudminati.example.com
read -rs CM_PASSWORD && export CM_PASSWORD

CSRF=$(jq -n '{email: "informes@example.com", password: env.CM_PASSWORD}' \
  | curl -fsS -c cookies.txt -H 'Content-Type: application/json' --data-binary @- "$CM/api/auth/login" \
  | jq -r .csrf_token)
```

La respuesta deja dos cosas:

- **La cookie de sesión**, guardada en `cookies.txt`. Identifica al usuario en cada llamada. Protege el fichero como una contraseña.
- **El token CSRF**, en la variable `CSRF`. Solo hace falta para escribir.

La sesión caduca tras 12 horas sin uso o a los 7 días. Entonces la API responde `401` y hay que iniciar sesión otra vez.

## 3. Haz la primera consulta

Las lecturas solo necesitan la cookie:

```sh
curl -fsS -b cookies.txt "$CM/api/clients"
```

```json
[
  { "id": 1, "name": "ACME Corp", "created_at": "2026-11-03T09:12:44Z" },
  { "id": 2, "name": "Globex", "created_at": "2026-11-03T09:15:02Z" }
]
```

## Buscar

`GET /api/search` admite la misma [sintaxis](../sintaxis-busqueda/) que la interfaz. Con `-G` y `--data-urlencode`, curl codifica los espacios y los símbolos:

```sh
curl -fsS -b cookies.txt -G "$CM/api/search" \
  --data-urlencode 'q=postgresql < 15 client:"ACME Corp"' -d limit=100
```

| Parámetro | Para qué sirve |
|---|---|
| `q` | La búsqueda. Obligatorio |
| `limit` | Resultados por página, hasta 100. Por defecto, 50 |
| `cursor` | Página siguiente: el `next_cursor` de la respuesta anterior |
| `group_by` | `client`, `project` o `account`: añade cuántos resultados hay en cada uno |

Así es una respuesta, abreviada:

```json
{
  "query": { "kind": "ip", "term": "10.4.197.240", "explain": [{ "key": "ip", "args": ["10.4.197.240"] }] },
  "results": [
    {
      "resource_id": 120,
      "name": "prod-app-3",
      "native_id": "i-0abc123def456",
      "provider": "aws",
      "normalized_type": "vm",
      "region": "eu-west-1",
      "state": "running",
      "match": { "value": "10.4.197.240", "ip_kind": "private", "valid_from": "2026-11-03T10:02:11Z", "valid_to": null },
      "client": { "id": 1, "name": "ACME Corp" },
      "project": { "id": 1, "name": "web" },
      "account": { "id": 2, "external_id": "123456789012", "name": "acme-pro" }
    }
  ],
  "total": 1,
  "total_capped": false
}
```

- `query.explain` dice cómo se ha interpretado la búsqueda. Si el resultado no es el esperado, mira ahí primero.
- `total` cuenta hasta 10.000. Si hay más, `total_capped` es `true`.
- `indeterminate` contiene los recursos cuya versión no tiene detalle suficiente para saber si cumplen la condición.

### Recorrer todas las páginas

Repite la llamada con el `next_cursor` recibido hasta que no venga ninguno:

```sh
cursor=""
while :; do
  page=$(curl -fsS -b cookies.txt -G "$CM/api/search" \
    --data-urlencode 'q=type:managed_db' -d limit=100 --data-urlencode "cursor=$cursor") || break
  echo "$page" | jq -r '.results[] | [.client.name, .account.external_id, .name, .region] | @csv'
  cursor=$(echo "$page" | jq -r '.next_cursor // empty')
  [ -n "$cursor" ] || break
done > bases-de-datos.csv
```

## Escribir

Las llamadas que cambian algo (`POST`, `PUT`, `PATCH`, `DELETE`) necesitan además el token CSRF y el tipo de contenido:

```sh
curl -fsS -b cookies.txt -X POST "$CM/api/clients" \
  -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' \
  -d '{"name": "Initech"}'
```

Si has perdido el token, `GET /api/auth/me` lo devuelve de nuevo.

## Ejemplos habituales

Las llamadas siguientes usan estas dos funciones, para no repetir las cabeceras:

```sh
cm_get()  { local p=$1; shift; curl -fsS -b cookies.txt -G "$CM/api$p" "$@"; }
cm_send() { curl -fsS -b cookies.txt -X "$1" -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' -d "${3:-{\}}" "$CM/api$2"; }
```

**Cuentas con problemas**, para avisar en tu sistema de alertas:

```sh
cm_get /account-list -d problems=true | jq -r '.[] | .name'
```

**Alta de un cliente completo:** cliente, proyecto, cuenta de AWS y comprobación del acceso. Hace falta un usuario administrador, y el rol tiene que existir ya en la cuenta:

```sh
client=$(cm_send POST /clients '{"name": "Initech"}' | jq .id)
project=$(cm_send POST "/clients/$client/projects" '{"name": "Producción"}' | jq .id)
account=$(cm_send POST /accounts "{\"provider\": \"aws\", \"external_id\": \"123456789012\", \"name\": \"initech-pro\", \"project_id\": $project, \"connection_id\": 1}" | jq .id)
cm_send POST "/accounts/$account/validate" | jq '{ok, services}'
```

**Sincronizar una cuenta** y consultar cómo va:

```sh
run=$(cm_send POST "/accounts/$account/sync" | jq .id)
cm_get "/sync-runs/$run" | jq '{status, error_summary}'
```

**Quién cambió un recurso:**

```sh
cm_get /resources/120/events | jq -r '.events[] | [.occurred_at, .change_kind, .field, .author_id] | @tsv'
```

**Descargar el CBOM de un cliente:**

```sh
cm_get /cbom -d client_id=1 > acme.cdx.json
```

**Cerrar la sesión** al acabar:

```sh
cm_send POST /auth/logout && rm cookies.txt
```

## Errores

Un error lleva siempre un código HTTP y un mensaje, en inglés:

```json
{ "error": "missing or invalid X-CSRF-Token header" }
```

| Código | Qué significa | Qué hacer |
|---|---|---|
| `400` | La petición está mal formada, tiene un campo desconocido o una búsqueda no válida | Lee el mensaje: dice cuál es el problema |
| `401` | No hay sesión, ha caducado o la contraseña no es correcta | Inicia sesión de nuevo |
| `403` | Falta el token CSRF, o la operación es solo para administradores | Envía `X-CSRF-Token` o usa otro usuario |
| `404` | No existe ese elemento o esa ruta | Revisa el identificador |
| `409` | Choca con lo que ya hay: un nombre repetido, un cliente con proyectos | Resuelve el conflicto antes |
| `415` | Falta `Content-Type: application/json` | Añade la cabecera |
| `429` | Demasiados intentos de inicio de sesión | Espera lo que diga `Retry-After` |
| `503` | El servidor está ocupado o la consulta ha tardado demasiado | Reintenta con espera, o acota la consulta |

Cinco contraseñas erróneas seguidas bloquean el usuario durante un tiempo, y la respuesta es el mismo `401`.

## Buenas prácticas

- **Inicia sesión una vez** y reutiliza la cookie. Los inicios de sesión están limitados por IP.
- **Haz las consultas pesadas una detrás de otra.** Las búsquedas y los resúmenes se reparten por turnos entre usuarios, y varias a la vez del mismo usuario se esperan entre sí.
- **Guarda los identificadores**, no los nombres: `id` no cambia aunque se renombre el cliente o la cuenta.
- **Ignora los campos que no conozcas.** Una versión nueva puede añadir otros.
- **Lee las notas de cada versión** antes de actualizar si tienes integraciones. La API no lleva número de versión.
