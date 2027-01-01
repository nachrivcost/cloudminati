---
title: Conectar cuentas de AWS
description: Cómo accede Cloudminati a tus cuentas de AWS con un rol de solo lectura, una a una o en toda una organización.
section: connect
order: 1
alt: connect-aws
---

## Cómo funciona

Cloudminati nunca crea nada en las cuentas de tus clientes. Cada cuenta tiene un rol IAM de solo lectura, `CloudminatiReadOnly` por defecto, y tu instancia lo asume con una única identidad propia, la **identidad hub**. El rol confía solo en esa identidad y solo si la petición lleva el **ExternalId** de tu instancia.

El alta tiene tres piezas:

1. Una **conexión** en Cloudminati, que define la identidad hub.
2. El **rol de solo lectura** en cada cuenta, desplegado con la plantilla de CloudFormation, el StackSet o el módulo de Terraform.
3. La **cuenta** registrada en Cloudminati (a mano o descubierta en la organización) y asignada a un cliente y un proyecto.

## Identidad hub y modos de conexión

Crea la conexión en **Conexiones → Nueva conexión AWS**. Hay dos modos:

| Modo | Credencial | Cuándo usarlo |
|---|---|---|
| Identidad del entorno | Ninguna guardada. Usa la cadena estándar del SDK: rol de la instancia EC2, rol de tarea de ECS, IRSA o Pod Identity en EKS, o las variables `AWS_*` del contenedor. | Recomendado si la instancia corre en AWS. |
| Access key de un usuario IAM hub | Access key id y secret access key, cifrados en la base de datos. | Instancias fuera de AWS. La clave se puede rotar desde la propia conexión («Rotar clave»). |

La identidad hub solo necesita permiso para asumir el rol en las cuentas de los clientes, por ejemplo `sts:AssumeRole` sobre `arn:aws:iam::*:role/CloudminatiReadOnly`. No le des ningún otro permiso.

En la misma conexión defines el **nombre del rol en cada cuenta** (`CloudminatiReadOnly` por defecto). Cloudminati construye el ARN del rol como `arn:aws:iam::<id-de-cuenta>:role/<nombre-del-rol>`. Si una cuenta usa otro ARN (otra partición de AWS o un rol con ruta), indícalo al registrar la cuenta.

El botón **Identidad hub** de la conexión muestra el **principal de confianza**: el ARN de la identidad hub tal como debe figurar en el rol. Si la identidad es una sesión de un rol, se muestra el rol. Si ese rol tiene ruta, la ruta no aparece en el ARN de la sesión y tendrás que escribir el ARN completo a mano.

## ExternalId

Cada instancia genera su propio ExternalId la primera vez que se necesita, con la forma `cloudminati-<aleatorio>`. Lo ves en la página **Conexiones** y es el mismo para todas las cuentas. Es la protección habitual de AWS para los roles que asume un tercero: el rol solo se deja asumir si la petición lo incluye.

## El rol de solo lectura

La plantilla crea el rol con una sesión máxima de una hora y estos permisos, todos de lectura:

