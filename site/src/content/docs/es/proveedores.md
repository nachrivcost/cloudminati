---
title: Añadir un proveedor cloud
description: Guía para desarrolladores que quieren añadir una nube nueva a Cloudminati a partir de la plantilla y la suite de conformidad.
section: develop
order: 1
alt: providers
---

## Antes de empezar

Cloudminati trae AWS y GCP. Añadir otra nube (Azure, OCI…) consiste en escribir un **proveedor**: un paquete Go que traduce las API de esa nube al modelo común de recursos. Los proveedores se compilan dentro del binario, así que añadir uno exige recompilar y publicar una versión.

El núcleo solo conoce la interfaz `provider.Provider` (`internal/core/provider`) y el descriptor de cada proveedor; nunca importa un proveedor concreto. La lista de proveedores de la distribución está en `providers/all`.

## La interfaz

| Método | Qué hace |
|---|---|
| `Descriptor()` | Declaración estática: id, nombre, tipos de recurso, tipos normalizados nuevos y mapeo de eventos de auditoría. Sin E/S. |
| `ValidateAccess` | Comprueba la identidad y hace una lectura barata por servicio. Los fallos van en el informe, no como error. |
| `ListScopes` | Devuelve los ámbitos de recolección: región por recolector, más los globales (`provider.Global`). |
| `Collect` | Emite los recursos de un ámbito ya normalizados. Un error marca el ámbito como fallido. |
| `FetchAuditEvents` | Devuelve los eventos de auditoría desde un cursor, o `provider.ErrNotSupported` si el proveedor no tiene fuente de auditoría. |

El núcleo detecta además estas capacidades opcionales:

- `Discoverer`: lista las cuentas de una organización para darlas de alta en bloque.
- `Registries`: reconoce los registries de imágenes de la nube y da credenciales de descarga con el acceso de solo lectura de la cuenta.
- `Mailbox`: lee los informes que los agentes dejan en un bucket de la cuenta.
- `Workloads`: describe qué imágenes o runtimes ejecuta cada recurso serverless.
- `ProductCataloger`: traduce los nombres de producto de la nube al catálogo de versiones; la suite de conformidad lo revisa si existe.

Hay tres ejemplos completos en el repositorio: `providers/synthetic` (el más corto, sin nube), `providers/aws` (clientes del SDK detrás de interfaces) y `providers/gcp` (servidor HTTP falso en los tests).

## Pasos

1. **Copia la plantilla.** Go ignora los directorios que empiezan por `_`, así que la plantilla no entra en `./...` ni en el binario:

   ```sh
   cp -r providers/_template providers/<id>
   ```

2. **Renómbrala:** cambia `package template` por `package <id>` en todos los ficheros y fija `ID` y el nombre en `template.go`. El `ID` va en minúsculas y dígitos.
3. **Sustituye cada `TODO`:**
   - `api.go`: la interfaz `API` por las llamadas del SDK real, `client()` para construir el cliente desde la conexión (`account.Params` y `account.Credential`) y `wrap()` para clasificar sus errores.
   - `template.go`: los tipos de recurso y la tabla `collectors`.
   - `collect.go`: un recolector por servicio que normaliza cada objeto a `provider.Resource`.
   - `template_test.go`: el `fakeAPI` por respuestas reales grabadas.
4. **Pasa la suite.** El test ya llama a `conformance.Run` con una cuenta de prueba; cada fallo dice qué regla se rompe y cómo arreglarla:

   ```sh
   go test ./providers/<id>/
   ```

5. **Registra el proveedor** en `providers/all/all.go`: su import y una línea en `Providers()`:

   ```go
   <id>.New(<id>.Config{}),
   ```

6. **Conexiones.** El alta de conexiones todavía conoce los proveedores por nombre, así que la línea del paso 5 no basta para poder crear una conexión. Añade los modos de credencial del proveedor en `modes` (`internal/connections/connections.go`), la validación de una credencial nueva en `checkCredential` y el formulario en `web/src/pages/Connections.tsx` y `web/src/components/AddAccount.tsx`.

`providers/all/template_test.go` comprueba en cada `go test ./...` que una copia de la plantilla compila añadiendo esa línea y pasa la suite, así que la plantilla no se queda atrás.

## Reglas de la suite de conformidad

La suite está en `internal/core/provider/conformance`. Sin `Options.Account` solo revisa el descriptor; con una cuenta de prueba (falsa, grabada o de laboratorio) ejecuta también el proveedor.

