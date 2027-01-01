---
title: Instalar en Kubernetes
description: Instala Cloudminati en Kubernetes con el chart de Helm, con un Deployment por rol y PostgreSQL incluido o externo.
section: install
order: 2
alt: install-kubernetes
---

El chart de Helm despliega la instancia de Cloudminati en un cluster de Kubernetes. Separa los tres roles del servidor en Deployments distintos para que cada uno escale por su cuenta, y expone la UI y el endpoint de agentes por separado. Si te basta con una máquina, [Instalar con Docker Compose](../instalar-compose/) es más sencillo.

Este chart es el de la instancia. El agente de cluster, que inventaría las cargas de trabajo de un cluster, tiene su propio chart: ver [El agente](../agente/).

## Requisitos

- Kubernetes 1.27 o superior y Helm 3.8 o superior (para charts OCI).
- Una KEK, la clave que cifra las credenciales de nube guardadas en la base de datos. Se genera con `cloudminati keys generate` (abajo).
- Para producción, PostgreSQL 16 o superior gestionado (RDS, Cloud SQL) o con un operador, con la extensión `pg_trgm` disponible. El PostgreSQL incluido en el chart es un solo pod, pensado para instalaciones pequeñas.

## Qué despliega

| Componente | Qué hace | Réplicas por defecto | Puerto |
|---|---|---|---|
| `web` | UI y API | 2 | 8080 |
| `ingest` | Endpoint de agentes (solo `/agent/v1/`) | 2 | 8081 |
| `worker` | Sincronizaciones, auditoría, escaneo de imágenes y tareas periódicas | 1 | Solo métricas |
| `postgresql` | Base de datos incluida (opcional) | 1 | 5432 |

Cada pod expone métricas de Prometheus en el puerto 9464 (`/metrics`). Los pods `ingest`, que reciben conexiones de los agentes, no montan la KEK: nunca descifran credenciales.

Las actualizaciones son continuas: se levanta un pod nuevo antes de quitar uno viejo (`maxSurge: 1`, `maxUnavailable: 0`).

### Verificar la firma

Las imágenes y los charts se firman con [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) (v3) sin una clave del proyecto: la firma demuestra que los construyó GitHub Actions en este repositorio a partir del tag de esa versión, y queda anotada en el registro público de Sigstore. Compruébalo antes de instalar o actualizar:

```sh
cosign verify ghcr.io/nachrivcost/cloudminati:<versión> \
  --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<versión> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
cosign verify ghcr.io/nachrivcost/charts/cloudminati:<versión> \
  --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<versión> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Si falla, no lo instales.

## Instalación mínima

Crea el namespace y el Secret de la KEK, e instala el chart con la base de datos incluida:

```sh
kubectl create namespace cloudminati
kubectl -n cloudminati create secret generic cloudminati-kek --from-literal=kek="$(docker run --rm ghcr.io/nachrivcost/cloudminati:<versión> keys generate)"
helm install cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <versión> -n cloudminati --set kek.existingSecret=cloudminati-kek
```

**Guarda una copia de la KEK fuera del cluster y separada de las copias de la base de datos.** Sin ella no se pueden leer las credenciales de nube, y una copia de la base de datos no sirve. Ver [La clave de cifrado](../clave-cifrado/).

### Primer administrador

Mientras no exista ningún usuario, cada pod `web` escribe en su log un token de un solo uso para crear el primer administrador. Vale el de cualquier réplica durante 24 horas:

```sh
kubectl -n cloudminati logs -l app.kubernetes.io/instance=cloudminati,app.kubernetes.io/component=web -c web | grep setup_token
```

Si prefieres crearlo sin token, pon su correo en `bootstrapAdmin.email` y un Secret con la contraseña (clave `password`) en `bootstrapAdmin.existingSecret`.

## La KEK

El chart exige una KEK: sin ella, la instalación falla. Hay dos formas de dársela:

- `kek.existingSecret`: el nombre de un Secret que ya existe, con la clave en `kek`. Es la opción recomendada, porque permite rotar la KEK sin parada (ver [La clave de cifrado](../clave-cifrado/#rotación)).
- `kek.value`: la clave en los valores. El chart crea el Secret y lo marca para que Helm no lo borre al desinstalar, porque perder la clave es perder todas las credenciales guardadas.

## Exponer los endpoints

La UI y el endpoint de agentes se exponen por separado con `web.*` e `ingest.*`, así que puedes combinar uno público y otro privado:

| Combinación | UI (`web`) | Agentes (`ingest`) |
|---|---|---|
| Todo público | `ingress.enabled: true` | `ingress.enabled: true` |
| UI pública, agentes privados | `ingress.enabled: true` | Service `ClusterIP` (agentes del mismo cluster) o `LoadBalancer` interno |
| UI privada, agentes públicos | `ClusterIP` o `LoadBalancer` interno | `ingress.enabled: true` o `LoadBalancer` externo |
| Todo privado | `ClusterIP` o `LoadBalancer` interno | `ClusterIP` o `LoadBalancer` interno |

Un ejemplo con los dos endpoints detrás de un Ingress con TLS:

```yaml
web:
  ingress:
    enabled: true
    className: nginx
    hosts: [cloudminati.example.com]
    tls:
      - secretName: cloudminati-web-tls
        hosts: [cloudminati.example.com]