- **Inventario:** `ec2:DescribeInstances`, `ec2:DescribeNetworkInterfaces`, `ec2:DescribeRegions`, `ec2:DescribeRouteTables`, `ec2:DescribeSubnets`, `ec2:DescribeVpcs`, `eks:ListClusters`, `eks:DescribeCluster`, `rds:DescribeDBInstances`, `rds:DescribeDBClusters`, `rds:ListTagsForResource`, `elasticloadbalancing:DescribeLoadBalancers`, `elasticloadbalancing:DescribeTags`, `elasticloadbalancing:DescribeListeners`, `elasticloadbalancing:DescribeSSLPolicies`, `cloudfront:ListDistributions`, `cloudfront:ListTagsForResource`, `s3:ListAllMyBuckets`, `s3:GetBucketLocation`, `s3:GetBucketTagging`, `lambda:ListFunctions`, `lambda:GetFunction`, `lambda:ListTags`, `acm:ListCertificates`, `acm:DescribeCertificate`, `acm:GetCertificate`, `acm:ListTagsForCertificate`, `kms:ListKeys`, `kms:ListAliases`, `kms:DescribeKey`, `kms:ListResourceTags`.
- **Auditoría:** `cloudtrail:LookupEvents`, para saber quién hizo cada cambio (ver [histórico](../historial/)).
- **Imágenes de ECR:** `ecr:GetAuthorizationToken`, `ecr:BatchGetImage`, `ecr:GetDownloadUrlForLayer`, `ecr:DescribeImages`, para inventariar el software de las imágenes que usan tus workloads.
- **Buzón de agentes:** listar y leer solo `cloudminati/agents/*` del bucket `cloudminati-agents-<id-de-cuenta>`, y solo si ese bucket pertenece a la propia cuenta. Si no usas el buzón, el bucket no existe y el permiso no da acceso a nada.

Con eso Cloudminati inventaría instancias EC2, VPC, subredes, tablas de rutas, clusters de EKS, instancias y clusters de RDS, balanceadores, funciones Lambda, distribuciones de CloudFront, buckets de S3, certificados de ACM y claves de KMS. No lee el contenido de los buckets ni ningún dato de las aplicaciones.

Dos permisos de Lambda alcanzan más de lo que Cloudminati guarda: la respuesta de `lambda:ListFunctions` incluye las variables de entorno de cada función, y la de `lambda:GetFunction`, un enlace temporal a su código. Cloudminati descarta ambas, pero quien obtuviera la identidad hub y el ExternalId podría leerlas. No guardes secretos en esas variables y protege la identidad hub.

Parámetros de la plantilla `cloudminati-role.yaml`:

| Parámetro | Por defecto | Para qué |
|---|---|---|
| `ExternalId` | | ExternalId de tu instancia. |
| `TrustedPrincipalArn` | | ARN de la identidad hub (usuario o rol IAM). |
| `RoleName` | `CloudminatiReadOnly` | Nombre del rol. |
| `OrganizationDiscovery` | `false` | Solo en la cuenta de gestión o en una administradora delegada: añade `organizations:ListAccounts` para descubrir las cuentas. |
| `AgentMailbox` | `false` | Crea el bucket del buzón de agentes y la política para escribir en él. |
| `OrgTrailBucket` | vacío | Solo en la cuenta del bucket del trail de organización: permite leer sus logs de CloudTrail. |
| `OrgTrailKmsKeyArn` | vacío | Clave KMS de esos logs, si van cifrados con SSE-KMS. |

## Una cuenta suelta

1. Registra la cuenta: desde un proyecto con **Vincular cuenta**, o en **Cuentas por asignar** con **Registrar cuenta sin proyecto**. Indica el id de la cuenta (12 dígitos), un nombre opcional, el ARN del rol si no es el de por defecto y la conexión, si hay más de una.
2. En la página de la cuenta, pulsa **Validar acceso**. Cloudminati asume el rol, comprueba que pertenece a esa cuenta y hace una lectura barata de cada servicio (EC2, EKS, RDS, balanceadores, CloudFront, S3, Lambda y CloudTrail).
3. Si falla, la página muestra el ExternalId, el principal de confianza y el nombre del rol, con dos opciones: **Crear el rol con CloudFormation**, que abre la consola con todo rellenado, o **Descargar plantilla**.

El enlace de creación rápida solo aparece si la instancia sabe dónde está publicada la plantilla: copia `cloudminati-role.yaml` a un bucket de S3 y configura su URL en `CLOUDMINATI_AWS_ROLE_TEMPLATE_URL`. La plantilla también se descarga desde **Conexiones**.

Con la CLI, en la cuenta del cliente:

