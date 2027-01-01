# Instalar el agente

El agente envía a Cloudminati el inventario interno de una máquina (sistema operativo, paquetes, runtimes, contenedores) o de un cluster de Kubernetes (workloads y digests de sus imágenes). Solo lee: no abre puertos, no modifica el host y no envía secretos.

| Dónde | Cómo | Qué envía |
|---|---|---|
| Máquina con Docker | `docker run` | Paquetes del host y contenedores en ejecución |
| Cluster de Kubernetes | Helm chart | Workloads y digests de sus imágenes |

Cada agente elige cómo llega su informe:

- **`https`** (por defecto): lo envía al endpoint de agentes de la instancia con un token. La máquina necesita salida HTTPS a ese endpoint.
- **`bucket`**: lo deja en un bucket de su propia cuenta y Cloudminati lo lee en cada sync. Para redes sin salida a internet. Sin token: usa la identidad de la máquina o del pod.

## Imágenes, versiones y firma

- Imagen: `ghcr.io/nachrivcost/cloudminati-agent:<versión>` (amd64 y arm64).
- Chart: `oci://ghcr.io/nachrivcost/charts/cloudminati-agent`, versión `<versión>`.
- Usa la misma versión que la instancia; un agente más nuevo que la instancia puede enviar campos que esta rechace.

**Verificar la firma.** Las imágenes y los charts se firman con [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) (v3) sin una clave del proyecto: la firma demuestra que los construyó GitHub Actions en este repositorio a partir del tag de esa versión, y queda anotada en el registro público de Sigstore. Compruébalo antes de instalar o actualizar:

```bash
cosign verify ghcr.io/nachrivcost/cloudminati-agent:<versión> \
  --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<versión> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
cosign verify ghcr.io/nachrivcost/charts/cloudminati-agent:<versión> \
  --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<versión> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Si la verificación falla (sin firma o firmada por otro), no la instales. Para fijar lo verificado, instala por digest (`cloudminati-agent@sha256:…`), que es lo que muestra `cosign verify`.

**SBOM.** Cada imagen publicada lleva su SBOM (SPDX) y su procedencia como atestaciones de BuildKit dentro del índice firmado, una por arquitectura:

```bash
docker buildx imagetools inspect ghcr.io/nachrivcost/cloudminati-agent:<versión> --format '{{ json .SBOM }}'
```

## Máquinas con Docker

**Requisitos:** Linux con Docker 25 o posterior y kernel 5.12 o posterior (`docker version --format '{{.Server.Version}}'`, `uname -r`). Con versiones anteriores el host no queda en solo lectura y el agente se niega a arrancar. Amazon Linux 2 (kernel 5.10) no sirve.

### Transporte `https`

1. En Cloudminati, **Agentes → Nuevo agente → Máquina**. Copia el token (`coa_…`); solo se muestra una vez.
2. En la máquina, guarda el token para el usuario del agente (UID 65532) y nadie más:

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
     -e CLOUDMINATI_INGEST_URL=https://<endpoint de agentes> \
     ghcr.io/nachrivcost/cloudminati-agent:<versión>
   ```

   No quites opciones ni añadas `--init`: cada una es parte de la garantía de solo lectura.

4. Comprueba que ha enviado el primer informe (hasta 2 minutos tras arrancar):

   ```bash
   docker logs cloudminati-agent
   ```

   En **Agentes** pasa a «Activo» y se asocia solo a su máquina si Cloudminati la inventaría (por id de instancia, IP o hostname). Si no, asócialo a mano.

Si el endpoint usa una CA propia, monta su PEM y añade `-v /ruta/ca.pem:/run/ca.pem:ro -e CLOUDMINATI_CA_FILE=/run/ca.pem`.

### Transporte `bucket`

