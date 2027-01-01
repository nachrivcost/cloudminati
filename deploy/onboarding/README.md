# Alta de cuentas: rol de solo lectura

Cloudminati no crea roles en las cuentas de los clientes. Cada cuenta o proyecto necesita un rol de solo lectura que la instancia asume con su identidad hub. El ExternalId y la identidad hub aparecen en **Conexiones**.

| Caso | Artefacto | Alcance |
|---|---|---|
| Organización AWS | `aws/cloudminati-stackset.yaml` (StackSet, en la cuenta de gestión) | Todas las cuentas de la raíz u OUs indicadas, también las nuevas |
| Cuenta de gestión de AWS | `aws/cloudminati-role.yaml` con `OrganizationDiscovery=true` | Esa cuenta. El StackSet no la cubre ([fuente](https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/stacksets-orgs-associate-stackset-with-org.html)) y es la que lista las demás |
| Cuenta AWS suelta | `aws/cloudminati-role.yaml` o el enlace *quick-create* de la UI | Una cuenta |
| AWS sin CloudFormation | `terraform/aws-role` | Donde se aplique |
| GCP | `terraform/gcp-role` | Organización o carpetas: los proyectos heredan el permiso, también los nuevos |

## AWS Organizations

1. En la cuenta de gestión, el rol con descubrimiento (desde la UI, o con la CLI):

   ```sh
   aws cloudformation deploy --stack-name CloudminatiReadOnly --region us-east-1 \
     --template-file aws/cloudminati-role.yaml --capabilities CAPABILITY_NAMED_IAM \
     --parameter-overrides ExternalId=<external-id> TrustedPrincipalArn=<hub-arn> OrganizationDiscovery=true
   ```

2. En la misma cuenta, el StackSet. Requiere el acceso de confianza de StackSets activado en la organización. `OrganizationalUnitIds` es la raíz (`r-xxxx`, `aws organizations list-roots`) o una lista de OUs:

   ```sh
   aws cloudformation deploy --stack-name CloudminatiStackSet --region us-east-1 \
     --template-file aws/cloudminati-stackset.yaml \
     --parameter-overrides ExternalId=<external-id> TrustedPrincipalArn=<hub-arn> \
       OrganizationalUnitIds=r-xxxx RoleTemplateURL=<URL S3 de cloudminati-role.yaml>
   ```

   - Despliega en una sola región (la de la pila), porque IAM es global.
   - Las cuentas que entran en las OUs reciben el rol y las que salen lo pierden (despliegue automático).
   - Un fallo en una cuenta no para el resto. Si una cuenta ya tenía el rol por otra pila, esa instancia falla: hay que borrar antes la pila suelta.

3. En Cloudminati, **Conexiones → Nuevo origen** con el id de la cuenta de gestión. Las cuentas aparecen en **Cuentas por asignar**.

Comprobar las instancias:

```sh
aws cloudformation list-stack-instances --stack-set-name CloudminatiReadOnly --region us-east-1 \
  --query 'Summaries[].[Account,Status,StackInstanceStatus.DetailedStatus]' --output text
```

## Terraform

`terraform/aws-role` crea el mismo rol que la plantilla (un test comprueba que las acciones coinciden). `terraform/gcp-role` crea un rol personalizado en la organización y lo concede a la identidad hub en la organización o en las carpetas indicadas:

```hcl
module "cloudminati" {
  source     = "./terraform/gcp-role"
  org_id     = "123456789012"
  member     = "serviceAccount:cloudminati-hub@my-project.iam.gserviceaccount.com"
  folder_ids = [] # vacío: toda la organización
}
```

## Buzón de agentes (opcional)

Para clientes que no permiten que sus máquinas salgan a internet, o para no exponer la ingesta de agentes, cada agente puede dejar su informe en un bucket de su propia cuenta. Cloudminati lo lee en cada sync con el rol de la cuenta.

**AWS:**
1. Despliega el rol con `AgentMailbox=true` (también en el StackSet, o `agent_mailbox = true` en Terraform).
   - Se crea `cloudminati-agents-<cuenta>` en la región de la pila: cifrado, sin acceso público, sin ACL, solo TLS, y con caducidad de 30 días para los informes de máquinas que ya no existen.
   - El rol de solo lectura puede listar y leer únicamente `cloudminati/agents/*` de ese bucket.
