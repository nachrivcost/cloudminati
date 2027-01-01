---
title: Preguntas frecuentes
description: Respuestas breves sobre qué hace Cloudminati, seguridad, datos, despliegue, licencia y límites.
section: help
order: 1
alt: faq
---

¿Buscas un mensaje de error? Está en [Problemas y errores comunes](../problemas/).

## Sobre el producto

### ¿Qué es Cloudminati en una frase?

Un inventario de los recursos cloud de todos tus clientes, en AWS y Google Cloud, con una búsqueda que dice de quién es cada cosa y un histórico que dice quién la cambió.

### ¿Para quién está pensado?

Para equipos que gestionan muchas cuentas de muchos clientes: consultoras, proveedores de servicios gestionados y equipos de plataforma. Lo usan los técnicos, no los clientes finales.

### ¿Sustituye a la monitorización?

No. No recoge métricas ni envía alertas. Se usa cuando una alerta ya ha llegado y hay que saber de qué cliente es esa IP, qué hay en esa máquina o qué cambió.

### ¿Qué nubes y recursos admite?

AWS y Google Cloud. La lista de tipos está en [Qué es Cloudminati](../introduccion/#proveedores-y-tipos-de-recurso). Se pueden [añadir proveedores](../proveedores/) escribiendo código en Go.

### ¿Los datos están en tiempo real?

No. Cada cuenta se lee, por defecto, cada 50 minutos. Cada ficha indica la fecha de su última sincronización, y con **Sincronizar ahora** se adelanta.

## Seguridad y datos

### ¿Puede modificar algo en las cuentas de mis clientes?

No. El rol que usa solo tiene permisos de lectura, y puedes revisarlos uno a uno en la plantilla antes de desplegarla: [AWS](../conectar-aws/#el-rol-de-solo-lectura), [GCP](../conectar-gcp/#el-rol-personalizado).

### ¿Dónde se guardan los datos?

En tu base de datos PostgreSQL, en tu infraestructura. No hay ningún servicio central de Cloudminati que los reciba.

### ¿Lee el contenido de los buckets o de las bases de datos?

No. Guarda qué existe y cómo está configurado: nombre, región, versión, IPs y tags. En los balanceadores, por ejemplo, también su configuración TLS. La única excepción es el buzón de agentes, un bucket dedicado y opcional.

### ¿Guarda credenciales de cada cliente?

No. Usa una sola identidad, la identidad hub, que asume el rol de cada cuenta de AWS o hereda el permiso en Google Cloud. Si esa identidad necesita una clave, se guarda cifrada.

### ¿Se puede limitar a un usuario a ciertos clientes?

No. Todos los usuarios ven todos los clientes. Hay dos roles, Usuario y Administrador, que se diferencian en lo que pueden cambiar.

### ¿El agente es obligatorio? ¿Abre algún puerto?

Es opcional, y solo hace falta para ver el software dentro de máquinas y clusters. No abre puertos: siempre inicia él la conexión.

### ¿Qué pasa si pierdo la clave de cifrado?

El inventario sigue en la base de datos, pero las credenciales guardadas no se recuperan y la instancia no arranca con ellas. Guarda siempre una [copia de la clave](../clave-cifrado/) fuera de la máquina.

## Despliegue

### ¿Docker Compose o Kubernetes?

Compose, si te basta una máquina: es más sencillo y se ha medido con hasta 1.000 cuentas en 2 vCPU y 4 GB. Kubernetes, si necesitas varias réplicas o actualizar sin parada. La base de datos tiene el mismo formato en los dos.

### ¿Puede correr en una nube y leer otra?

Sí. La instancia puede estar en AWS, en Google Cloud o en tu propio centro de datos. Solo necesita salida HTTPS a las API que lee. Desde AWS se accede a Google Cloud [sin claves](../conectar-gcp/#crear-la-identidad-hub), con Workload Identity Federation.

### ¿Hay que exponerla a internet?

La interfaz, no: puede quedarse en tu VPN. El endpoint de agentes tiene que ser accesible desde las máquinas que informan. Si no puede serlo, usa el [transporte por bucket](../agente/).

### ¿Puedo usar mi PostgreSQL o uno gestionado?

Sí, PostgreSQL 16 o superior con la extensión `pg_trgm`. Se ha probado con RDS y con Cloud SQL.

### ¿Cómo doy de alta muchas cuentas a la vez?

En AWS, con el StackSet el rol llega a toda la organización, y con el descubrimiento aparecen solas en **Cuentas por asignar**. En Google Cloud, el rol se concede una vez en la organización o en una carpeta, y cada proyecto se registra a mano o por la [API](../api/).

### ¿Cómo sé que hay una versión nueva?

En la página de [releases de GitHub](https://github.com/nachrivcost/cloudminati/releases). Cloudminati no se actualiza solo ni avisa. El procedimiento está en [Actualizar](../actualizar/).

## Uso

### ¿Por qué no aparece un recurso que acabo de crear?

Porque la cuenta aún no se ha sincronizado desde entonces. Pulsa **Sincronizar ahora** en su ficha.

### ¿Puedo saber de quién era una IP hace un mes?

Sí, si la cuenta ya se inventariaba entonces y no ha pasado el plazo de retención. Busca la IP con `deleted:true`: cada resultado muestra el periodo en que la tuvo.

### ¿Por qué algunos cambios no tienen autor?

El autor sale de CloudTrail o de Cloud Audit Logs, y no todo queda registrado ahí. La ficha indica el motivo en cada caso, y [Histórico de cambios](../historial/#cuándo-el-autor-es-desconocido) los explica.

### ¿Se pueden exportar los datos?

Con la [API](../api/), en JSON. La criptografía se descarga también como CBOM en CycloneDX desde cualquier resumen.

## Licencia

### ¿Es software libre?

Es código disponible, bajo la Business Source License 1.1. Puedes leerlo, modificarlo y usarlo en producción. Cada versión pasa a licencia Apache 2.0 a los cuatro años de publicarse.

### ¿Puedo usarlo para dar servicio a mis clientes?

Sí, también si cobras por ese servicio: gestionar sus cuentas, instalarlo para ellos u operarlo. Lo que no se permite es ofrecer Cloudminati a terceros como producto o servicio. Este resumen no sustituye al texto de la licencia.
