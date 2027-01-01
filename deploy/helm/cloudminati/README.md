# Chart de la instancia de Cloudminati

Despliega la instancia en Kubernetes: un Deployment por rol (`web`, `ingest`, `worker`), PostgreSQL incluido o externo y los dos endpoints, el de la UI y el de los agentes, cada uno con su Service y su Ingress. El agente de cluster tiene su propio chart (`../cloudminati-agent`, guía en `docs/agente.md`).

## Requisitos

- Kubernetes 1.27 o superior.
- Una KEK (`cloudminati keys generate`). Guárdala fuera del cluster y aparte de las copias de la BD: sin ella no se pueden leer las credenciales de nube. Copia, restauración y rotación: [docs/operacion.md](../../../docs/operacion.md).
- Para producción, PostgreSQL 16 o superior gestionado (RDS, Cloud SQL) o con un operador, con `pg_trgm` disponible.

## Instalación mínima (BD incluida)

```bash
kubectl create namespace cloudminati
kubectl -n cloudminati create secret generic cloudminati-kek --from-literal=kek="$(docker run --rm ghcr.io/nachrivcost/cloudminati:<versión> keys generate)"
helm install cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <versión> -n cloudminati --set kek.existingSecret=cloudminati-kek
```

Cada pod `web` escribe en su log un token de un solo uso para crear el primer administrador (válido 24 h; vale el de cualquier réplica). Para crearlo sin token: `bootstrapAdmin.email` y un Secret con la contraseña en `bootstrapAdmin.existingSecret`.

## Exponer los endpoints

Cada endpoint se expone por separado con `web.*` e `ingest.*`:

| Combinación | UI (`web`) | Agentes (`ingest`) |
|---|---|---|
| Todo público | `ingress.enabled: true` | `ingress.enabled: true` |
| UI pública, agentes privados | `ingress.enabled: true` | Service `ClusterIP` (agentes del mismo cluster) o `LoadBalancer` interno |
| UI privada, agentes públicos | `ClusterIP` o `LoadBalancer` interno | `ingress.enabled: true` o `LoadBalancer` externo |
| Todo privado | `ClusterIP` o `LoadBalancer` interno | `ClusterIP` o `LoadBalancer` interno |

- Un balanceador interno o externo se elige con `service.annotations` del proveedor, y se limita con `service.loadBalancerSourceRanges`. Con el AWS Load Balancer Controller (`service.beta.kubernetes.io/aws-load-balancer-type: external`), el NLB es interno por defecto y se hace público con `service.beta.kubernetes.io/aws-load-balancer-scheme: internet-facing` ([documentación de EKS](https://docs.aws.amazon.com/eks/latest/userguide/network-load-balancing.html)).
- Los agentes solo envían por HTTPS. Sin Ingress con TLS delante, pon el certificado en los propios pods con `tls.existingSecret` (un Secret `kubernetes.io/tls`). El puerto del Service pasa a llamarse `https`.
- El Ingress de agentes solo enruta `/agent/v1/`.
- Con Ingress, pon en `config.trustedProxies` el rango de los pods del controlador (o el CIDR de pods del cluster): sin él, el límite de intentos de login cuenta a todos los clientes como la dirección del controlador y no se envía HSTS.

## Base de datos externa

```yaml
postgresql:
  bundled: false
externalDatabase:
  url: postgres://cloudminati@db.example.internal:5432/cloudminati?sslmode=verify-full
  existingSecret: cloudminati-db   # contraseña en la clave "password"
```

La contraseña nunca va en la URL.

## Migraciones y actualizaciones

Cada pod ejecuta `cloudminati migrate` en un contenedor de inicio antes de arrancar. Las ejecuciones se serializan con un *advisory lock*. Si una migración falla, los pods nuevos se quedan en `Init` y los anteriores siguen sirviendo: el esquema de una versión funciona con el código de la anterior (expand/contract, `docs/migraciones.md`).

Para actualizar:

1. Haz una copia de la BD (apartado 2 de [docs/operacion.md](../../../docs/operacion.md)) y comprueba que tienes la KEK (`kek.existingSecret`): sin ella la copia no sirve.
2. `helm upgrade cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <versión> -n cloudminati -f values.yaml`, con el mismo `values.yaml` de la instalación.
3. Comprueba que los pods nuevos pasan de `Init` a `Running`.

Se prueba en CI la actualización desde las dos versiones anteriores; desde una más antigua, actualiza versión a versión. La versión anterior no arranca con el esquema nuevo: para volver atrás no basta `helm rollback`, hay que restaurar la copia de la BD (apartado 3 de la misma guía).

## Seguridad

- Todos los pods cumplen Pod Security `restricted`: no root, rootfs de solo lectura, sin capacidades y sin token de la API de Kubernetes.
- `networkPolicy.enabled` limita la entrada a cada endpoint (`web.networkPolicyFrom`, `ingest.networkPolicyFrom`) y a las métricas (`networkPolicy.metricsFrom`). La BD incluida solo admite conexiones de los pods de la instancia. La salida no se limita, porque las APIs de AWS y GCP no tienen rangos fijos.
- La identidad de nube del hub va en `serviceAccount.annotations` (IRSA o Workload Identity de GKE; EKS Pod Identity no necesita anotación). Los pods `ingest`, que dan a internet, usan otra cuenta (`<nombre>-ingest`) sin esa identidad; con `serviceAccount.create: false` comparten la que indiques.
- `env` y `envFrom` llegan a todos los pods, también a `ingest`: no pongas ahí credenciales de nube.

Todos los valores, con su explicación, están en `values.yaml`.
