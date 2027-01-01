---
title: Conectar proyectos de GCP
description: Cómo lee Cloudminati tus proyectos de Google Cloud con un rol personalizado de solo lectura concedido en la organización o en carpetas.
section: connect
order: 2
alt: connect-gcp
---

## Cómo funciona

En GCP no hace falta tocar cada proyecto. Cloudminati usa una única **identidad hub** (una service account o una identidad federada) y le concedes un **rol personalizado de solo lectura** en la organización o en las carpetas de tus clientes. Los proyectos heredan el permiso, también los que se creen después.

El alta tiene tres piezas:

1. Una **conexión** en Cloudminati, que define la identidad hub.
2. El **rol personalizado** y su concesión, con el módulo de Terraform.
3. Cada **proyecto** registrado en Cloudminati y asignado a un cliente y un proyecto de Cloudminati.

## Modos de conexión

Crea la conexión en **Conexiones → Nueva conexión GCP**:

| Modo | Credencial | Cuándo usarlo |
|---|---|---|
| Identidad del entorno | Ninguna guardada. Usa las credenciales por defecto de Google: la service account de la VM, Workload Identity en GKE o el fichero de `GOOGLE_APPLICATION_CREDENTIALS` del contenedor. | Instancias que corren en GCP. |
| Clave de service account | El JSON de la clave, cifrado en la base de datos y que nunca se vuelve a mostrar. | Instancias fuera de GCP sin federación. |
| Workload Identity Federation | El fichero de configuración de credenciales (`external_account`), cifrado. | Instancias en AWS u otro entorno con identidad propia, sin claves de larga duración. |

Cloudminati valida la credencial antes de guardarla:

- **Clave de service account:** solo el tipo `service_account`, con `client_email` y `private_key`. Si trae `token_uri`, debe ser `https://oauth2.googleapis.com/token`.
- **Workload Identity Federation:** el tipo `external_account`, una audiencia de un pool de Workload Identity, `token_url` igual a `https://sts.googleapis.com/v1/token` y, si suplanta una service account, la URL estándar de `iamcredentials.googleapis.com`. El origen del token puede ser un fichero, una URL o el servicio de metadatos de AWS. Los orígenes ejecutables se rechazan.

El botón **Identidad hub** de la conexión obtiene un token y muestra con qué identidad se ha autenticado: el correo de la service account (también la suplantada por la federación) o el principal federado. Esa es la identidad a la que concedes el rol. Las conexiones con credencial guardada admiten **Sustituir credencial** para rotarla.

## Crear la identidad hub

Sáltate este paso si la instancia ya corre en Google Cloud con una service account propia: usa el modo **Identidad del entorno** con ella.

