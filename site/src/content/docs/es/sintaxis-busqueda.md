---
title: Sintaxis de búsqueda
description: Referencia completa de todo lo que entiende la caja de búsqueda, con cada filtro, sus valores y sus límites.
section: guides
order: 3
alt: search-syntax
---

Esta página es la referencia: recoge todo lo que se puede escribir en la caja de búsqueda. Si estás empezando, lee antes [Cómo buscar](../busqueda/), con ejemplos por situación y los errores más comunes.

## Resumen

Una búsqueda tiene como máximo **un término** y todos los **filtros** `clave:valor` que hagan falta, en cualquier orden:

```text
postgresql < 15 client:"ACME Corp" region:eu-west-1
└── término ──┘ └──────────── filtros ────────────┘
```

| Para buscar por… | Escribe | Detalle |
|---|---|---|
| Dirección o rango | `10.0.3.15`, `10.0.0.0/16` | [IPs y rangos](#ips-y-rangos) |
| Dominio | `api.example.com`, `*.example.com` | [FQDN](#fqdn) |
| Nombre o identificador | `checkout`, `i-0abc123` | [Nombre](#nombre-o-identificador) |
| Versión de un servicio | `postgresql < 15` | [Versiones](#versiones-de-servicios-gestionados-y-runtimes) |
| Software instalado | `php 7.4`, `software:openssl` | [Software](#software-instalado) |
| Tipo, cuenta, región, tag… | `type:vm`, `tag:env=prod` | [Filtros](#filtros) |
| Certificados | `cert:expiring` | [Certificados](#certificados-tls) |
| Claves y TLS | `key:quantum-vulnerable`, `tls:<1.2` | [Claves y TLS](#claves-y-tls) |
| Tus propios campos | `attr:CMS=true` | [Atributos](#atributos-personalizados) |
| Todo | `*` | [Todos los recursos](#todos-los-recursos) |
| También lo eliminado | añade `deleted:true` | [Eliminados](#recursos-eliminados) |

## Qué se detecta automáticamente

| Escribes | Se interpreta como |
|---|---|
| `10.0.3.15`, `2001:db8::1` | IP exacta (IPv4 o IPv6) |
| `10.0.0.0/16` | Recursos con alguna IP dentro del rango |
| `api.example.com` | FQDN exacto; si no hay ninguno, FQDN que lo contiene |
| `*.rds.amazonaws.com` | FQDN terminado en ese dominio |
| `kubernetes 1.35`, `postgresql < 15` | Producto del catálogo y versión |
| `php 7.4`, `symfony/http-kernel < 6` | Software instalado y versión |
| `*` | Todos los recursos |
| Cualquier otro texto | Nombre o identificador del recurso |

### IPs y rangos

Una IP devuelve **todas** las coincidencias, aunque esté repetida en varios clientes o cuentas, algo habitual con IPs privadas. Cada resultado indica si la IP es pública o privada. Un rango CIDR devuelve los recursos con alguna IP dentro de él.

### FQDN

Un nombre con al menos un punto y una última etiqueta de letras (`api.example.com`) se busca como FQDN exacto, sin distinguir mayúsculas y con o sin punto final. Si no hay coincidencia exacta, la búsqueda se repite sola buscando FQDN que contengan ese texto, y la etiqueta lo indica con «(sin coincidencia exacta)».

Con `*.` delante se buscan los FQDN terminados en ese dominio: `*.example.com` encuentra `api.example.com` y `web.eu.example.com`.

### Nombre o identificador

El resto del texto se busca en el nombre y en el identificador nativo del recurso (el id de instancia, el nombre del bucket…), sin distinguir mayúsculas. Con 3 caracteres o más se buscan los que **contienen** el texto; con menos, los que **empiezan** por él.

El texto se busca tal cual, espacios incluidos: `web prod` encuentra «web prod», pero no «web-prod-01» ni «prod-web». Tampoco hay comodines dentro de un nombre: escribe `web-prod` en lugar de `web-prod*`.

### Todos los recursos

`*` devuelve todos los recursos. Es útil combinado con filtros, por ejemplo `* client:"ACME Corp" type:managed_db`. Las cifras del resumen de la página de inicio y de cada cliente, proyecto y cuenta abren búsquedas de este tipo.

## Filtros

Los filtros tienen la forma `clave:valor` y se pueden poner en cualquier orden, solos o junto a un término de búsqueda.

| Filtro | Qué hace | Ejemplo |
|---|---|---|
| `type:` | Tipo normalizado o tipo nativo del proveedor | `type:k8s_cluster`, `type:aws.ec2.instance` |
| `provider:` | Proveedor | `provider:gcp` |
| `region:` | Región, valor exacto | `region:eu-west-1` |
| `client:` | Nombre del cliente, exacto y sin distinguir mayúsculas | `client:"ACME Corp"` |
| `project:` | Nombre del proyecto, igual que `client:` | `project:web` |
| `account:` | Nombre de la cuenta o su identificador (id de cuenta AWS o id de proyecto GCP) | `account:123456789012` |
| `product:` | Producto de la versión del recurso | `product:postgresql` |
| `version:` | Versión tal como la da el proveedor, valor exacto | `version:8.0.35` |
| `tag:` | Tag o label con un valor concreto, o con cualquier valor si se omite `=valor`. Distingue mayúsculas | `tag:env=prod`, `tag:owner` |
| `attr:` | Atributo personalizado (ver más abajo) | `attr:CMS=true` |
| `software:` o `sw:` | Software instalado (ver más abajo) | `software:openssl` |
| `cert:` o `certificate:` | Certificados TLS (ver más abajo) | `cert:expires<30d` |
| `key:` | Claves de KMS y Cloud KMS (ver más abajo) | `key:quantum-vulnerable` |
| `tls:` | TLS de balanceadores y CDN (ver más abajo) | `tls:<1.2` |
| `deleted:` | Incluye los recursos eliminados con `true`, `yes` o `1`. No funciona solo: necesita un término u otro filtro | `* deleted:true` |

Los tipos normalizados son `vm`, `k8s_cluster`, `managed_db`, `load_balancer`, `cdn`, `vpc`, `subnet`, `routes`, `object_storage`, `serverless_function`, `serverless_container`, `certificate` y `crypto_key`. Los tipos nativos siguen la forma `proveedor.servicio.recurso`, por ejemplo `aws.rds.cluster`, `aws.elbv2.alb`, `gcp.container.cluster` o `gcp.run.service`.

### Cómo se combinan

- Filtros de claves distintas se combinan con «y»: `type:vm region:eu-west-1` son las máquinas de esa región.
- Varios valores de la misma clave se combinan con «o»: `provider:aws provider:gcp`.
- Un término y filtros se combinan con «y»: `web type:load_balancer` son los balanceadores cuyo nombre contiene «web».
- No hay operadores `AND`, `OR` ni `NOT`, ni se puede negar un filtro. La excepción es `!=`, que existe en las versiones y en `attr:`.
- No dejes espacio tras los dos puntos: `type: vm` se busca como texto.
- Las comillas agrupan un valor con espacios, también después de la clave: `client:"ACME Corp"`, `tag:"Cost Center=IT"`.
- Una palabra con dos puntos cuya clave no es un filtro conocido se queda en el texto de búsqueda. Así, una IPv6 o un `host:puerto` no se confunden con un filtro.

## Versiones de servicios gestionados y runtimes

Para buscar por versión escribe el producto y, detrás, la versión o una condición. La versión se compara número a número, nunca como texto, así que `8.1` no casa con `8.10`.

Productos que entiende la búsqueda, con sus alias:

| Producto | Alias | Qué incluye |
|---|---|---|
| `kubernetes` | `k8s`, `eks`, `gke` | Clusters EKS y GKE |
| `mysql` | `aurora-mysql` | RDS MySQL, Aurora MySQL y Cloud SQL para MySQL |
| `postgresql` | `postgres`, `aurora-postgresql` | RDS PostgreSQL, Aurora PostgreSQL y Cloud SQL para PostgreSQL |
| `mariadb` | | RDS MariaDB |
| `oracle` | | RDS para Oracle |
| `sqlserver` | `mssql` | RDS para SQL Server y Cloud SQL para SQL Server |
| `python`, `nodejs` (`node`), `java`, `dotnet` (`.net`), `ruby`, `go` (`golang`), `php` | | Runtimes de funciones serverless y, si hay inventario interno, runtimes instalados |

Formas de la condición:

| Escribes | Coincide con |
|---|---|
| `kubernetes 1.35` | 1.35 y cualquier 1.35.x |
| `mysql 8.0` | 8.0 y cualquier 8.0.x, pero no 8.01 |
| `postgresql < 15` | Versiones anteriores a 15 (cualquier 14.x o inferior) |
| `postgresql <= 15` | Hasta cualquier 15.x |
| `kubernetes > 1.33` | 1.34 o posterior |
| `kubernetes >= 1.33` | 1.33.x o posterior |
| `mysql != 5.7` | Todo lo que no sea 5.7.x |
| `postgresql >= 13 < 15` | Las dos condiciones a la vez (también separadas por coma) |

Los operadores son `=`, `!=`, `<`, `<=`, `>` y `>=`, con o sin espacio delante de la versión.

**Versiones con menos detalle.** Algunos proveedores dan una versión incompleta: el runtime `python3.12` de Lambda no dice el parche. Si la condición no se puede decidir con lo que se sabe, el recurso no se mezcla con los resultados: aparece aparte, en «Indeterminadas». Por ejemplo, `python < 3.13` incluye `python3.12`, pero `python >= 3.12.4` lo deja como indeterminado. Los runtimes de solo sistema operativo, como `provided.al2023`, no tienen lenguaje ni versión y no salen en estas búsquedas.

Con `php 7.4`, `python 3.12` y el resto de runtimes, la búsqueda mira a la vez la versión que da el proveedor (por ejemplo, el runtime de una Lambda .zip) y los runtimes del inventario interno de máquinas e imágenes.

## Software instalado

Si tienes inventario interno (por el agente o por el escaneo de imágenes), puedes buscar cualquier paquete o librería por su nombre:

- `software:openssl` o `sw:openssl`: cualquier versión.
- `software:openssl 3.0`, `sw:openssl < 3`: con una condición detrás.
- `symfony/http-kernel < 6`, `django >=5,<6`: nombre del paquete seguido de una condición, sin `software:`.

La condición se interpreta con las reglas del ecosistema de cada paquete: epoch y revisión en Debian y RPM, especificadores de PEP 440 en Python, rangos de npm y Composer (`^6.4`, `~2.0`), y operadores (`=`, `!=`, `<`, `<=`, `>`, `>=`) en el resto. Una versión sola es un prefijo, como en los servicios gestionados.

Si escribes «nombre número» y no existe ningún paquete con ese nombre, se busca como texto normal. Y al revés: si buscas una sola palabra que también es un paquete instalado, la interfaz te lo avisa y ofrece «Buscar como software».

Cada resultado muestra hasta cinco coincidencias con su versión y su origen: el agente de la máquina, una imagen (con su digest) y cómo la usa el recurso (contenedor, workload o serverless), o solo el runtime.

**No encontrado no es lo mismo que no inventariado.** Junto a los resultados, un aviso cuenta los recursos de ese ámbito que no tienen inventario interno completo, agrupados por motivo (sin agente, registry inaccesible, solo runtime…). Que un recurso no aparezca no significa que no tenga ese software si no se ha podido inventariar.

## Certificados TLS

`cert:` busca certificados de AWS Certificate Manager, Certificate Manager de Google Cloud, los certificados SSL de Compute Engine y los que reportan los agentes desde máquinas y clusters. Cada resultado es el recurso que tiene el certificado (el certificado del proveedor, o la máquina o el cluster del agente) con los certificados que coinciden.

| Escribes | Encuentra |
|---|---|
| `cert:all` o `cert:*` | Todos los certificados |
| `cert:expired` | Ya caducados |
| `cert:expiring` | Que caducan dentro del umbral de la política (30 días por defecto) |
| `cert:expires<30d` | Que caducan en menos de esos días, incluidos los caducados |
| `cert:weak` | Débiles según la política: por defecto, clave RSA de menos de 2048 bits o firma MD2, MD5 o SHA-1 |
| `cert:domain:tienda.example.com` | Válidos para ese nombre, también mediante un comodín como `*.example.com` |
| `cert:domain:*.example.com` | Para ese dominio o cualquier nombre bajo él |
| `cert:issuer:"Let's Encrypt"` | Con un emisor que contiene el texto |
| `cert:alg:rsa-1024`, `cert:alg:ecdsa`, `cert:alg:sha1` | Algoritmo de clave, con o sin tamaño, o hash de la firma |
| `cert:sha256:<huella>` | Un certificado por su huella SHA-256, con o sin dos puntos |

`cert:alg:` admite `rsa`, `ecdsa` y `ed25519`, y los hashes `md2`, `md5`, `sha1`, `sha256`, `sha384` y `sha512`. El texto suelto junto a `cert:`, `key:` o `tls:` filtra por nombre.

Varios filtros `cert:` deben cumplirse a la vez y se combinan con el resto: `cert:expiring client:ACME` o `cert:weak type:vm`. Si un certificado coincide en un agente que no está asociado a una máquina o a un cluster, los resultados lo cuentan aparte y aparece en la página «Certificados». Al buscar un nombre suelto como `tienda.example.com`, la interfaz avisa si hay certificados válidos para él.

La página «Certificados» muestra cada certificado una vez, por su huella, con todos los sitios donde está: el mismo certificado importado en ACM e instalado en tres máquinas es una fila con cuatro ubicaciones. Su ficha muestra además los balanceadores y las CDN que lo usan. Las cifras de caducados, próximos a caducar y débiles del resumen abren esa página con el mismo ámbito. Un administrador cambia los umbrales en «Política», en esa misma página; se aplican al consultar y no generan avisos.

## Claves y TLS

`key:` y `tls:` buscan en el [inventario criptográfico](../criptografia/). Cada resultado es la clave, o el balanceador o la CDN, con la clave o los listeners que coinciden.

| Escribes | Coincide con |
|---|---|
| `key:*` | Todas las claves de KMS y Cloud KMS |
| `key:quantum-vulnerable` | Claves que un ordenador cuántico podría romper: RSA y curvas elípticas |
| `key:quantum-safe` | Claves simétricas (AES, HMAC) y poscuánticas (ML-DSA, ML-KEM, SLH-DSA) |
| `key:alg:rsa-2048`, `key:alg:ec-p256`, `key:alg:ml-dsa-65` | Algoritmo, con o sin tamaño, curva o conjunto de parámetros |
| `key:usage:sign` | Uso: `encrypt`, `sign`, `mac`, `key_agreement`, `kem` o `wrap` |
| `key:managed:customer` | Claves gestionadas por el cliente, o `provider` para las que crea la nube para sus servicios |
| `tls:*` | Todos los listeners HTTPS o TLS y todas las CDN |
| `tls:weak` | Débiles según la política TLS: por defecto, aceptan TLS 1.0 o 1.1 o una suite débil (RC4, DES, 3DES, NULL, EXPORT, anónima) |
| `tls:<1.2` | Aceptan alguna versión anterior a TLS 1.2 |
| `tls:1.0`, `tls:ssl3` | Aceptan esa versión |
| `tls:no-pq`, `tls:pq` | Sin o con intercambio de claves poscuántico en TLS 1.3 |
| `tls:policy:2016-08` | Política de seguridad cuyo nombre contiene el texto |
| `tls:cipher:CBC` | Aceptan una suite cuyo nombre contiene el texto. Los nombres son los de IANA (`TLS_RSA_WITH_AES_128_CBC_SHA`), no los de OpenSSL (`AES128-SHA`) |

Se combinan con el resto de filtros (`tls:weak client:ACME`, `key:quantum-vulnerable type:crypto_key provider:gcp`), pero `key:`, `tls:` y `cert:` buscan cosas distintas, así que va uno por búsqueda.

## Atributos personalizados

`attr:` filtra por los atributos que define un administrador:

| Escribes | Coincide con |
|---|---|
| `attr:CMS` | Elementos con cualquier valor en el atributo |
| `attr:CMS=true` | Valor igual (en sí/no valen `true`, `false`, `sí` y `no`) |
| `attr:Plataforma!=WordPress` | Valor distinto; los elementos sin valor no cuentan |
| `attr:"Nivel de soporte=Gold"` | Comillas si el nombre o el valor tienen espacios |
| `attr:Horas>=10` | En números y fechas, también `<`, `<=`, `>` y `>=` |
| `attr:Renovación<2027-01-01` | Fechas como `AAAA-MM-DD` o `DD/MM/AAAA` |

El texto y las listas no distinguen mayúsculas. En las listas de varias opciones, `=` casa si el elemento tiene esa opción entre las suyas. Un atributo que no existe o un valor que no encaja con su tipo dan un error que lo explica.

Los atributos no se heredan: un recurso solo casa por su propio valor, no por el de su cliente. Si la búsqueda solo tiene filtros de atributos y de jerarquía (`client:`, `project:`, `account:`), además de los recursos verás aparte los clientes, proyectos y cuentas que tienen ese valor, hasta 50 por nivel.

## Recursos eliminados

Por defecto solo se buscan los recursos activos. Añade `deleted:true` para incluir los eliminados: cada uno lleva una marca con su fecha de borrado y, en las búsquedas por IP o FQDN, el periodo en que tuvo esa dirección. Así, si una IP pasó de un recurso a otro, verás los dos con sus fechas.

Si una búsqueda no devuelve nada, la interfaz ofrece el botón «Buscar también en recursos eliminados», que repite la consulta con `deleted:true`.

## Agrupar y paginar

Los resultados se pueden agrupar con «Por cliente», «Por proyecto» o «Por cuenta» para ver cuántas coincidencias hay en cada uno, por ejemplo para saber qué clientes tienen clusters por debajo de una versión.

Las páginas son de 50 resultados y «Cargar más» trae la siguiente. El total se cuenta hasta 10.000; por encima se muestra «Más de 10.000». Si una búsqueda por versión abarca demasiados recursos de un producto, se pide que la acotes con un filtro de cliente o de tipo.

## Límites

| Límite | Valor |
|---|---|
| Longitud de la búsqueda | 2.000 bytes |
| Filtros | 50 |
| Condiciones de versión | 10, y 100 caracteres en total |
| Tiempo | 15 segundos |
| Total contado | 10.000 resultados |

## Desde la API y los agentes de IA

La misma sintaxis vale en `GET /api/search` ([API](../api/#buscar)) y en la herramienta `search` del [servidor MCP](../agentes-ia/).
