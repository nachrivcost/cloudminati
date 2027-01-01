---
title: Actualizar a una versión nueva
description: Cómo se publica cada versión y cómo pasar a ella la instancia, el rol de las cuentas y los agentes, en ese orden.
section: operate
order: 5
alt: upgrade
---

## Qué hay que actualizar

Una versión de Cloudminati se compone de varias piezas, y todas llevan el mismo número:

| Pieza | Dónde está | ¿Hay que actualizarla siempre? |
|---|---|---|
| Instancia (hub) | Tu máquina o tu cluster | Sí |
| Ficheros de Compose o chart de Helm | Junto a la instancia | Sí, con la instancia |
| Rol de solo lectura | Cada cuenta de AWS y la organización de GCP | Solo si las notas lo indican |
| Agentes | Máquinas y clusters | Recomendado, sin prisa |

**El orden importa: primero la instancia, después el rol y al final los agentes.** Una instancia acepta los informes de agentes más antiguos, pero un agente más nuevo que su instancia puede enviar campos que esta rechace.

## Antes de empezar

1. **Lee las notas de la versión** en la página de [releases de GitHub](https://github.com/nachrivcost/cloudminati/releases). Indican lo nuevo, lo corregido y si hay que tocar algo más que la imagen.
2. **Comprueba el salto.** La actualización se prueba desde las dos versiones anteriores. Si vienes de una más antigua, pasa por las intermedias, una a una.
3. **Haz una [copia de la base de datos](../copias/#copia-de-la-base-de-datos)** y comprueba que tienes la clave de cifrado. Es la única forma de volver atrás.
4. **Verifica la firma** de la imagen nueva:

   ```sh
   cosign verify ghcr.io/nachrivcost/cloudminati:<versión> \
     --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<versión> \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com
   ```

   Si falla, no la instales.

Fija siempre un número de versión, también en los agentes. Con `latest`, una actualización puede llegar sin que la hayas preparado.

## 1. La instancia

### En Docker Compose

Hay una parada breve, la que tarda en recrearse el contenedor.

1. En el directorio de la instalación, sustituye `compose.yaml` y `compose.tls.yaml` por los de la versión nueva. El comando no toca `.env`, `secrets/`, `tls/` ni tu `compose.override.yaml`:

   ```sh
   curl -fsSL https://github.com/nachrivcost/cloudminati/releases/download/v<versión>/cloudminati-compose-<versión>.tar.gz | tar -xz --strip-components=1
   ```

2. Cambia la versión en `.env`:

   ```sh
   CLOUDMINATI_IMAGE=ghcr.io/nachrivcost/cloudminati:<versión>
   ```

3. Descarga y recrea. Con una base de datos externa, omite `--profile bundled-db`:

   ```sh
   docker compose --profile bundled-db pull
   docker compose --profile bundled-db up -d
   ```

El servicio `migrate` actualiza primero el esquema de la base de datos. El servidor solo arranca si termina bien.

### En Kubernetes

No hay parada: los pods antiguos siguen atendiendo mientras los nuevos arrancan. En Kubernetes 1.29 o anterior, puede fallar alguna petición en curso cuando termina cada pod antiguo.

```sh
helm upgrade cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <versión> -n cloudminati -f values.yaml
kubectl -n cloudminati get pods --watch
```

Usa el mismo `values.yaml` de la instalación. Cada pod aplica las migraciones en un contenedor de inicio, y un bloqueo en la base de datos evita que choquen entre sí. Si una migración falla, los pods nuevos se quedan en `Init` y los antiguos siguen en servicio.

### Comprobar el resultado

- `docker compose ps` o `kubectl get pods` muestran todo en marcha.
- En **Conexiones**, **Identidad hub** responde en cada conexión: la clave de cifrado es la correcta.
- **Sincronizar ahora** en una cuenta termina sin errores.

## 2. El rol de las cuentas

Cuando una versión inventaría algo nuevo, puede necesitar un permiso de lectura más. Las notas lo dicen, y la interfaz también: la página de la cuenta muestra «El rol de la cuenta está desactualizado» con los permisos que faltan. Mientras no lo actualices, lo demás se sigue sincronizando y solo faltan los datos nuevos.

### AWS, una cuenta suelta

Descarga la plantilla desde **Conexiones** y repite el despliegue con el mismo nombre de pila. Los parámetros que no indiques conservan su valor:

```sh
aws cloudformation deploy --stack-name CloudminatiReadOnly --region us-east-1 --template-file cloudminati-role.yaml --capabilities CAPABILITY_NAMED_IAM
```

### AWS, toda la organización

Publica la plantilla nueva en tu bucket de S3 y actualiza el StackSet desde la cuenta de gestión, conservando sus parámetros:

```sh
aws cloudformation update-stack-set --stack-set-name CloudminatiReadOnly --region us-east-1 --template-url <url-s3-de-cloudminati-role.yaml> --capabilities CAPABILITY_NAMED_IAM --parameters ParameterKey=ExternalId,UsePreviousValue=true ParameterKey=TrustedPrincipalArn,UsePreviousValue=true ParameterKey=RoleName,UsePreviousValue=true ParameterKey=AgentMailbox,UsePreviousValue=true ParameterKey=OrgTrailBucket,UsePreviousValue=true ParameterKey=OrgTrailKmsKeyArn,UsePreviousValue=true
aws cloudformation describe-stack-set-operation --stack-set-name CloudminatiReadOnly --region us-east-1 --operation-id <id-que-devuelve-el-anterior>
```

La segunda orden tiene que acabar en `SUCCEEDED` ([documentación de AWS](https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/stacksets-update.html)). Volver a desplegar la pila `CloudminatiStackSet` con la misma `RoleTemplateURL` no sirve: CloudFormation no ve ningún cambio en ella. La cuenta de gestión no forma parte del StackSet, así que actualiza su pila como una cuenta suelta.

### AWS y GCP con Terraform

Actualiza la copia de los módulos `aws-role` y `gcp-role` a la de la versión nueva y aplica. En GCP basta con hacerlo una vez, porque el rol personalizado es de la organización.

## 3. Los agentes

No hace falta actualizarlos el mismo día ni todos a la vez. La página **Agentes** muestra la versión de cada uno.

### En una máquina

Descarga la imagen nueva, borra el contenedor y lánzalo de nuevo con **el mismo comando de la instalación**, cambiando solo la versión:

```sh
docker pull ghcr.io/nachrivcost/cloudminati-agent:<versión>
docker rm -f cloudminati-agent
```

El token está en un fichero de la máquina, así que no hay que crear otro. El agente envía un informe al arrancar, y en **Agentes** aparece ya con la versión nueva.

### En un cluster

```sh
helm upgrade cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <versión> -n cloudminati --reset-then-reuse-values
```

`--reset-then-reuse-values` conserva los valores que pusiste y toma los nuevos por defecto del chart. No todas las versiones de Helm lo tienen: si la tuya no lo reconoce o guardas los valores en un fichero, usa `-f values.yaml` ([documentación de Helm](https://helm.sh/docs/helm/helm_upgrade/)).

## Volver a la versión anterior

Las migraciones solo van hacia delante, y una versión anterior no arranca con un esquema más nuevo. Por eso no basta con cambiar la imagen ni con `helm rollback`:

1. Para la instancia.
2. [Restaura](../copias/#restaurar-una-instancia) la copia que hiciste antes de actualizar, sobre una base de datos vacía.
3. Arranca con la versión anterior.

Se pierde lo ocurrido desde la copia, salvo el inventario, que se vuelve a leer en la siguiente sincronización.