### Descriptor

- `ID` en minúsculas y dígitos, `Name` no vacío y al menos un tipo de recurso.
- Cada tipo se llama `<id>.<servicio>.<clase>`, usa un tipo normalizado del catálogo (`provider.BuiltinNormalizedTypes`) o uno registrado en `NormalizedTypes` con su etiqueta en español, y tiene `Placement` regional o global.
- `TrackedFields` no está vacío, va en `snake_case` y sin repetidos. Son campos del recurso (`name`, `state`, `tags`, `ips`, `fqdns`, `version`) o claves de `Attributes`. `FieldChangeKinds` solo puede nombrar campos rastreados.
- **Reconstrucción:** cada tipo declara `Reconstruction` (eventos de creación y eliminación, con su `EventMapping`, y `Extract`) o `NoReconstructionReason`. `Extract` lee el evento guardado (`Raw`) y devuelve los recursos que crea o borra, que pueden ser varios. El núcleo empareja creación y borrado por `NativeID` o ARN, y así reconstruye recursos que vivieron entre dos sincronizaciones. Ejemplos: `providers/aws/reconstruct.go` y `providers/gcp/reconstruct.go`. Con `Options.ReconstructionSamples` la suite ejecuta `Extract` sobre eventos reales.

### Ejecución

- `ValidateAccess` pasa todas las comprobaciones con la cuenta de prueba, y `ListScopes` devuelve ámbitos con región y recolector, sin repetidos.
- Cada recurso emitido tiene un tipo declarado, un `NativeID` no vacío y único en la cuenta, una región coherente con su ámbito (un tipo regional recolectado en un ámbito global lleva su propia región), la versión con `Raw` y `Ecosystem`, IP válidas marcadas como públicas o privadas, y FQDN en minúsculas y sin punto final.
- **Estabilidad:** dos recolecciones seguidas de la misma cuenta dan los mismos `NativeID` y los mismos campos rastreados. Si no, cada sincronización registraría cambios y borrados que no han ocurrido.
- **Un ámbito fallido nunca parece vacío:** un recolector desconocido devuelve error, `Collect` con el contexto cancelado devuelve error, y el error de `emit` se devuelve (con `%w`) sin volver a llamar a `emit`. Si un ámbito fallido pareciera vacío, sus recursos se darían por borrados.
- `FetchAuditEvents` devuelve `ErrNotSupported` o eventos con `EventID` único, cuenta, fecha, nombre, autor clasificado con su `RawType` y `ResourceRefs` si el evento está mapeado.

## Convenciones aprendidas con AWS y GCP

- **Errores:** envuelve con `provider.ErrThrottled` los límites de peticiones (el núcleo reintenta con espera creciente) y con `provider.ErrNoAccess` las credenciales o permisos rechazados (la cuenta pasa a sin acceso). Cualquier otro error marca solo el ámbito.
- **Lecturas parciales:** si la API informa de zonas o ubicaciones inalcanzables (`missingZones` de GKE, `unreachable` de Cloud Run), el ámbito falla o se reintentan por separado. Nunca devuelvas lo leído como si fuera todo.
- **API desactivada:** un servicio sin la API habilitada se trata como vacío, pero comprobando el motivo exacto del error (en GCP, `SERVICE_DISABLED` referido al propio proyecto), no cualquier 403.
- **Contexto:** comprueba `ctx.Err()` entre páginas si el cliente no lo hace. Algunos clientes no lo pasan a sus peticiones, como los clientes REST de Compute de GCP en List y AggregatedList.
- **Identificadores:** `NativeID` es el id estable del proveedor, no el nombre si puede reutilizarse. Si no hay id, usa una clave única y estable (en Cloud SQL, `proyecto:nombre`).
- **Atributos:** guarda solo lo que aporta a la búsqueda o al historial. Rastrear un campo volátil (contadores, marcas de tiempo) genera cambios falsos, y la suite solo lo detecta si cambia entre las dos lecturas del test.
- **Solo lectura:** el proveedor no modifica nada en la nube. Documenta los permisos mínimos que necesita, con su fuente oficial.

## Límites actuales

Los modos de credencial, su validación y los formularios de la interfaz están en el núcleo y en la aplicación web (paso 6). Un proveedor nuevo compila y recolecta con la línea de `providers/all`, pero no se puede dar de alta una conexión suya sin esos cambios.
