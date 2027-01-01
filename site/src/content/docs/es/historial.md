---
title: Histórico de cambios
description: Qué cambios registra Cloudminati, cómo encuentra al autor en CloudTrail y Cloud Audit Logs, y cuánto tiempo los conserva.
section: guides
order: 4
alt: history
---

## Para qué sirve

Cuando algo se rompe, la primera pregunta suele ser «¿qué ha cambiado y quién lo ha hecho?». Cloudminati guarda, para cada recurso, una línea de tiempo con sus cambios, la fecha y el autor, también de los recursos que ya no existen. La ves en el panel «Histórico» de la ficha de cada recurso, y los últimos cambios aparecen también en el resumen de cada cuenta, proyecto y cliente.

El panel muestra diez cambios por página, del más reciente al más antiguo. **Más antiguo** y **Más reciente** llevan a cada extremo, y **Desde** y **Hasta** limitan la lista a un rango de fechas, ambas incluidas. La flecha junto al título pliega el panel, y el navegador lo recuerda.

## Qué se registra

Cada sincronización compara lo que devuelve el proveedor con lo guardado y anota un evento por cada campo rastreado que cambia, con su valor anterior y el nuevo.

| Cambio | Qué lo provoca |
|---|---|
| Creado | Un recurso que no existía en la sincronización anterior |
| Eliminado | Un recurso que ya no está. Se marca como eliminado con su fecha, no se borra |
| Renombrado | El nombre |
| Tags | Tags o labels añadidos, quitados o con otro valor |
| Estado | Arranque, parada y demás estados del proveedor |
| Tamaño | Tipo de instancia o clase de base de datos |
| Versión | Versión de Kubernetes, del motor de base de datos, del runtime o de la imagen de una función |
| Red | IPs, FQDN, subredes, rangos CIDR y rutas |
| Cambio | Otros campos rastreados, como la imagen de una máquina o los orígenes de una distribución de CloudFront |

Los campos rastreados son el nombre, el estado, los tags, las IPs, los FQDN y la versión, más algunos propios de cada tipo de recurso. Un cambio en un campo que no se rastrea no genera evento.

Los movimientos de la cuenta entre proyectos también aparecen en el histórico de sus recursos, con la fecha y el usuario de Cloudminati que hizo el movimiento.

Cloudminati no registra el histórico del interior de máquinas y contenedores: del inventario interno solo guarda el estado actual.

## Cómo se encuentra el autor

Comparar dos sincronizaciones dice qué cambió, pero no quién. Para eso Cloudminati lee el registro de auditoría de cada cuenta después de cada sincronización y busca el evento que explica cada cambio.

| Proveedor | Fuente | Qué se lee |
|---|---|---|
| AWS | CloudTrail `LookupEvents`, por defecto | Eventos de gestión de escritura de los servicios inventariados, en todas las regiones habilitadas de la cuenta más `us-east-1` |
| AWS | Trail de organización en S3, opcional | Los mismos eventos, leídos de los ficheros del trail en lugar de `LookupEvents` |
| GCP | Cloud Audit Logs | Registros de actividad de administración (Admin Activity) de los servicios inventariados |

En todos los casos se descartan las llamadas que fallaron, porque no cambiaron nada, y los eventos de servicios que Cloudminati no inventaría. Los permisos necesarios ya vienen en el rol de solo lectura: `cloudtrail:LookupEvents` en AWS y `logging.logEntries.list` en GCP.

Un evento casa con un cambio cuando:

- nombra al mismo recurso, por su identificador, su ARN o su nombre en la misma región;
- es de un tipo que puede producir ese cambio (por ejemplo, `StopInstances` para un cambio de estado de una instancia EC2);
- ocurrió entre el inicio de la sincronización anterior y la detección del cambio.

Si casa, el cambio toma el autor del evento y también su fecha, que es más precisa que la de la sincronización.

### AWS: CloudTrail

`LookupEvents` no necesita configuración: basta con el rol de solo lectura. Cloudminati respeta su límite de peticiones por cuenta y región, lee las regiones en paralelo y solapa cada lectura 15 minutos con la anterior para no perder eventos que CloudTrail entrega con retraso. Los duplicados se descartan.

Si tu organización ya centraliza CloudTrail en un **trail de organización** (por ejemplo, el de AWS Control Tower), las cuentas de esa organización pueden leer la auditoría de los ficheros del trail:

1. Despliega el rol en la cuenta dueña del bucket con el parámetro `OrgTrailBucket=<bucket>` y, si los logs van cifrados con SSE-KMS, `OrgTrailKmsKeyArn=<clave>`. Si la clave KMS tiene política propia, debe permitir `kms:Decrypt` a ese rol.
2. En «Conexiones», en el origen de descubrimiento de la organización, pulsa «Trail» e indica la ruta hasta el id de la organización y la cuenta del bucket.

La ruta tiene esta forma:

```text
s3://<bucket>/<prefijo>/AWSLogs/o-xxxxxxxxxx
```

Desde la siguiente lectura, las cuentas de ese origen dejan de llamar a `LookupEvents`. Si el rol no puede leer el bucket, la auditoría de la cuenta queda como no disponible y se indica el motivo. Los detalles están en [Conectar AWS](../conectar-aws/).

### GCP: Cloud Audit Logs

Los registros de actividad de administración se escriben siempre y no se pueden desactivar, así que no hay nada que activar en los proyectos de tus clientes. Cloudminati los pide en lotes de hasta 100 proyectos por petición y limita el ritmo para no agotar la cuota de la API de Cloud Logging.