ingest:
  ingress:
    enabled: true
    className: nginx
    hosts: [agentes.example.com]
    tls:
      - secretName: cloudminati-agentes-tls
        hosts: [agentes.example.com]
config:
  trustedProxies: [10.42.0.0/16] # los pods del controlador de Ingress
```

Lo que conviene saber:

- El Ingress de agentes solo enruta `/agent/v1/`.
- Con Ingress, pon en `config.trustedProxies` el rango de los pods del controlador de Ingress (o el CIDR de pods del cluster). Sin él, el límite de intentos de inicio de sesión cuenta a todos los clientes como la dirección del controlador, y no se envía la cabecera HSTS. Pon el rango más estrecho posible: quien se conecte desde dentro de él puede declarar la dirección de cliente que quiera.
- Un balanceador interno o externo se elige con las anotaciones del proveedor en `service.annotations` (con `service.type: LoadBalancer`), y su origen se limita con `service.loadBalancerSourceRanges`. Con el AWS Load Balancer Controller (`service.beta.kubernetes.io/aws-load-balancer-type: external`), el NLB es interno por defecto y se hace público con `service.beta.kubernetes.io/aws-load-balancer-scheme: internet-facing` ([documentación de EKS](https://docs.aws.amazon.com/eks/latest/userguide/network-load-balancing.html)).

### TLS en los pods

Los agentes solo envían por HTTPS. Si no hay un Ingress con TLS delante (por ejemplo, con un `LoadBalancer` que reenvía TCP), pon el certificado en los propios pods: crea un Secret de tipo `kubernetes.io/tls` y nómbralo en `tls.existingSecret`. Los pods `web` e `ingest` sirven entonces HTTPS, y el puerto del Service pasa a llamarse `https`.

```sh
kubectl -n cloudminati create secret tls cloudminati-tls --cert=cert.pem --key=key.pem
```

## Base de datos externa

Desactiva el PostgreSQL incluido y pon la URL sin contraseña. La contraseña va en un Secret (clave `password` por defecto, configurable con `externalDatabase.existingSecretKey`) o en `externalDatabase.password`:

```yaml
postgresql:
  bundled: false
externalDatabase:
  url: postgres://cloudminati@db.example.internal:5432/cloudminati?sslmode=verify-full
  existingSecret: cloudminati-db