2. Adjunta la política `CloudminatiAgentWriter` (salida `AgentWriterPolicyArn`) a los roles de instancia de las máquinas con agente. Solo permite `s3:PutObject` en `cloudminati/agents/*`.
3. Lanza el agente con `-e CLOUDMINATI_BUCKET=s3://cloudminati-agents-<cuenta>` en lugar de `CLOUDMINATI_INGEST_URL` y del token.
   - Si la máquina está en otra región que el bucket, añade `CLOUDMINATI_BUCKET_REGION`.
   - El contenedor obtiene las credenciales de la instancia por IMDSv2, y para eso el límite de saltos debe ser 2 o más. Amazon Linux 2023 ya lo trae así ([fuente](https://docs.aws.amazon.com/linux/al2023/ug/imdsv2.html)); en otras AMIs: `aws ec2 modify-instance-metadata-options --http-put-response-hop-limit 2`. Con ese límite, cualquier contenedor de la máquina puede obtener las credenciales del rol de la instancia: dale solo lo que necesite.

**GCP:**
1. Crea el bucket `cloudminati-agents-<proyecto>`.
2. Da a la identidad hub `roles/storage.objectViewer` solo sobre ese bucket, nunca en la organización, porque leería todos los objetos.
3. Da a la service account de las VMs `roles/storage.objectUser` sobre el bucket. Sobrescribir un objeto exige `storage.objects.create` y `storage.objects.delete`, así que `objectCreator` no basta ([fuente](https://docs.cloud.google.com/storage/docs/access-control/iam-permissions)). Si se quieren solo esos dos permisos, hay que usar un rol personalizado.
4. Lanza el agente con `-e CLOUDMINATI_BUCKET=gs://cloudminati-agents-<proyecto>`. El token sale del servidor de metadatos de la VM.

Otro nombre de bucket: `PUT /api/accounts/{id}/agent-bucket`.

Los agentes de bucket no tienen token: el primer informe los da de alta (como `<cuenta>/<máquina>`), y en **Agentes** se ven, se asocian y se bloquean igual que los demás. Un informe rechazado muestra el motivo en el agente.

Cualquier máquina con permiso de escritura en el bucket puede sustituir el informe de otra de la misma cuenta. Si no se fían entre sí, usa el transporte `https`, con un token por agente.

## Trail de organización (opcional)

Si la organización tiene un trail de organización (el de Control Tower, por ejemplo), sus cuentas pueden leer la auditoría de los ficheros del trail en lugar de `LookupEvents`:

1. Despliega el rol en la cuenta del bucket (log archive) con `OrgTrailBucket=<bucket>` y, si los logs van cifrados con SSE-KMS, `OrgTrailKmsKeyArn=<clave>`. Con el StackSet basta con pasar los mismos parámetros: el permiso solo sirve en la cuenta dueña del bucket. Si la clave KMS tiene política propia, debe permitir `kms:Decrypt` a ese rol.
2. En **Conexiones → Descubrimiento de cuentas**, botón **Trail** del origen: la ruta hasta el id de la organización (`s3://<bucket>/<prefijo>/AWSLogs/o-xxxxxxxxxx`) y la cuenta del bucket.

Desde la siguiente auditoría, las cuentas de ese origen dejan de llamar a `LookupEvents`. Si el rol no puede leer el bucket, la auditoría de la cuenta queda como no disponible con el motivo.

## Proyecto de cuota en GCP

El proyecto de la service account del hub (o el `quota_project_id` de sus credenciales) paga las APIs basadas en cliente y necesita activadas `logging.googleapis.com` y `sqladmin.googleapis.com`; si falta `sqladmin`, la validación de cada proyecto marca Cloud SQL en rojo. Los proyectos de los clientes no la necesitan.

## Red

El hub necesita salida HTTPS a las APIs de cada proveedor. En GCP, además de las de inventario, `logging.googleapis.com` para la auditoría: algunos filtros DNS lo bloquean (responden `0.0.0.0`) por figurar en listas de telemetría.
