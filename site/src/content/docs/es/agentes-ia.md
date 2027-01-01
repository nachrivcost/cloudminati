---
title: Agentes de IA (MCP)
description: Conecta Claude Code o cualquier otro cliente MCP a Cloudminati para que un agente de IA consulte el inventario, en solo lectura.
section: guides
order: 6
alt: ai-agents
---

## Para qué sirve

Cloudminati ofrece un endpoint MCP (Model Context Protocol) para que un agente de IA responda preguntas sobre el inventario, como «¿qué clientes usan una versión de PHP anterior a la 8.1?» o «¿a qué cuenta pertenece la 10.0.3.15?». El agente hace las mismas búsquedas que harías en el buscador y consulta el detalle, el histórico y el inventario interno de los recursos.

El acceso es de solo lectura: ninguna herramienta modifica nada en Cloudminati ni en las cuentas cloud, tampoco para administradores. El agente ve exactamente lo mismo que ve en la interfaz web el usuario dueño del token.

## Crear un token

1. Abre el menú de usuario, abajo en la barra lateral, y elige **«Agentes de IA (MCP)»**.
2. Pon al token un nombre que indique dónde se usa (por ejemplo, «Claude Code en mi portátil») y elige cuánto dura: 30, 90 o 365 días.
3. Copia el token. Solo se muestra una vez; Cloudminati guarda únicamente su hash.

Cada usuario puede tener hasta 20 tokens. Un token solo abre el endpoint MCP: no da acceso a la interfaz web ni a la API de usuario.

## Conectar Claude Code

El mismo diálogo muestra el comando con la dirección de tu instancia y el token:

```bash
claude mcp add --transport http cloudminati https://cloudminati.example.com/mcp --header "Authorization: Bearer cmt_..."
```

## Conectar otro cliente

Sirve cualquier cliente compatible con el transporte Streamable HTTP. Configura:

| Ajuste | Valor |
|---|---|
| URL | `https://<tu instancia>/mcp` |
| Cabecera | `Authorization: Bearer <token>` |

El endpoint se sirve en la misma dirección y puerto que la interfaz web, así que no necesita otro puerto ni reglas nuevas en el proxy.

## Herramientas disponibles

| Herramienta | Qué devuelve |
|---|---|
| `search` | Los resultados de una consulta con la [sintaxis de búsqueda](../sintaxis-busqueda/), con cliente, proyecto y cuenta, paginados |
| `get_resource` | El detalle de un recurso: tipo, estado, versión, tags, IPs, FQDN, atributos propios, notas, enlaces y certificados |
| `resource_history` | Los cambios de un recurso, con fecha y autor, paginados y por rango de fechas |
| `resource_inventory` | El software de una máquina, cluster, función o contenedor, filtrable por nombre de paquete |
| `overview` | El resumen de la instancia, de un cliente, de un proyecto o de una cuenta |
| `list_accounts` | Las cuentas cloud con su estado, última sincronización y número de recursos; puede devolver solo las que tienen problemas |
| `list_hierarchy` | Clientes y proyectos, para resolver los nombres de una pregunta |
| `get_certificate` | Un certificado TLS por su huella SHA-256, con todos los sitios donde aparece |
| `get_cbom` | El [CBOM](../criptografia/) de la instancia, un cliente, un proyecto o una cuenta, en CycloneDX 1.7 |

Los datos están tan al día como la última sincronización de cada cuenta, normalmente de hace menos de una hora.

## Revocar un token

En el mismo diálogo, la lista muestra cada token con su fecha de creación, su caducidad y su último uso. El icono de la papelera lo revoca: la siguiente petición con ese token se rechaza. Desactivar un usuario, cambiar su contraseña o cerrar sus sesiones revoca también todos sus tokens.

## Auditoría

Cada llamada a una herramienta queda en el log de la instancia con el usuario, la herramienta y su duración (`mcp tool call`), igual que el alta y la revocación de tokens.
