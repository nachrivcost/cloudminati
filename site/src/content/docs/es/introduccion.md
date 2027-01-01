---
title: Qué es Cloudminati
description: Una CMDB multi-cloud autoalojada y de solo lectura para consultoras que gestionan las cuentas de AWS y GCP de muchos clientes.
section: start
order: 1
alt: introduction
---

## El problema

Una consultora cloud gestiona infraestructura de muchos clientes repartida en muchas cuentas de AWS y proyectos de GCP. Cuando llega una alerta con una IP o un nombre, o cuando sale una vulnerabilidad en una versión concreta, la pregunta es siempre la misma: ¿de qué cliente es esto y dónde está? Sin una vista unificada, la respuesta pasa por entrar cuenta por cuenta.

Cloudminati inventaría los recursos de todas esas cuentas, los ordena por cliente y proyecto, guarda el histórico de cambios con su autor y permite buscarlo todo desde una sola caja de búsqueda.

## Qué hace y qué no hace

Cloudminati es de **solo lectura**: nunca crea, modifica ni borra recursos en las nubes de tus clientes. Tampoco monitoriza ni genera alertas; está pensado para investigar cuando una alerta llega por otro lado.

Es **autoalojado**: cada consultora despliega su propia instancia en su infraestructura. Una instancia sirve a una sola consultora, y la usan sus técnicos, no los clientes finales. La interfaz está en inglés y en español, y cada usuario elige el idioma en el menú de usuario o en la pantalla de inicio de sesión.

## La jerarquía

Todo el inventario se organiza en cuatro niveles:

1. **Cliente**: un cliente de la consultora.
2. **Proyecto**: un proyecto de negocio de ese cliente (no confundir con un proyecto de GCP).
3. **Cuenta cloud**: una cuenta de AWS o un proyecto de GCP. Cada cuenta pertenece a un solo proyecto, y un proyecto puede tener cuentas de varios proveedores.
4. **Recurso**: una máquina, un cluster, una base de datos, un balanceador y el resto de tipos inventariados.

Las cuentas se vinculan a los proyectos a mano, de una en una o en bloque, y se pueden mover de un proyecto a otro: sus recursos y su histórico se van con ellas y el movimiento queda registrado.

## Proveedores y tipos de recurso

Cada recurso se clasifica en un tipo normalizado, independiente del proveedor, para que una búsqueda como «clusters de Kubernetes 1.35» encuentre a la vez EKS y GKE.

| Tipo normalizado | AWS | GCP |
|---|---|---|
| Máquina virtual | EC2 | Compute Engine |
| Cluster de Kubernetes | EKS | GKE |
| Base de datos gestionada | RDS (instancias y clusters) | Cloud SQL |
| Balanceador de carga | ALB, NLB | Cloud Load Balancing |
| CDN | CloudFront | Cloud CDN |
| Red virtual | VPC | VPC |
| Subred | Subred | Subred |
| Rutas | Tabla de rutas | Rutas de VPC |
| Almacenamiento de objetos | S3 | Cloud Storage |
| Función serverless | Lambda | Cloud Run functions y Cloud Functions de 1.ª generación |
| Contenedor serverless | | Cloud Run (servicios) |
| Certificado | ACM | Certificate Manager y certificados SSL de Compute Engine |
| Clave de cifrado | KMS | Cloud KMS |

De cada recurso se guardan, cuando aplican, sus IPs públicas y privadas, sus FQDN, la versión del motor o la plataforma (Kubernetes, MySQL, PostgreSQL, runtime de Lambda…) y sus tags o labels.

## Acceso de solo lectura

Cloudminati no guarda credenciales de cada cuenta de cliente. Usa una **identidad hub** de la consultora y, en cada cuenta, un rol de solo lectura que esa identidad puede asumir.

- **AWS**: en cada cuenta se crea el rol `CloudminatiReadOnly` (el nombre es configurable) con una política a medida, que no incluye lectura de datos como los objetos de S3. Su política de confianza solo admite a la identidad hub y exige un ExternalId propio de tu instancia. La identidad hub puede ser la del entorno (por ejemplo, el rol de la máquina o del pod cuando la instancia corre en AWS) o un usuario IAM cuya única política es `sts:AssumeRole` sobre ese rol.
- **GCP**: un rol personalizado con los permisos de lectura necesarios se concede a la identidad hub en la organización o en carpetas, y los proyectos lo heredan. La identidad puede ser la del entorno, una clave de service account o Workload Identity Federation.

Las credenciales que guarda la instancia se cifran en la base de datos con una clave maestra (KEK) que vive fuera de ella, y no se vuelven a mostrar después de darlas de alta. Los pasos están en [Conectar AWS](../conectar-aws/) y [Conectar GCP](../conectar-gcp/).

## Alta de cuentas y descubrimiento

Puedes vincular cuentas a mano o descubrirlas desde una **AWS Organization**: con el rol desplegado en la cuenta de gestión (o en una administradora delegada), Cloudminati lista las cuentas de la organización cada 6 horas. Las nuevas aparecen en «Cuentas por asignar» y no se sincronizan ni salen en las búsquedas hasta que alguien las asigna a un proyecto, de una en una o en bloque. Las que dejan la organización se marcan como tales sin borrar sus datos.

Para desplegar el rol en todas las cuentas de una organización, incluidas las que se creen después, hay un StackSet de CloudFormation. También hay módulos de Terraform para AWS y GCP.

## Sincronización y frescura

