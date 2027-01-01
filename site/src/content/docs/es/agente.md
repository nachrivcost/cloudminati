---
title: Agente
description: Instala el agente de solo lectura para inventariar el software de tus máquinas con Docker y de tus clusters de Kubernetes.
section: connect
order: 3
alt: agent
---

## Qué hace el agente

Las API de la nube dicen qué máquinas y clusters existen, pero no qué corre dentro. El agente envía a Cloudminati ese inventario interno: el sistema operativo, los paquetes, los runtimes y los contenedores de una máquina, o los workloads y los digests de las imágenes de un cluster de Kubernetes. Solo lee: no abre puertos, no modifica el host y no envía secretos.

| Dónde | Cómo se instala | Qué envía |
|---|---|---|
| Máquina con Docker | `docker run` | Paquetes del host y contenedores en ejecución |
| Cluster de Kubernetes | Chart de Helm | Workloads y digests de sus imágenes |

Cada agente elige cómo llega su informe:

- **`https`** (por defecto): lo envía al endpoint de agentes de tu instancia con un token. La máquina o el cluster necesitan salida HTTPS a ese endpoint.
- **`bucket`**: lo deja en un bucket de su propia cuenta de AWS o proyecto de GCP, y Cloudminati lo lee en cada sincronización. Sirve para redes sin salida a internet. No usa token, sino la identidad de la máquina o del pod.

## Imágenes, versiones y firma

- Imagen: `ghcr.io/nachrivcost/cloudminati-agent:<versión>`, para amd64 y arm64.
- Chart: `oci://ghcr.io/nachrivcost/charts/cloudminati-agent`, versión `<versión>`.

Usa la misma versión que tu instancia: un agente más nuevo puede enviar campos que la instancia rechace.

### Verificar la firma

Las imágenes y los charts se firman con [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) (v3) sin una clave del proyecto: la firma demuestra que los construyó GitHub Actions en este repositorio a partir del tag de esa versión, y queda anotada en el registro público de Sigstore. Compruébalo antes de instalar o actualizar:

```bash
cosign verify ghcr.io/nachrivcost/cloudminati-agent:<versión> \
  --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<versión> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
cosign verify ghcr.io/nachrivcost/charts/cloudminati-agent:<versión> \
  --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<versión> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Si la verificación falla (sin firma o firmada por otro), no lo instales. Para fijar lo que has verificado, instala por el digest que muestra `cosign verify` (`cloudminati-agent@sha256:…`).

Cada imagen lleva además su SBOM (SPDX) y su procedencia como atestaciones de BuildKit, una por arquitectura:

```bash
docker buildx imagetools inspect ghcr.io/nachrivcost/cloudminati-agent:<versión> --format '{{ json .SBOM }}'
```

## Máquinas con Docker

**Requisitos:** Linux con Docker 25 o posterior y kernel 5.12 o posterior. Compruébalo con `docker version --format '{{.Server.Version}}'` y `uname -r`. Con versiones anteriores el montaje del host no queda en solo lectura y el agente se niega a arrancar. Amazon Linux 2 (kernel 5.10) no sirve.

El agente corre como el UID 65532, sin capacidades salvo `DAC_READ_SEARCH` (leer ficheros del host sin poder escribirlos), con el sistema de ficheros raíz del host montado en solo lectura.

### Transporte `https`

1. En Cloudminati, **Agentes → Añadir agente**, tipo **Máquina**. Copia el token (`coa_…`): solo se muestra una vez.
2. En la máquina, guarda el token para que solo lo lea el usuario del agente:

   ```bash
   sudo install -d -m 0755 /etc/cloudminati
   echo 'coa_…' | sudo install -m 0400 -o 65532 -g 65532 /dev/stdin /etc/cloudminati/agent-token
   ```

3. Arranca el agente:

   ```bash
   docker run -d --name cloudminati-agent --restart unless-stopped --uts host \
     --read-only --tmpfs /tmp --cap-drop ALL --cap-add DAC_READ_SEARCH \
     --security-opt no-new-privileges --security-opt label=disable \
     -v /:/host:ro -v /etc/cloudminati/agent-token:/run/token:ro \
     -e CLOUDMINATI_INGEST_URL=https://<endpoint-de-agentes> \
     ghcr.io/nachrivcost/cloudminati-agent:<versión>
   ```

   No quites opciones ni añadas `--init`: cada una forma parte de la garantía de solo lectura, y con `--init` el agente pierde la capacidad que necesita.

4. Comprueba que ha enviado el primer informe (puede tardar hasta 2 minutos tras arrancar):

   ```bash
   docker logs cloudminati-agent
   ```

   En **Agentes** pasa a «Activo» y se asocia solo a su máquina si Cloudminati la inventaría (por id de instancia, IP o hostname). Si no, asócialo a mano con **Asociar**.

Si el endpoint usa un certificado de una CA propia, monta su PEM y añade al comando:

```bash
-v /ruta/ca.pem:/run/ca.pem:ro -e CLOUDMINATI_CA_FILE=/run/ca.pem
```

### Transporte `bucket`

Prepara antes el bucket y los permisos de la máquina: en [AWS](../conectar-aws/#buzón-de-agentes-opcional) o en [GCP](../conectar-gcp/#buzón-de-agentes-opcional). Después, el mismo comando sin token ni endpoint:

```bash
docker run -d --name cloudminati-agent --restart unless-stopped --uts host \
  --read-only --tmpfs /tmp --cap-drop ALL --cap-add DAC_READ_SEARCH \
  --security-opt no-new-privileges --security-opt label=disable \
  -v /:/host:ro \
  -e CLOUDMINATI_BUCKET=s3://cloudminati-agents-<id-de-cuenta> \
  ghcr.io/nachrivcost/cloudminati-agent:<versión>