Prepara el bucket y los permisos de la máquina como indica [Buzón de agentes](../deploy/onboarding/README.md#buzón-de-agentes-opcional). Después, el mismo comando sin token ni endpoint:

```bash
docker run -d --name cloudminati-agent --restart unless-stopped --uts host \
  --read-only --tmpfs /tmp --cap-drop ALL --cap-add DAC_READ_SEARCH \
  --security-opt no-new-privileges --security-opt label=disable \
  -v /:/host:ro \
  -e CLOUDMINATI_BUCKET=s3://cloudminati-agents-<cuenta> \
  ghcr.io/nachrivcost/cloudminati-agent:<versión>
```

En GCP, `gs://cloudminati-agents-<proyecto>`. El agente aparece en **Agentes** con su primer informe, tras la siguiente sync de la cuenta.

### Modo privilegiado (opcional)

Solo si hace falta inventariar imágenes construidas en la propia máquina o de registries que la instancia no alcanza. **Equivale a dar root en el host al agente**: montar el socket con `:ro` no protege nada. Añade al comando:

```bash
-v /var/run/docker.sock:/var/run/docker.sock --group-add "$(stat -c %g /var/run/docker.sock)" \
-e CLOUDMINATI_PRIVILEGED=true --tmpfs /tmp:size=4g
```

El tamaño de `/tmp` debe caber la imagen más grande, que se exporta ahí para escanearla. La UI marca estos agentes como privilegiados.

### Actualizar y desinstalar

```bash
docker rm -f cloudminati-agent    # y vuelve a lanzar el comando con la versión nueva
sudo rm -r /etc/cloudminati       # al desinstalar
```

Al desinstalar, revoca el agente en **Agentes** para invalidar su token. Revocar también lo desasocia: su inventario deja de mostrarse en la máquina.

**Cliente del agente.** Al crear un agente puedes elegir su cliente: se asociará solo a máquinas y clusters de las cuentas de ese cliente. Sin cliente se busca en todos; con varios clientes en la misma instancia, elige siempre uno, porque quien tenga el token podría hacerse pasar por una máquina de otro cliente.

## Clusters de Kubernetes

**Requisitos:** Kubernetes 1.27 o posterior y Helm 3.8 o posterior. El chart crea un Deployment de una réplica con una ClusterRole de solo lectura (pods, nodes, replicasets, jobs, los `Certificate` de cert-manager y el namespace `kube-system`; secrets solo con los modos opcionales de más abajo), sin puertos ni Service, y cumple el perfil *restricted* de Pod Security. Listar pods da acceso a los valores de `env` de sus contenedores: el agente solo decodifica nombre e imagen, pero quien comprometa su pod podría leerlos.

### Transporte `https`

1. En Cloudminati, **Agentes → Nuevo agente → Cluster**. Copia el token.
2. Instala:

   ```bash
   kubectl create namespace cloudminati
   kubectl -n cloudminati create secret generic cloudminati-agent-token --from-literal=token='coa_…'
   helm install cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <versión> \
     -n cloudminati --set ingest.url=https://<endpoint de agentes> --set token.existingSecret=cloudminati-agent-token
   ```

   Con una CA propia: `--set-file ingest.caBundle=ca.pem`.

### Transporte `bucket`

Sin token: el pod usa la identidad de su ServiceAccount (`cloudminati-agent` en el namespace `cloudminati` con los comandos de abajo).

**EKS con Pod Identity** (necesita el addon `eks-pod-identity-agent`). Un rol IAM con esta relación de confianza y la política `CloudminatiAgentWriter` de la cuenta:

```json
{"Version": "2012-10-17", "Statement": [{"Effect": "Allow",
  "Principal": {"Service": "pods.eks.amazonaws.com"}, "Action": ["sts:AssumeRole", "sts:TagSession"]}]}
```

```bash
aws eks create-pod-identity-association --cluster-name <cluster> --namespace cloudminati \
  --service-account cloudminati-agent --role-arn arn:aws:iam::<cuenta>:role/<rol>
helm install cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <versión> \
  -n cloudminati --create-namespace --set transport=bucket --set bucket.name=s3://cloudminati-agents-<cuenta> \
  --set bucket.region=<región del bucket>
```

**EKS con IRSA:** el mismo rol con la confianza del proveedor OIDC del cluster, y en el chart `--set 'serviceAccount.annotations.eks\.amazonaws\.com/role-arn=arn:aws:iam::<cuenta>:role/<rol>'`.

**GKE con Workload Identity** (activado en el cluster y en el node pool). Da permiso directamente a la ServiceAccount de Kubernetes sobre el bucket:

```bash
gcloud storage buckets add-iam-policy-binding gs://cloudminati-agents-<proyecto> --role roles/storage.objectUser \
  --member "principal://iam.googleapis.com/projects/<número de proyecto>/locations/global/workloadIdentityPools/<proyecto>.svc.id.goog/subject/ns/cloudminati/sa/cloudminati-agent"
helm install cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <versión> \
  -n cloudminati --create-namespace --set transport=bucket --set bucket.name=gs://cloudminati-agents-<proyecto>
```

### Comprobar, actualizar y desinstalar

```bash
kubectl -n cloudminati logs deploy/cloudminati-agent
helm upgrade cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <nueva> -n cloudminati --reuse-values
helm uninstall cloudminati-agent -n cloudminati
```

El cluster se asocia solo por su ARN o *self-link*, su nombre o, en EKS, por las instancias de sus nodos. Para ayudar a la asociación: `--set cluster.name=<nombre>` o `--set cluster.id=<ARN o self-link>`.

### Escanear en el cluster con los `imagePullSecrets` (opcional)

Por defecto la instancia escanea las imágenes en su registry. Las de un registry que solo alcanza el cluster, o de uno privado de terceros sin credenciales en la instancia, quedan «inaccesibles». Con este modo el agente lee los `imagePullSecrets` de los pods y escanea en el cluster las imágenes que los necesitan:

```bash
helm upgrade cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <versión> -n cloudminati --reuse-values --set imageScan.pullSecrets.enabled=true
```

- **Permisos:** la ClusterRole gana `get` sobre secrets en todos los namespaces (nunca `list`). El agente solo pide los secrets que nombran los pods y solo usa los de tipo `kubernetes.io/dockerconfigjson` y `kubernetes.io/dockercfg`, con las reglas del kubelet para casar registry y ruta. Quien comprometa el pod del agente podría leer cualquier secret cuyo nombre conozca: actívalo solo si hace falta.
- **Qué sale del cluster:** solo los paquetes de cada imagen (nombre, versión, tipo, ruta) y su sistema operativo; nunca el secret ni el contenido de los ficheros. La instancia guarda ese inventario aparte para el cluster del agente y lo usa solo si ella misma no puede leer la imagen; la ficha lo marca como «en el cluster, con su secret de pull».
- **Recursos:** cada imagen se descarga a un `emptyDir` en `/tmp` (`imageScan.pullSecrets.tmpSize`, 6Gi por defecto; la imagen comprimida puede ocupar un tercio) y el límite de memoria sube a `imageScan.pullSecrets.memoryLimit` (1Gi). Cada digest se escanea una vez mientras el pod viva; al reiniciarse, se vuelven a escanear.
- Las imágenes sin un secret que case con su registry (públicas, ECR con el rol de los nodos) las sigue escaneando la instancia. Un registry con un certificado de una CA privada no se puede leer todavía desde el agente.
- **HTTPS:** el agente solo manda la credencial a un registry con TLS. Para uno interno sin TLS, `--set imageScan.pullSecrets.allowHTTP=true`: la credencial viaja en claro por la red del cluster.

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
| `CLOUDMINATI_INGEST_URL` | | Endpoint de agentes (`https`). Obligatoria sin bucket. |
| `CLOUDMINATI_AGENT_TOKEN_FILE` | `/run/token` | Fichero con el token. |
| `CLOUDMINATI_CA_FILE` | | PEM de una CA propia del endpoint. |
| `CLOUDMINATI_BUCKET` | | `s3://nombre` o `gs://nombre`: transporte `bucket`. |
| `CLOUDMINATI_BUCKET_REGION` | región de la máquina | Región del bucket de S3. |
| `CLOUDMINATI_REPORT_INTERVAL` | `6h` | Entre informes; mínimo `10m`. |
| `CLOUDMINATI_REPORT_PATHS` | `true` | Incluir la ruta de cada paquete. |
| `CLOUDMINATI_PRIVILEGED` | `false` | Modo privilegiado por el socket de Docker. |
| `CLOUDMINATI_DOCKER_DATA_ROOT` | el de `daemon.json` | `data-root` de Docker si no es el estándar. |
| `CLOUDMINATI_CERT_PATHS` | vacía | Rutas absolutas del host, separadas por comas, donde buscar certificados TLS además de `/etc/ssl`, `/etc/pki`, `/etc/letsencrypt`, `/etc/nginx`, `/etc/apache2`, `/etc/httpd`, `/etc/haproxy`, `/opt` y `/srv`. Solo se envían sus metadatos; las claves no se abren. |
| `CLOUDMINATI_PULL_SECRETS` | `false` | Agente de cluster: escanear con los `imagePullSecrets`. |
| `CLOUDMINATI_SCAN_TMP_LIMIT` | `6Gi` | Espacio temporal de un escaneo en ese modo. |
| `CLOUDMINATI_SCAN_MEMORY_LIMIT` | automático | Memoria máxima del escaneo, p. ej. `2Gi`. Por defecto, tres cuartos del límite del contenedor o la mitad de la máquina, entre 384 MiB y 4 GiB. |

`docker run … <imagen> --dry-run` imprime el informe sin enviarlo.

## Problemas

| Mensaje | Causa |
|---|---|
| `unsafe container: the agent could modify the host` | El host no queda en solo lectura: Docker < 25, kernel < 5.12, una opción quitada del comando o un socket con permisos `0666`. El log dice qué ruta. |
| `restricted: true` en el informe | El contenedor no tiene `DAC_READ_SEARCH` efectiva (Docker 20.10 o `--cap-add` quitado). Faltan apps en rutas privadas y los contenedores. |
| `read the agent token` | El fichero no existe o no es del UID 65532. |
| `report failed; retrying` | El endpoint no responde o rechaza el informe; el motivo sale detrás. Reintenta con espera creciente hasta 30 minutos. |
| `the scan needed more than … of memory`, `the scan used more than … of temporary space` | El escaneo superó sus límites y no se envía el informe. Si la máquina tiene mucho software, sube `CLOUDMINATI_SCAN_MEMORY_LIMIT` o el tamaño de `/tmp` (`--tmpfs /tmp:size=2g`); si no, busca un fichero manipulado. |
| `pull secret not read` | Modo `imagePullSecrets`: el secret que nombra el pod no existe o la ClusterRole no tiene `get` sobre secrets. |
| `image not scanned in the cluster` | El registry rechazó todas las credenciales que casan, la imagen no cabe en `tmpSize` o el escaneo superó 10 minutos. |