```

El chart rechaza una URL con la contraseña dentro. El usuario necesita el privilegio `CREATE` sobre la base de datos: las migraciones crean las extensiones que faltan.

### PostgreSQL incluido

Con `postgresql.bundled: true` (por defecto), el chart crea un StatefulSet de un pod con la imagen oficial de PostgreSQL 17 y un volumen de 20 GiB (`postgresql.persistence.size`). La contraseña se genera en la instalación y se conserva en las actualizaciones. El volumen y el Secret de la contraseña se conservan al desinstalar: el directorio de datos guarda la primera contraseña, y una nueva dejaría la instancia sin acceso.

## Identidad de nube del hub

Cloudminati lee las cuentas de los clientes asumiendo roles desde una identidad propia, el hub. En Kubernetes puede ser la del propio pod: pon la anotación en `serviceAccount.annotations` (`eks.amazonaws.com/role-arn` con IRSA, `iam.gke.io/gcp-service-account` con Workload Identity de GKE). EKS Pod Identity no necesita anotación. Detalle en [Conectar AWS](../conectar-aws/) y [Conectar GCP](../conectar-gcp/).

Para salir por un proxy o fijar la región de AWS, añade variables de entorno a todos los pods con `env` (por ejemplo, `HTTPS_PROXY` o `AWS_REGION`). También llegan a los pods `ingest`, que atienden a los agentes: no pongas ahí credenciales de nube.

## Seguridad

- Todos los pods cumplen el perfil `restricted` de Pod Security: sin root, sistema de ficheros raíz de solo lectura, sin capacidades y sin token de la API de Kubernetes.
- `networkPolicy.enabled: true` crea NetworkPolicies que limitan la entrada a cada endpoint (`web.networkPolicyFrom`, `ingest.networkPolicyFrom`; vacío admite cualquier origen) y a las métricas (`networkPolicy.metricsFrom`; vacío no admite ninguno). La base de datos incluida solo admite conexiones de los pods de la instancia. La salida no se limita, porque las APIs de AWS y GCP no tienen rangos de direcciones fijos.
- El escáner solo descarga imágenes de registries en redes internas si están en `config.scannerAllowedNetworks` (prefijos CIDR); el resto de redes internas se rechaza. Solo usa registries con HTTPS, salvo con `config.scannerAllowHTTP: true`, que envía también las credenciales sin cifrar.

## Disponibilidad y escalado

- **PodDisruptionBudget:** activado para `web` e `ingest` (`pdb.maxUnavailable: 1`), para que un drenado de nodos no los deje sin réplicas. Para `worker` está desactivado por defecto.
- **HorizontalPodAutoscaler:** solo para `worker`, con `worker.autoscaling.enabled: true`. Escala entre `minReplicas` (1) y `maxReplicas` (4) con un objetivo de CPU del 70 %. Necesita que el cluster tenga el servidor de métricas.
- **Escaneo de imágenes:** cada pod `worker` tiene un volumen temporal de 12 GiB (`worker.scratchSize`) para las capas de las imágenes. Mantenlo por encima del límite del escáner, 10 GiB por defecto.
- **Ajustes del worker:** `config.workerConcurrency` (trabajos a la vez por proceso, 64 por defecto) y `config.syncInterval` (intervalo entre syncs de una cuenta, 50 minutos por defecto).

Cuándo escalar cada rol y qué métricas mirar: [Escalado y rendimiento](../escalado/).

## Migraciones y actualizaciones

Cada pod ejecuta `cloudminati migrate` en un contenedor de inicio antes de arrancar. Las ejecuciones de varios pods a la vez se serializan con un bloqueo en la base de datos. Si una migración falla, los pods nuevos se quedan en `Init` y los anteriores siguen sirviendo: el esquema de cada versión funciona con el código de la anterior.

Para actualizar:

1. Haz una copia de la base de datos y comprueba que tienes la KEK: sin ella la copia no sirve.
2. Actualiza con el mismo fichero de valores de la instalación:

   ```sh
   helm upgrade cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <versión> -n cloudminati -f values.yaml
   ```

3. Comprueba que los pods nuevos pasan de `Init` a `Running`.

La actualización se prueba desde las dos versiones anteriores; si vienes de una más antigua, actualiza versión a versión. La versión anterior no arranca con el esquema nuevo, así que para volver atrás no basta con `helm rollback`: hay que restaurar la copia de la base de datos. El procedimiento completo, con el rol de las cuentas y los agentes, está en [Actualizar](../actualizar/).

Todos los valores del chart, con su explicación, están en su `values.yaml`:

```sh
helm show values oci://ghcr.io/nachrivcost/charts/cloudminati --version <versión>
```