```

En GCP, `gs://cloudminati-agents-<id-de-proyecto>`. Los agentes de bucket no tienen token: el primer informe los da de alta, y aparecen en **Agentes** tras la siguiente sincronización de la cuenta. Allí se ven, se asocian y se revocan igual que los demás. Si un informe se rechaza, el agente muestra el motivo.

Cualquier máquina con permiso de escritura en el bucket puede sustituir el informe de otra de la misma cuenta. Si las máquinas de una cuenta no se fían entre sí, usa el transporte `https`, en el que cada una tiene su propio token.

### Modo privilegiado (opcional)

Solo si necesitas inventariar imágenes construidas en la propia máquina o de registries que la instancia no alcanza. **Equivale a dar root en el host al agente**: montar el socket con `:ro` no protege nada. Añade al comando:

```bash
-v /var/run/docker.sock:/var/run/docker.sock --group-add "$(stat -c %g /var/run/docker.sock)" \
-e CLOUDMINATI_PRIVILEGED=true --tmpfs /tmp:size=4g
```

En `/tmp` tiene que caber la imagen más grande, que se exporta ahí para escanearla. La interfaz marca estos agentes como «Privilegiado».

### Actualizar y desinstalar

Para actualizar, borra el contenedor y vuelve a lanzar el comando con la versión nueva, siempre después de actualizar la instancia ([Actualizar](../actualizar/#3-los-agentes)):

```bash
docker rm -f cloudminati-agent
```

Para desinstalar, borra además el token:

```bash
sudo rm -r /etc/cloudminati
```

Al desinstalar, revoca el agente en **Agentes** para invalidar su token. Revocar también lo desasocia: su inventario deja de mostrarse en la máquina.

### El cliente del agente

Al crear un agente puedes elegir su cliente: solo se asociará a máquinas y clusters de las cuentas de ese cliente. Sin cliente, se busca en todos. Si tu instancia tiene varios clientes, elige siempre uno, porque quien tenga el token podría hacerse pasar por una máquina de otro cliente.

## Clusters de Kubernetes

**Requisitos:** Kubernetes 1.27 o posterior y Helm 3.8 o posterior.

El chart crea un Deployment de una réplica, sin puertos ni Service, que cumple el perfil *restricted* de Pod Security. Su ClusterRole solo permite listar pods, nodes, replicasets, jobs y los `Certificate` de cert-manager, y leer el namespace `kube-system`; los secrets solo con los modos opcionales de más abajo. Listar pods da acceso a los valores de `env` de sus contenedores: el agente solo decodifica el nombre y la imagen, pero quien comprometa su pod podría leerlos.

### Transporte `https`

1. En Cloudminati, **Agentes → Añadir agente**, tipo **Cluster**. Copia el token.
2. Instala:

   ```bash
   kubectl create namespace cloudminati
   kubectl -n cloudminati create secret generic cloudminati-agent-token --from-literal=token='coa_…'
   helm install cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <versión> \
     -n cloudminati --set ingest.url=https://<endpoint-de-agentes> --set token.existingSecret=cloudminati-agent-token
   ```

   Con una CA propia, añade `--set-file ingest.caBundle=ca.pem`.

### Transporte `bucket`

Sin token: el pod usa la identidad de su ServiceAccount (`cloudminati-agent` en el namespace `cloudminati` con los comandos de abajo).

**EKS con Pod Identity** (necesita el addon `eks-pod-identity-agent`). Crea un rol IAM con esta relación de confianza y la política `CloudminatiAgentWriter` de la cuenta:

```json
{"Version": "2012-10-17", "Statement": [{"Effect": "Allow",
  "Principal": {"Service": "pods.eks.amazonaws.com"}, "Action": ["sts:AssumeRole", "sts:TagSession"]}]}
```

```bash
aws eks create-pod-identity-association --cluster-name <cluster> --namespace cloudminati \
  --service-account cloudminati-agent --role-arn arn:aws:iam::<id-de-cuenta>:role/<rol>
helm install cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <versión> \
  -n cloudminati --create-namespace --set transport=bucket --set bucket.name=s3://cloudminati-agents-<id-de-cuenta> \
  --set bucket.region=<región-del-bucket>
```

**EKS con IRSA:** el mismo rol con la confianza del proveedor OIDC del cluster, y en el chart:

```bash
--set 'serviceAccount.annotations.eks\.amazonaws\.com/role-arn=arn:aws:iam::<id-de-cuenta>:role/<rol>'
```

**GKE con Workload Identity** (activado en el cluster y en el node pool). Da permiso directamente a la ServiceAccount de Kubernetes sobre el bucket:

```bash
gcloud storage buckets add-iam-policy-binding gs://cloudminati-agents-<id-de-proyecto> --role roles/storage.objectUser \
  --member "principal://iam.googleapis.com/projects/<número-de-proyecto>/locations/global/workloadIdentityPools/<id-de-proyecto>.svc.id.goog/subject/ns/cloudminati/sa/cloudminati-agent"
helm install cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <versión> \
  -n cloudminati --create-namespace --set transport=bucket --set bucket.name=gs://cloudminati-agents-<id-de-proyecto>
```

### Comprobar, actualizar y desinstalar

```bash
kubectl -n cloudminati logs deploy/cloudminati-agent
helm upgrade cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <nueva-versión> -n cloudminati --reuse-values
helm uninstall cloudminati-agent -n cloudminati
```

El cluster se asocia solo por su ARN o *self-link*, por su nombre o, en EKS, por las instancias de sus nodos. Para ayudar a la asociación, indica `--set cluster.name=<nombre>` o `--set cluster.id=<ARN o self-link>`.

### Escanear con los `imagePullSecrets` del cluster (opcional)

Por defecto, la instancia escanea las imágenes descargándolas de su registry. Las de un registry que solo alcanza el cluster, o de uno privado de terceros sin credenciales en la instancia, quedan como inaccesibles. Con este modo, el agente lee los `imagePullSecrets` de los pods y escanea dentro del cluster las imágenes que los necesitan:

```bash
helm upgrade cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <versión> -n cloudminati --reuse-values --set imageScan.pullSecrets.enabled=true
```

- **Permisos:** la ClusterRole gana `get` sobre secrets en todos los namespaces (nunca `list`). El agente solo pide los secrets que nombran los pods y solo usa los de tipo `kubernetes.io/dockerconfigjson` y `kubernetes.io/dockercfg`, con las reglas del kubelet para casar registry y ruta. Quien comprometa el pod del agente podría leer cualquier secret cuyo nombre conozca: actívalo solo si hace falta.
- **Qué sale del cluster:** solo los paquetes de cada imagen (nombre, versión, tipo y ruta) y su sistema operativo; nunca el secret ni el contenido de los ficheros. La instancia guarda ese inventario aparte y solo lo usa si ella misma no puede leer la imagen.
- **Recursos:** cada imagen se descarga a un `emptyDir` en `/tmp` (`imageScan.pullSecrets.tmpSize`, 6Gi por defecto; la imagen comprimida puede ocupar hasta un tercio) y el límite de memoria pasa a `imageScan.pullSecrets.memoryLimit` (1Gi por defecto). Cada digest se escanea una vez mientras el pod viva; si el pod se reinicia, se vuelven a escanear.
- Las imágenes sin un secret que case con su registry (públicas, o de ECR con el rol de los nodos) las sigue escaneando la instancia. Un registry con un certificado de una CA privada todavía no se puede leer desde el agente.
- **HTTPS:** el agente solo envía la credencial a un registry con TLS. Para uno interno sin TLS, `--set imageScan.pullSecrets.allowHTTP=true`: la credencial viaja en claro por la red del cluster.

### Certificados TLS del cluster

El agente lee los recursos `Certificate` de cert-manager si el CRD existe: nombres, algoritmo de clave pedido y fecha de caducidad, sin huella. Para enviar también la huella, el emisor y el algoritmo de firma de cada `tls.crt`, y ver los secretos TLS que no gestiona cert-manager:

```bash
helm upgrade cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <versión> -n cloudminati --reuse-values --set certificates.readTLSSecrets=true
```

- **Permisos:** la ClusterRole gana `list` sobre secrets en todos los namespaces, porque la API no permite limitar `list` a un tipo. El agente solo pide los de tipo `kubernetes.io/tls`; la respuesta incluye `tls.key`, que el agente descarta al leerla.
- **Qué sale del cluster:** solo los metadatos del certificado (huella SHA-256, sujeto, emisor, SAN, fechas y algoritmos), nunca la clave ni el contenido del secreto.

## Variables del agente

| Variable | Por defecto | Uso |
|---|---|---|
| `CLOUDMINATI_INGEST_URL` | | Endpoint de agentes (`https`). Obligatoria si no hay bucket. |
| `CLOUDMINATI_AGENT_TOKEN_FILE` | `/run/token` | Fichero con el token. |
| `CLOUDMINATI_CA_FILE` | | PEM de una CA propia del endpoint. |
| `CLOUDMINATI_BUCKET` | | `s3://nombre` o `gs://nombre`: transporte `bucket`. |
| `CLOUDMINATI_BUCKET_REGION` | región de la máquina | Región del bucket de S3. |
| `CLOUDMINATI_REPORT_INTERVAL` | `6h` | Tiempo entre informes; mínimo `10m`. |
| `CLOUDMINATI_REPORT_PATHS` | `true` | Incluir la ruta de cada paquete. |
| `CLOUDMINATI_PRIVILEGED` | `false` | Modo privilegiado por el socket de Docker. |
| `CLOUDMINATI_DOCKER_DATA_ROOT` | el de `daemon.json` | `data-root` de Docker si no es el estándar. |
| `CLOUDMINATI_CERT_PATHS` | vacía | Rutas absolutas del host, separadas por comas, donde buscar certificados TLS además de `/etc/ssl`, `/etc/pki`, `/etc/letsencrypt`, `/etc/nginx`, `/etc/apache2`, `/etc/httpd`, `/etc/haproxy`, `/opt` y `/srv`. Solo se envían sus metadatos; las claves no se abren. |
| `CLOUDMINATI_CLUSTER_ID` | | Agente de cluster: ARN de EKS o *self-link* de GKE, para asociarlo. |
| `CLOUDMINATI_CLUSTER_NAME` | | Agente de cluster: nombre del cluster, para asociarlo. |
| `CLOUDMINATI_PULL_SECRETS` | `false` | Agente de cluster: escanear con los `imagePullSecrets`. |
| `CLOUDMINATI_SCAN_TMP_LIMIT` | `6Gi` | Espacio temporal de un escaneo en ese modo. |
| `CLOUDMINATI_SCAN_MEMORY_LIMIT` | automático | Memoria máxima del escaneo, p. ej. `2Gi`. Por defecto, tres cuartos del límite del contenedor o la mitad de la máquina, entre 384 MiB y 4 GiB. |

El chart de Helm fija las variables del agente de cluster a partir de sus valores. Para ver el informe sin enviarlo, añade `--dry-run` después de la imagen en el comando de `docker run`.

## Problemas

| Mensaje | Causa |
|---|---|
| `unsafe container: the agent could modify the host` | El host no queda en solo lectura: Docker anterior a 25, kernel anterior a 5.12, una opción quitada del comando o un socket con permisos `0666`. El log dice qué ruta. |
| `restricted: true` en el informe | El contenedor no tiene `DAC_READ_SEARCH` efectiva (Docker 20.10 o `--cap-add` quitado). Faltan las aplicaciones en rutas privadas y los contenedores. |
| `read the agent token` | El fichero no existe o no es del UID 65532. |
| `report failed; retrying` | El endpoint no responde o rechaza el informe; el motivo sale detrás. Reintenta con espera creciente hasta 30 minutos. |
| `the scan needed more than … of memory`, `the scan used more than … of temporary space` | El escaneo superó sus límites y no se envía el informe. Si la máquina tiene mucho software, sube `CLOUDMINATI_SCAN_MEMORY_LIMIT` o el tamaño de `/tmp` (`--tmpfs /tmp:size=2g`); si no, busca un fichero manipulado. |
| `pull secret not read` | Modo `imagePullSecrets`: el secret que nombra el pod no existe o la ClusterRole no tiene `get` sobre secrets. |
| `image not scanned in the cluster` | El registry rechazó todas las credenciales que casan, la imagen no cabe en `tmpSize` o el escaneo superó los 10 minutos. |

Un agente que deja de informar pasa a «Obsoleto» en **Agentes** tras 24 horas sin informes; el umbral se cambia en la misma página.
