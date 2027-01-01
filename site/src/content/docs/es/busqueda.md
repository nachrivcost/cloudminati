---
title: Cómo buscar
description: Qué escribir según lo que quieras encontrar, cómo afinar una búsqueda, cómo leer los resultados y qué revisar si no sale lo que esperas.
section: guides
order: 2
alt: search
---

## Lo esencial

1. Pulsa `/` en cualquier página, o ve a **Búsqueda**.
2. **Escribe lo que tengas**: una IP, un dominio, un nombre o un producto con su versión. No hay que indicar de qué tipo es.
3. **Añade filtros** `clave:valor` si salen demasiados resultados, por ejemplo `type:vm` o `client:"ACME Corp"`.
4. **Lee las etiquetas** que aparecen sobre los resultados: dicen cómo se ha entendido la búsqueda. Si no es lo que querías, ahí se ve por qué.

Se busca siempre en todos los clientes y solo entre los recursos activos. Esta página reúne lo que se usa a diario. La lista completa está en [Sintaxis de búsqueda](../sintaxis-busqueda/).

## Qué escribir en cada caso

### Tengo una dirección o un dominio

| Quiero saber… | Escribe |
|---|---|
| De quién es una IP | `203.0.113.92` |
| De quién **era** una IP que ya no está en uso | `203.0.113.92 deleted:true` |
| Qué hay en un rango | `10.40.0.0/16` |
| Qué hay en ese rango en un solo cliente | `10.40.0.0/16 client:"ACME Corp"` |
| Qué recurso responde a un dominio | `api.example.com` |
| Todos los nombres bajo un dominio | `*.example.com` |

### Tengo un nombre o un identificador

| Quiero encontrar… | Escribe |
|---|---|
| Una máquina por su id | `i-0abc123def456` |
| Lo que contenga «checkout» en el nombre | `checkout` |
| Solo los balanceadores con ese nombre | `checkout type:load_balancer` |
| Lo que lleva un tag | `tag:env=prod` |
| Lo que tiene el tag, valga lo que valga | `tag:owner` |

### Quiero una lista

| Quiero ver… | Escribe |
|---|---|
| Todas las bases de datos | `type:managed_db` |
| Todas las máquinas de un cliente en una región | `type:vm client:"ACME Corp" region:eu-west-1` |
| Las funciones de AWS y de GCP | `type:serverless_function` |
| Todo lo de una cuenta | `account:123456789012` |
| Todos los PostgreSQL, en cualquier versión | `product:postgresql` |
| Absolutamente todo | `*` |

### Me preocupa una versión

| Quiero saber… | Escribe |
|---|---|
| Qué PostgreSQL son anteriores al 15 | `postgresql < 15` |
| Qué clusters están en Kubernetes 1.33 | `kubernetes 1.33` |
| Qué MySQL están entre dos versiones | `mysql >= 5.7 < 8.0` |
| Dónde queda PHP 7.4 | `php 7.4` |
| Dónde está instalado un paquete | `software:openssl` |
| Dónde está en una versión vulnerable | `software:openssl < 3.0.7` |

El software instalado dentro de máquinas y clusters solo se conoce con el [agente](../agente/). Las imágenes de Lambda y Cloud Run se escanean sin él.

### Certificados, claves y TLS

| Quiero saber… | Escribe |
|---|---|
| Qué certificados caducan este mes | `cert:expires<30d` |
| Cuáles ya han caducado | `cert:expired` |
| Qué certificados sirven para un dominio | `cert:domain:tienda.example.com` |
| Qué endpoints aceptan TLS antiguo | `tls:<1.2` |
| Qué claves son vulnerables a la computación cuántica | `key:quantum-vulnerable` |

### Tus propios datos

| Quiero saber… | Escribe |
|---|---|
| Qué recursos están marcados como CMS | `attr:CMS=true` |
| Qué contratos vencen antes de una fecha | `attr:Renovación<2027-06-30` |