```sh
aws cloudformation deploy --stack-name CloudminatiReadOnly --region us-east-1 \
  --template-file cloudminati-role.yaml --capabilities CAPABILITY_NAMED_IAM \
  --parameter-overrides ExternalId=<external-id> TrustedPrincipalArn=<arn-del-hub>
```

IAM es global, así que da igual la región de la pila; la creación rápida usa `us-east-1`.

## Toda una organización

Para una organización de AWS Organizations, el rol se despliega en todas las cuentas con un **StackSet** con permisos gestionados por el servicio, lanzado desde la cuenta de gestión. Las cuentas que entren después en las unidades organizativas indicadas reciben el rol solas, y las que salen lo pierden.

1. **Cuenta de gestión.** El StackSet nunca despliega en ella, y es la que lista las demás. Despliega allí el rol suelto con descubrimiento:

   ```sh
   aws cloudformation deploy --stack-name CloudminatiReadOnly --region us-east-1 \
     --template-file cloudminati-role.yaml --capabilities CAPABILITY_NAMED_IAM \
     --parameter-overrides ExternalId=<external-id> TrustedPrincipalArn=<arn-del-hub> OrganizationDiscovery=true
   ```

2. **StackSet.** Necesita el acceso de confianza de StackSets activado en la organización. `OrganizationalUnitIds` es el id de la raíz (`r-xxxx`, lo da `aws organizations list-roots`) o una lista de OUs. `RoleTemplateURL` es la URL de S3 donde publicaste `cloudminati-role.yaml`:

   ```sh
   aws cloudformation deploy --stack-name CloudminatiStackSet --region us-east-1 \
     --template-file cloudminati-stackset.yaml \
     --parameter-overrides ExternalId=<external-id> TrustedPrincipalArn=<arn-del-hub> \
       OrganizationalUnitIds=r-xxxx RoleTemplateURL=<url-s3-de-cloudminati-role.yaml>
   ```

   Si `cloudminati-stackset.yaml` está publicado junto a la plantilla del rol, Cloudminati ofrece también un enlace de creación rápida en **Conexiones → Descubrimiento de cuentas**, y la plantilla se descarga desde ahí.

   - Despliega en una sola región, la de la pila, porque IAM es global.
   - Un fallo en una cuenta no detiene el resto. Si una cuenta ya tenía el rol desde otra pila, su instancia falla: borra antes la pila suelta.
   - Acepta también `RoleName`, `AgentMailbox`, `OrgTrailBucket` y `OrgTrailKmsKeyArn`, con el mismo significado que en la plantilla del rol.

3. Comprueba las instancias del StackSet (se llama como el rol):

   ```sh
   aws cloudformation list-stack-instances --stack-set-name CloudminatiReadOnly --region us-east-1 \
     --query 'Summaries[].[Account,Status,StackInstanceStatus.DetailedStatus]' --output text
   ```

## Descubrir las cuentas nuevas

En **Conexiones → Descubrimiento de cuentas → Nuevo origen**, elige la conexión e indica el id de la cuenta de gestión (o de una administradora delegada) cuyo rol tenga `OrganizationDiscovery=true`.

Cada 6 horas Cloudminati lee las cuentas activas de la organización; **Descubrir ahora** lo lanza en el momento. Las cuentas nuevas aparecen en **Cuentas por asignar**. Las que salen de la organización, o dejan de estar activas, se marcan sin borrar sus datos.

## Asignar cuentas a un cliente y un proyecto

Una cuenta en **Cuentas por asignar** no se sincroniza ni aparece en las búsquedas. Selecciona una o varias, elige el proyecto en **Asignar las seleccionadas a** y confirma. La primera sincronización de cada una queda en cola y empieza comprobando el acceso: si el rol todavía no está desplegado, la cuenta queda sin acceso y no se recolecta nada. Cuando el rol exista, pulsa **Sincronizar ahora** en la página de la cuenta.

## Leer la auditoría del trail de organización (opcional)