Esa cuota la paga el proyecto de cuota de la identidad hub, no los proyectos de los clientes, y ese proyecto necesita la API `logging.googleapis.com` activada. Ver [Conectar GCP](../conectar-gcp/).

## Tipos de autor

Lo primero que se muestra es el nombre de quien hizo el cambio: el usuario, el rol con su sesión, la service account o el servicio. Debajo va el tipo:

| Tipo | Ejemplos |
|---|---|
| Persona | Usuario IAM, root, usuario de IAM Identity Center (también cuando entra por sus roles `AWSReservedSSO_*`), usuario federado; email de usuario en GCP |
| Rol o identidad de máquina | Cualquier otro rol asumido, otra cuenta de AWS, service account de GCP |
| Servicio del proveedor | Un servicio de AWS que actúa por su cuenta (por ejemplo, `autoscaling.amazonaws.com`), agentes de servicio de Google |
| Desconocido | Ver la tabla siguiente |

Cuando el autor entra con un rol asumido, como ocurre con el SSO de AWS, se muestran el rol y la identidad de la sesión. En GCP, si una service account actúa en nombre de otra identidad, se muestran las dos.

### Cuándo el autor es «Desconocido»

El autor desconocido siempre lleva el motivo:

| Motivo | Qué significa |
|---|---|
| El proveedor no identifica al autor | El evento existe, pero el proveedor no da la identidad |
| Sin acceso a la auditoría de la cuenta | El rol no puede leer el registro de auditoría, o la fuente no está configurada |
| Fuera de la ventana de auditoría | El cambio es más antiguo que lo que guarda el registro (90 días en CloudTrail), por ejemplo tras un periodo largo sin acceso a la cuenta |
| Sin evento de auditoría que lo explique | Hay auditoría, pero ningún evento casa con el cambio tras el periodo de espera |

## Cuánto tarda

- **El cambio** aparece en la siguiente sincronización de la cuenta, por defecto en menos de 50 minutos, o al momento con «Sincronizar ahora».
- **El autor** se busca justo después de esa sincronización. Si el evento todavía no ha llegado al registro de auditoría, el cambio se muestra como «Pendiente de atribución» y se vuelve a intentar en las sincronizaciones siguientes.
- Pasadas **2 horas** sin evento, el autor queda como «Desconocido» con el motivo «sin evento de auditoría que lo explique».

Algunos eventos de auditoría no corresponden a ningún cambio detectado, por ejemplo un tag que se cambió y se volvió a dejar como estaba entre dos sincronizaciones. Pasadas 2 horas, esos eventos se añaden al histórico del recurso con la marca «solo en auditoría».

## Recursos creados y borrados entre dos sincronizaciones

Un nodo autoescalado puede vivir diez minutos y no coincidir con ninguna sincronización. Para que no desaparezca sin dejar rastro, Cloudminati lo reconstruye a partir de la auditoría: cuando ve un evento de borrado de un recurso que ninguna sincronización llegó a ver, busca su evento de creación y da de alta el recurso como eliminado, con su alta, su baja y el autor de cada una.

- Se reconstruyen todos los tipos de recurso de AWS y casi todos los de GCP. Quedan fuera algunos balanceadores de GCP y los backends con Cloud CDN, porque su evento de borrado no basta para saber qué eran.
- Solo se conoce lo que traen los eventos: identificador, nombre, tipo, región, tags y, cuando el evento la incluye, la IP privada (las instancias EC2 la traen; las de Compute Engine, no). Estos recursos llevan la marca «reconstruido · datos parciales».
- Sus IPs y FQDN se guardan como periodos cerrados, así que la búsqueda con `deleted:true` los encuentra.
- El evento de creación se busca entre los eventos de auditoría de los últimos 7 días. Sin auditoría disponible no hay reconstrucción.

## Desde cuándo hay histórico

Cloudminati registra cambios desde la primera sincronización de cada cuenta. No reconstruye el pasado a partir de la auditoría. Por eso el panel de histórico indica «Seguimiento de cambios desde el …» con la fecha de la primera sincronización de la cuenta.

- Los recursos que ya existían en esa primera sincronización no tienen evento de creación: su primera entrada es «Presente en la primera sincronización» y, si la API del proveedor la da, la fecha de creación en el proveedor.
- Los cambios detectados antes de la primera lectura de la auditoría de la cuenta aparecen como «Sin autor».
- La primera lectura de la auditoría empieza en ese momento; no se cargan eventos anteriores.

## Retención y borrado

El histórico no crece sin límite. Una tarea diaria aplica la política de retención, que un administrador configura en la página «Retención»:

| Dato | Plazo por defecto |
|---|---|
| Recursos eliminados, con todo su histórico | 90 días desde su eliminación |
| Eventos de cambio de todos los recursos | 365 días |

Cada plazo admite entre 0 y 3.650 días; 0 significa conservar siempre. En la misma página, «Limpiar ahora» borra en el momento lo que supere los días que indiques, sin cambiar la política, y se muestra el resultado de la última ejecución.

Un administrador también puede pulsar «Borrar definitivamente» en la ficha de un recurso eliminado: se borran el recurso y todo su histórico, y no se puede deshacer.

Los eventos de auditoría en bruto que se leen de CloudTrail o de Cloud Audit Logs solo se usan para atribuir y reconstruir cambios, y se purgan a los 7 días. Lo que queda es el autor ya asignado a cada cambio.