Los nombres dependen de los atributos que haya definido un administrador.

## Afinar una búsqueda paso a paso

Supón que hay que avisar a los clientes con bases de datos PostgreSQL antiguas en producción:

| Paso | Búsqueda | Qué consigue |
|---|---|---|
| 1 | `postgresql` | Nada útil: sin versión, busca ese texto en los nombres |
| 2 | `product:postgresql` | Todos los PostgreSQL |
| 3 | `postgresql < 15` | Solo los antiguos |
| 4 | `postgresql < 15 tag:env=prod` | Solo los de producción |
| 5 | La misma, con **Por cliente** | A cuántos afecta en cada cliente |

Para compartirla, copia la dirección del navegador: lleva la búsqueda dentro.

### Cómo se combinan los filtros

- Filtros **distintos** se suman: `type:vm region:eu-west-1` son máquinas **y** de esa región.
- El **mismo** filtro repetido amplía: `region:eu-west-1 region:eu-west-3` es una región **o** la otra.
- Los valores con espacios van entre comillas: `client:"ACME Corp"`.

## Leer los resultados

- **Coincidencia:** la IP, el dominio o la versión por la que ha salido ese recurso. En las IPs indica si es pública o privada.
- **La misma IP en varios clientes** es normal con direcciones privadas. Distínguelas por el cliente y la cuenta.
- **Indeterminadas:** recursos cuya versión tiene menos detalle del que pides. Pueden cumplir la condición o no, así que revísalos a mano.
- **Sin inventario interno:** en las búsquedas de software, el número de recursos que no se han podido mirar por dentro. Que un recurso no salga no prueba que no tenga el paquete.
- **Eliminado:** con `deleted:true`, la fecha en que desapareció y el periodo en que tuvo esa IP.

## Si no sale lo que esperas

| Escribiste | Qué pasa | Escribe |
|---|---|---|
| `client:ACME Corp` | Sin comillas, el cliente es «ACME» y «Corp» pasa a ser texto | `client:"ACME Corp"` |
| `client:acme` | Clientes, proyectos y cuentas se comparan por el nombre completo, no por una parte | `client:"ACME Corp"` |
| `type:ec2` | No es un tipo conocido, y no da error: no encuentra nada | `type:vm` |
| `region:eu` | La región es exacta | `region:eu-west-1` |
| `type: vm` | Con un espacio tras los dos puntos se busca como texto | `type:vm` |
| `tag:env:prod` | El valor va detrás de `=` | `tag:env=prod` |
| `tag:Env=Prod` | Los tags distinguen mayúsculas | Escríbelo como está en la nube |
| `web prod` | Busca ese texto seguido, con el espacio | `web-prod`, o solo la palabra más rara |
| `web*` | No hay comodines en los nombres. Ya se busca cualquier nombre que contenga el texto | `web` |
| `10.0.0.*` | Los rangos van en notación CIDR | `10.0.0.0/24` |
| `https://api.example.com/login` | Solo se busca el dominio | `api.example.com` |
| `10.0.3.15:443` | Sobra el puerto | `10.0.3.15` |
| `postgresql` | Sin versión, busca en los nombres | `product:postgresql` |
| `version:15` | Es el texto exacto que da el proveedor | `postgresql 15` |
| `deleted:true` | Le falta algo que buscar | `* deleted:true` |
| `web OR api`, `-type:vm` | No hay `OR`, `NOT` ni filtros negados | Haz dos búsquedas |

Si la búsqueda está bien escrita y aun así falta un recurso, comprueba tres cosas:

1. **Que su cuenta esté asignada.** Las de **Cuentas por asignar** no se buscan.
2. **Que la cuenta esté sincronizada.** En su ficha verás la fecha y los errores. Un recurso creado hace unos minutos no aparece hasta la siguiente sincronización.
3. **Que Cloudminati inventaríe ese tipo.** La lista está en [Qué es Cloudminati](../introduccion/#proveedores-y-tipos-de-recurso).