Por defecto, cada cuenta lee su auditoría con `LookupEvents`. Si la organización tiene un trail de organización (el de Control Tower, por ejemplo), las cuentas de un origen de descubrimiento pueden leerla de los ficheros del trail en S3:

1. Despliega el rol en la cuenta dueña del bucket (normalmente la de log archive) con `OrgTrailBucket=<bucket>` y, si los logs van cifrados con SSE-KMS, `OrgTrailKmsKeyArn=<arn-de-la-clave>`. Con el StackSet basta con pasar los mismos parámetros: el permiso solo sirve en la cuenta dueña del bucket. Si la clave KMS tiene una política propia, debe permitir `kms:Decrypt` a ese rol.
2. En **Conexiones → Descubrimiento de cuentas**, pulsa **Trail** en el origen e indica la ruta de los logs hasta el id de la organización y la cuenta del bucket:

   ```text
   s3://<bucket>/<prefijo>/AWSLogs/o-xxxxxxxxxx
   ```

Desde la siguiente auditoría, las cuentas de ese origen dejan de llamar a `LookupEvents`. Si el rol no puede leer el bucket, la auditoría de la cuenta queda como no disponible con el motivo. **Volver a LookupEvents** deshace el cambio.

## Buzón de agentes (opcional)

Si las máquinas de un cliente no pueden salir a internet, o no quieres exponer el endpoint de agentes, cada [agente](../agente/) puede dejar su informe en un bucket de su propia cuenta, y Cloudminati lo lee en cada sincronización con el rol de la cuenta.

1. Despliega el rol con `AgentMailbox=true` (también en el StackSet, o `agent_mailbox = true` en Terraform). Se crea `cloudminati-agents-<id-de-cuenta>` en la región de la pila: cifrado, sin acceso público, sin ACL, solo por TLS y con caducidad de 30 días para los informes de máquinas que ya no existen.
2. Adjunta la política `CloudminatiAgentWriter` (salida `AgentWriterPolicyArn`) a los roles de instancia de las máquinas con agente. Solo permite `s3:PutObject` en `cloudminati/agents/*`.
3. Lanza el agente con `CLOUDMINATI_BUCKET=s3://cloudminati-agents-<id-de-cuenta>` en lugar del endpoint y el token. Si la máquina está en otra región que el bucket, añade `CLOUDMINATI_BUCKET_REGION`.

El contenedor del agente obtiene las credenciales de la instancia por IMDSv2, y para eso el límite de saltos debe ser 2 o más. Amazon Linux 2023 ya lo trae así; en otras AMI:

```sh
aws ec2 modify-instance-metadata-options --instance-id <id-de-instancia> --http-put-response-hop-limit 2
```

Con ese límite, cualquier contenedor de la máquina puede obtener las credenciales del rol de la instancia: da a ese rol solo lo que la máquina necesite.

Cloudminati solo lee el buzón si el bucket pertenece a la propia cuenta.

## Sin CloudFormation: Terraform

El módulo `deploy/onboarding/terraform/aws-role` crea el mismo rol que la plantilla, con las mismas opciones:

```hcl
module "cloudminati" {
  source                = "./deploy/onboarding/terraform/aws-role"
  external_id           = "<external-id>"
  trusted_principal_arn = "<arn-del-hub>"
  # role_name              = "CloudminatiReadOnly"
  # organization_discovery = false
  # agent_mailbox          = false
  # org_trail_bucket       = ""
  # org_trail_kms_key_arn  = ""
}
```

Necesita Terraform 1.5 o posterior y el provider `hashicorp/aws` 6.0 o posterior. Sus salidas son `role_arn`, `agent_bucket` y `agent_writer_policy_arn`.

## Red

La instancia necesita salida HTTPS a las API de AWS: STS y los servicios inventariados en cada región habilitada de las cuentas. Si usas el buzón de agentes, las máquinas con agente necesitan llegar a S3, que puede ser por un endpoint de VPC.