Crea una service account en un proyecto de tu consultora y activa las API que [pagan su cuota](#proyecto-de-cuota) ahí:

```sh
gcloud iam service-accounts create cloudminati-hub --project <proyecto-hub> --display-name "Cloudminati hub"
gcloud services enable logging.googleapis.com sqladmin.googleapis.com --project <proyecto-hub>
```

No le des ningún rol todavía. Después elige cómo se autentica la instancia con ella.

### Desde AWS, sin claves

Con Workload Identity Federation, Google Cloud acepta la identidad de AWS de la instancia y no hay ninguna clave que guardar ni rotar.

1. Activa las API necesarias y crea el pool y el proveedor. La condición limita quién puede usarlo a un solo rol de tu cuenta de AWS:

   ```sh
   gcloud services enable iam.googleapis.com cloudresourcemanager.googleapis.com iamcredentials.googleapis.com sts.googleapis.com --project <proyecto-hub>
   gcloud iam workload-identity-pools create cloudminati --location=global --project <proyecto-hub>
   gcloud iam workload-identity-pools providers create-aws aws --location=global --workload-identity-pool=cloudminati --project <proyecto-hub> --account-id=<id-de-cuenta-aws> --attribute-condition="assertion.arn.startsWith('arn:aws:sts::<id-de-cuenta-aws>:assumed-role/<rol-de-la-instancia>/')"
   ```

2. Permite que ese rol actúe como la service account:

   ```sh
   gcloud iam service-accounts add-iam-policy-binding cloudminati-hub@<proyecto-hub>.iam.gserviceaccount.com --project <proyecto-hub> --role=roles/iam.workloadIdentityUser --member="principalSet://iam.googleapis.com/projects/<número-de-proyecto>/locations/global/workloadIdentityPools/cloudminati/attribute.aws_role/arn:aws:sts::<id-de-cuenta-aws>:assumed-role/<rol-de-la-instancia>"
   ```

3. Genera el fichero de configuración. No contiene ningún secreto:

   ```sh
   gcloud iam workload-identity-pools create-cred-config projects/<número-de-proyecto>/locations/global/workloadIdentityPools/cloudminati/providers/aws --service-account=cloudminati-hub@<proyecto-hub>.iam.gserviceaccount.com --aws --enable-imdsv2 --output-file=cloudminati-wif.json
   ```

4. En **Conexiones → Nueva conexión GCP**, elige **Workload Identity Federation** y pega el contenido del fichero.

Los pasos siguen la [guía de Google para AWS](https://docs.cloud.google.com/iam/docs/workload-identity-federation-with-other-clouds).

### Desde fuera de AWS y Google Cloud, con una clave

```sh
gcloud iam service-accounts keys create cloudminati-hub.json --iam-account=cloudminati-hub@<proyecto-hub>.iam.gserviceaccount.com
```

En **Conexiones → Nueva conexión GCP**, elige **Clave de service account**, pega el JSON y borra el fichero. La clave no caduca, así que rótala de vez en cuando con **Sustituir credencial**. Muchas organizaciones impiden crear claves: las creadas desde mayo de 2024 traen activada la restricción `iam.disableServiceAccountKeyCreation` ([documentación](https://docs.cloud.google.com/iam/docs/keys-create-delete)).

### Comprobar la identidad

Pulsa **Identidad hub** en la conexión. Tiene que mostrar `cloudminati-hub@<proyecto-hub>.iam.gserviceaccount.com`. Ese es el `member` al que concedes el rol en el paso siguiente.

## El rol personalizado

El módulo `deploy/onboarding/terraform/gcp-role` crea en la organización el rol `cloudminatiReadOnly` («Cloudminati read-only») con estos permisos, solo de lectura:

- **Proyectos y carpetas:** `resourcemanager.projects.get`, `resourcemanager.folders.get`, `resourcemanager.folders.list`.
- **Compute, red y balanceadores:** `compute.projects.get`, `compute.instances.list`, `compute.networks.list`, `compute.subnetworks.list`, `compute.routes.list`, `compute.forwardingRules.list`, `compute.globalForwardingRules.list`, `compute.targetHttpProxies.list`, `compute.targetHttpsProxies.list`, `compute.targetTcpProxies.list`, `compute.targetSslProxies.list`, `compute.urlMaps.list`, `compute.backendServices.list`, `compute.backendBuckets.list`, `compute.targetPools.list`, `compute.sslCertificates.list`, `compute.sslPolicies.list`, `compute.regionSslPolicies.list`.
- **Certificados TLS:** `certificatemanager.certs.list`, `certificatemanager.locations.list`.
- **Claves de Cloud KMS (solo metadatos):** `cloudkms.locations.list`, `cloudkms.keyRings.list`, `cloudkms.cryptoKeys.list`.
- **Servicios gestionados:** `container.clusters.list`, `cloudsql.instances.list`, `storage.buckets.list`, `run.services.list`, `run.revisions.get`, `cloudfunctions.functions.list`.
- **Auditoría:** `logging.logEntries.list`, para leer los logs de Admin Activity y saber quién hizo cada cambio (ver [histórico](../historial/)). Cloudminati solo pide esos, pero el permiso alcanza también los demás logs del proyecto, incluidos los de las aplicaciones, salvo los de Data Access. Protege la identidad hub en consecuencia.
- **Imágenes:** `artifactregistry.repositories.downloadArtifacts`, para inventariar el software de las imágenes que usan tus workloads.

Con eso Cloudminati inventaría instancias de Compute Engine, redes, subredes, rutas, clusters de GKE, instancias de Cloud SQL, buckets de Cloud Storage, servicios de Cloud Run, Cloud Functions y balanceadores de carga (con su CDN). No lee el contenido de los buckets ni ningún dato de las aplicaciones.

## Conceder el rol en la organización o en carpetas

Sin carpetas, el módulo concede el rol en toda la organización. Con `folder_ids`, solo en esas carpetas:

```hcl
module "cloudminati" {
  source     = "./deploy/onboarding/terraform/gcp-role"
  org_id     = "<id-de-organización>"
  member     = "serviceAccount:cloudminati-hub@<proyecto-hub>.iam.gserviceaccount.com"
  folder_ids = [] # vacío: toda la organización
}
```

| Variable | Por defecto | Para qué |
|---|---|---|
| `org_id` | | Id numérico de la organización donde se crea el rol. |
| `member` | | Identidad hub: `serviceAccount:…` o un `principal://` de Workload Identity Federation. |
| `folder_ids` | `[]` | Carpetas (ids numéricos) donde conceder el rol. Vacío: la organización entera. |
| `role_id` | `cloudminatiReadOnly` | Id del rol personalizado. |

Aplícalo con una identidad que pueda crear roles en la organización y conceder permisos en ella:

```sh
terraform init && terraform apply
```

Necesita Terraform 1.5 o posterior y el provider `hashicorp/google` 6.0 o posterior. La salida `role_name` da el nombre completo del rol.

## Registrar y validar los proyectos

El rol da acceso, pero cada proyecto se registra en Cloudminati: desde un proyecto de Cloudminati con **Vincular cuenta**, o en **Cuentas por asignar** con **Registrar cuenta sin proyecto**, indicando el id del proyecto (por ejemplo, `mi-proyecto-123`). Si hay varias conexiones de GCP, elige cuál usa.

En la página de la cuenta, **Validar acceso** obtiene la identidad hub y hace una lectura barata de Compute, GKE, Cloud SQL Admin, Cloud Storage, Cloud Functions y Cloud Run. Las cuentas en **Cuentas por asignar** no se sincronizan ni aparecen en las búsquedas hasta que las asignas a un proyecto.

## Proyecto de cuota

Las API de Google cobran sus cuotas a un proyecto, y no todas al mismo:

- **Al proyecto de cuota de la identidad hub:** Cloud Logging (la auditoría) y Cloud SQL Admin, que son API basadas en cliente.
- **Al proyecto del cliente:** Compute Engine, GKE, Cloud Run y Cloud Functions.

El proyecto de cuota es el de la service account del hub (también cuando la federación suplanta una service account) o, con credenciales de usuario, el `quota_project_id` de esas credenciales. En ese proyecto tienen que estar activadas `logging.googleapis.com` y `sqladmin.googleapis.com`:

```sh
gcloud services enable logging.googleapis.com sqladmin.googleapis.com --project <proyecto-de-cuota>
```

Los proyectos de los clientes no necesitan `sqladmin` activada.

## API desactivadas

Un proyecto con la API de un servicio desactivada no puede tener recursos de ese servicio, así que Cloudminati lo trata como vacío y la validación lo da por bueno. Solo lo hace si el error de Google (`SERVICE_DISABLED`) se refiere al propio proyecto leído.

Si la API desactivada es la del proyecto de cuota (por ejemplo, Cloud SQL Admin en el proyecto del hub), es un problema de la instancia y no del cliente: la recolección de ese servicio falla con el mensaje de Google, no se da nada por borrado y la validación marca `sqladmin` en rojo.

## Buzón de agentes (opcional)

Si las máquinas de un cliente no pueden salir a internet, cada [agente](../agente/) puede dejar su informe en un bucket del propio proyecto, y Cloudminati lo lee en cada sincronización:

1. Crea el bucket `cloudminati-agents-<id-de-proyecto>` en ese proyecto. Cloudminati solo lo lee si pertenece al proyecto.
2. Da a la identidad hub `roles/storage.objectViewer` solo sobre ese bucket. Nunca en la organización: leería todos los objetos.
3. Da a la service account de las VM `roles/storage.objectUser` sobre el bucket. Sobrescribir un objeto exige `storage.objects.create` y `storage.objects.delete`, así que `roles/storage.objectCreator` no basta; si quieres solo esos dos permisos, usa un rol personalizado.
4. Lanza el agente con `CLOUDMINATI_BUCKET=gs://cloudminati-agents-<id-de-proyecto>`. El token sale del servidor de metadatos de la VM.

## Red

La instancia necesita salida HTTPS a las API de Google (`*.googleapis.com`). Además de las de inventario, la auditoría usa `logging.googleapis.com`: algunos filtros DNS lo bloquean (responden `0.0.0.0`) porque figura en listas de telemetría.
