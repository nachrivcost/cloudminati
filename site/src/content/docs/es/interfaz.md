---
title: Conocer la interfaz
description: Qué hay en cada opción del menú, qué muestra cada ficha y cómo llegar rápido a lo que buscas.
section: guides
order: 1
alt: interface
---

## Cómo está organizado todo

El inventario tiene cuatro niveles, y la interfaz los sigue siempre en el mismo orden:

```text
Cliente  ›  Proyecto  ›  Cuenta cloud  ›  Recurso
```

Se puede recorrer bajando de nivel en nivel, o ir directamente al recurso con la búsqueda. Lo habitual es lo segundo.

## El menú

| Opción | Para qué sirve |
|---|---|
| **Caja de búsqueda** | Encima del menú, en todas las páginas. Pulsa `/` para escribir en ella y `Intro` para buscar. |
| **Inicio** | La búsqueda y el resumen de todos los clientes. |
| **Búsqueda** | La búsqueda completa: resultados, agrupación y ejemplos. Se explica en [Cómo buscar](../busqueda/). |
| **Clientes** | La lista de clientes. Cada uno lleva a sus proyectos y cuentas. |
| **Cuentas** | Todas las cuentas de AWS y proyectos de GCP. **Solo con problemas** deja las que fallan. |
| **Certificados** | Los certificados TLS de todos los clientes, con su caducidad y los sitios donde están. |
| **Cuentas por asignar** | Cuentas registradas o descubiertas que aún no tienen proyecto. No se sincronizan ni salen en las búsquedas. |

Los administradores ven además:

| Opción | Para qué sirve |
|---|---|
| **Conexiones** | Identidades con las que se accede a AWS y GCP, descubrimiento de cuentas y credenciales de registries. |
| **Agentes** | Alta, estado, asociación y revocación de los [agentes](../agente/). |
| **Usuarios** | Usuarios locales, roles e inicio de sesión único. |
| **Atributos** | Definición de los campos propios. |
| **Retención** | Cuánto se conservan los recursos eliminados y el histórico. |

Tu menú de usuario, abajo a la izquierda, tiene el tema claro u oscuro, el idioma, el cambio de contraseña, los tokens para [agentes de IA](../agentes-ia/) y el cierre de sesión. En pantallas pequeñas, el menú se abre con el botón de arriba a la izquierda.

## Los resúmenes

Inicio, cada cliente, cada proyecto y cada cuenta muestran el mismo resumen, limitado a su ámbito: recursos por tipo, estado de las sincronizaciones, versiones de los servicios gestionados, certificados, criptografía y cambios recientes.

**Las cifras son enlaces.** Al pulsar «Clusters K8s», una versión de PostgreSQL o los certificados caducados se abre la búsqueda con el filtro ya escrito. Es también la forma más rápida de aprender la sintaxis: pulsa una cifra y mira qué consulta ha puesto en la caja.

«Cambios recientes» recoge modificaciones y bajas. Los recursos nuevos no aparecen en esa lista.

## La ficha de una cuenta

Aquí se resuelve casi todo lo relacionado con el acceso:

- **Validar acceso** comprueba, servicio a servicio, que Cloudminati puede leer la cuenta. Si falla, muestra qué falta y ofrece la plantilla del rol.
- **Sincronizar ahora** la pone en cola por delante de las programadas.
- **Sincronizaciones** lista las últimas ejecuciones, con lo que falló en cada una.
- **Mover a otro proyecto** se lleva sus recursos y su histórico, y queda registrado.
- **Desactivar** (administradores) deja de sincronizarla sin borrar sus datos.

## La ficha de un recurso

Se llega desde cualquier resultado de búsqueda. De arriba abajo:

1. **Dónde está:** cliente, proyecto, cuenta, región e identificador.
2. **Cómo es:** estado, versión, IPs con su tipo (pública o privada), FQDN, tags y atributos del proveedor.
3. **Qué lleva dentro:** el inventario interno, si hay agente o se ha escaneado su imagen, con un filtro de paquetes.
4. **Certificados y criptografía**, si tiene.
5. **Atributos y notas** de tu equipo. Las notas admiten Markdown.
6. **Histórico:** cada cambio, con su fecha y su [autor](../historial/).

Fíjate en «Datos de la última sincronización»: la ficha es una foto de ese momento, no una consulta en directo a la nube. Si necesitas el dato de ahora, sincroniza la cuenta.

## Tres recorridos habituales

**Llega una alerta con una IP.** Pulsa `/`, pega la IP y pulsa `Intro`. El resultado dice cliente, proyecto y cuenta. Abre el recurso y mira el histórico para saber quién lo tocó por última vez. Si no sale nada, pulsa **Buscar también en recursos eliminados**.

**Hay que saber a quién afecta una versión.** Busca `postgresql < 15` y agrupa **Por cliente**. Cada cliente aparece con su número de bases de datos.

**Entra un cliente nuevo.** Crea el cliente y su proyecto en **Clientes**, despliega el rol en sus cuentas ([AWS](../conectar-aws/), [GCP](../conectar-gcp/)) y vincúlalas desde el proyecto o desde **Cuentas por asignar**.