Cada cuenta se sincroniza de forma automática, por defecto cada 50 minutos, para que los datos nunca tengan más de una hora en condiciones normales. Las sincronizaciones se reparten a lo largo del intervalo en lugar de lanzarse todas a la vez. Además, cualquier usuario puede pulsar «Sincronizar ahora» en una cuenta, y esa sincronización pasa por delante de las programadas.

Una sincronización solo escribe lo que ha cambiado. Si una parte falla (una región sin permisos, por ejemplo), la sincronización termina como parcial, la interfaz indica qué falló y no se da nada por eliminado en esa parte. Si se pierde el acceso a una cuenta, se marca como «sin acceso» y se conservan sus datos con la fecha de la última sincronización.

## Búsqueda

Una sola caja de búsqueda entiende IPs, rangos CIDR, FQDN (también con comodín), nombres e identificadores, versiones de servicios gestionados («postgresql < 15»), software instalado («php 7.4») y filtros como `type:`, `tag:` o `attr:`. Cada resultado muestra su cliente, proyecto, cuenta, proveedor y región. Por defecto solo busca entre los recursos activos, y puedes incluir los eliminados. Se explica en [Cómo buscar](../busqueda/).

## Histórico de cambios con autor

Cloudminati detecta los cambios comparando cada sincronización con la anterior y busca quién los hizo en CloudTrail o en Cloud Audit Logs. Registra altas, bajas, cambios de nombre, tags, estado, tamaño, versión y red. También reconstruye recursos que se crearon y se borraron entre dos sincronizaciones. Lo explica [Histórico de cambios](../historial/).

## Agente opcional

Sin agente, Cloudminati inventaría todo lo que expone la API del proveedor. Para saber qué hay dentro (paquetes del sistema operativo, runtimes como PHP, Java, Node.js, Go o Python, y sus librerías) hay un agente opcional:

- En máquinas con Docker, un contenedor que lee en solo lectura el sistema del host y sus contenedores en ejecución.
- En clusters de Kubernetes, un chart de Helm que informa de los workloads y de las imágenes que ejecutan.

El agente siempre inicia la conexión: la instancia nunca se conecta a él. Puede enviar su informe por HTTPS o dejarlo en un bucket de la propia cuenta del cliente, que Cloudminati lee en cada sincronización. Las Lambda desplegadas como imagen y Cloud Run se inventarían sin agente, escaneando su imagen en el registry. Ver [Agente](../agente/).

## Usuarios, roles y SSO

Hay dos roles:

| Rol | Qué puede hacer |
|---|---|
| Usuario | Consultar el inventario, buscar, ver el histórico, lanzar sincronizaciones, asignar valores de atributos, editar notas, asignar cuentas pendientes a proyectos y mover cuentas entre proyectos. |
| Administrador | Todo lo anterior, y además gestionar usuarios, conexiones cloud, clientes, proyectos y cuentas, definir atributos, configurar la retención y gestionar agentes. |

Los usuarios pueden entrar con usuario y contraseña o con SSO mediante OIDC. Con OIDC, el rol se asigna en cada inicio de sesión según los grupos que envía el proveedor de identidad.

## Atributos y notas

Los datos del proveedor no lo cuentan todo. Un administrador puede definir **atributos** propios (sí/no, texto, número, fecha, lista de una opción o de varias) e indicar en qué niveles aplican: cliente, proyecto, cuenta o recurso. Los valores no se heredan entre niveles. Los atributos se pueden usar en la búsqueda con `attr:`.

Cada cliente, proyecto, cuenta y recurso admite además varias **notas** en Markdown, con su autor y fecha, y enlaces a documentación.

## Retención

Los recursos eliminados y los eventos de cambio no se borran solos de inmediato: una política de retención los limpia a diario. Por defecto se conservan 90 días los recursos eliminados y 365 días los eventos de cambio. Un administrador puede cambiar esos plazos, lanzar una limpieza manual o borrar definitivamente un recurso eliminado.

## Arquitectura

La instancia es un único binario, `cloudminati`, que se ejecuta con uno o varios roles:

| Rol | Qué hace | Puerto por defecto |
|---|---|---|
| `web` | Sirve la interfaz web y la API REST de usuarios. | 8080 |
| `ingest` | Recibe los informes de los agentes, en un endpoint separado del de la interfaz. | 8081 |
| `worker` | Ejecuta los trabajos de la cola: sincronizaciones, descubrimiento, lectura de auditoría, escaneo de imágenes y retención. | |

Ningún rol guarda estado: todo vive en **PostgreSQL** (16 o superior, con la extensión `pg_trgm`), incluida la cola de trabajos. No hace falta Redis ni ningún servicio propietario de una nube. La planificación de los trabajos periódicos corre dentro de los workers, y solo uno de ellos la ejecuta a la vez gracias a un bloqueo en la base de datos. Las métricas en formato Prometheus se sirven en el puerto 9464.

Dónde corre cada cosa:

- **Docker Compose**: un contenedor con los tres roles, un contenedor de un solo uso que aplica las migraciones y PostgreSQL en contenedor o una base de datos externa. Ver [Instalar con Docker Compose](../instalar-compose/).
- **Kubernetes**: un Deployment por rol, cada uno escalable por separado, con las migraciones en un contenedor de inicio. Ver [Instalar en Kubernetes](../instalar-kubernetes/).
- **Base de datos**: en contenedor o gestionada (RDS, Cloud SQL u otra).
- **Agentes**: en las máquinas y clusters de los clientes, hablando solo con el endpoint de agentes.

Además de la base de datos, hay que guardar aparte la KEK: sin ella, una copia de la base de datos no permite recuperar las credenciales cloud. Lo explica [Copias y restauración](../copias/).
