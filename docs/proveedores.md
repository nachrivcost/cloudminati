# Guía para desarrolladores: añadir un proveedor

- **Para quién:** quien añade una nube (Azure, OCI…) a una distribución de Cloudminati. Añadir un proveedor exige recompilar y sacar versión.

## 1. Qué es un proveedor

Un paquete Go en `providers/<id>` que implementa `provider.Provider` (`internal/core/provider`). El núcleo solo conoce esa interfaz y el descriptor; nunca importa un proveedor concreto. La lista de la distribución está en `providers/all`.

| Método | Qué hace |
|---|---|
| `Descriptor()` | Declaración estática: id, nombre, tipos de recurso, tipos normalizados nuevos y mapeo de eventos de auditoría. Sin E/S. |
| `ValidateAccess` | Identidad y una lectura barata por servicio. Los fallos van en el informe, no como error. |
| `ListScopes` | Ámbitos de recolección: región × recolector, más los globales (`provider.Global`). |
| `Collect` | Emite los recursos de un ámbito ya normalizados. Un error marca el ámbito como fallido. |
| `FetchAuditEvents` | Eventos de auditoría desde un cursor. `provider.ErrNotSupported` si no hay fuente. |

Opcionales, detectados por el núcleo: `Discoverer` (alta masiva), `RegistryAccessor` (registros de imágenes) y `ProductCataloger` (alias de productos y versiones).

Ejemplos completos: `providers/synthetic` (el más corto, sin nube), `providers/aws` (clientes del SDK detrás de interfaces) y `providers/gcp` (servidor HTTP falso en los tests).

## 2. Pasos

1. **Copiar la plantilla:** `cp -r providers/_template providers/<id>`. Go ignora los directorios que empiezan por `_`, así que la plantilla no entra en `./...` ni en el binario.
2. **Renombrar** `package template` por `package <id>` en todos los ficheros y fijar `ID` y `Name` en `template.go`.
3. **Sustituir cada `TODO`:**
   - `api.go`: la interfaz `API` por las llamadas del SDK real, `client()` para construir el cliente desde la conexión (`account.Params`, `account.Credential`) y `wrap()` para clasificar sus errores.
   - `template.go`: los tipos (`type…`) y la tabla `collectors`.
   - `collect.go`: un recolector por servicio que normaliza al tipo `provider.Resource`.
   - `template_test.go`: el `fakeAPI` por respuestas reales grabadas.
4. **Pasar la suite:** `go test ./providers/<id>/`. El test ya llama a `conformance.Run` con una cuenta de prueba; cada fallo dice qué regla se rompe y cómo arreglarla.
5. **Registrar** el proveedor en `providers/all/all.go`: una línea en `Providers()` (`<id>.New(<id>.Config{}),`) y su import.
6. **Conexiones (hoy no se cubre con la línea del paso 5):** el alta de conexiones aún conoce los proveedores por nombre. Hay que añadir sus modos de credencial en `modes` (`internal/connections/connections.go`), la validación de una credencial nueva en `checkCredential` y el formulario en `web/src/pages/Connections.tsx` y `web/src/components/AddAccount.tsx`. Ver el apartado 5.

`providers/all/template_test.go` comprueba en cada `go test ./...` que una copia de la plantilla compila añadiendo esa línea y pasa la suite.

## 3. Reglas de la suite de conformidad

La suite está en `internal/core/provider/conformance`. Sin `Options.Account` solo revisa el descriptor; con una cuenta de prueba (falsa, grabada o de laboratorio) ejecuta también el proveedor.

**Descriptor**
- `ID` en minúsculas y dígitos; `Name` no vacío; al menos un tipo de recurso.
- Cada tipo se llama `<id>.<servicio>.<clase>`, usa un tipo normalizado del catálogo (`provider.BuiltinNormalizedTypes`) o uno registrado en `NormalizedTypes` con etiqueta en español, y tiene `Placement` regional o global.
- `TrackedFields` no vacío, en `snake_case` y sin repetidos. Son campos del recurso (`name`, `state`, `tags`, `ips`, `fqdns`, `version`) o claves de `Attributes`. `FieldChangeKinds` solo puede nombrar campos rastreados.
- **Reconstrucción:** cada tipo declara `Reconstruction` (eventos de creación y eliminación, con su `EventMapping`, y `Extract`) o `NoReconstructionReason`. `Extract` lee el evento guardado (`Raw`) y devuelve los recursos que crea o borra (pueden ser varios, como en `RunInstances`); el núcleo empareja creación y borrado por `NativeID` o ARN. Ejemplos: `providers/aws/reconstruct.go` y `providers/gcp/reconstruct.go`. Con `Options.ReconstructionSamples` se ejecuta `Extract` sobre eventos reales.

**Ejecución**
- `ValidateAccess` pasa todas las comprobaciones con la cuenta de prueba; `ListScopes` devuelve ámbitos con región y recolector, sin repetidos.
- Cada recurso emitido: tipo declarado, `NativeID` no vacío y único en la cuenta, región coherente con el ámbito (un tipo regional en un ámbito global lleva su propia región), versión con `Raw` y `Ecosystem`, IPs válidas y públicas o privadas, FQDN en minúsculas y sin punto final.
- **Estable:** dos recolecciones seguidas de la misma cuenta dan los mismos `NativeID` y los mismos campos rastreados. Si no, cada sync registraría cambios y borrados que no han ocurrido.
- **Un ámbito fallido nunca parece vacío:** un recolector desconocido devuelve error; `Collect` con el contexto cancelado devuelve error; el error de `emit` se devuelve (con `%w`) y no se vuelve a llamar a `emit`.
- `FetchAuditEvents`: devuelve `ErrNotSupported` o eventos con `EventID` único, cuenta, fecha, nombre, autor clasificado con su `RawType` y `ResourceRefs` si el evento está mapeado.

## 4. Convenciones aprendidas con AWS y GCP

- **Errores:** envolver con `provider.ErrThrottled` los límites de peticiones (el núcleo reintenta con *backoff*) y con `provider.ErrNoAccess` las credenciales o permisos rechazados (la cuenta pasa a `no_access`). Cualquier otro error marca solo el ámbito.
- **Lecturas parciales:** si la API informa de zonas o ubicaciones inalcanzables (`missingZones` de GKE, `unreachable` de Cloud Run), el ámbito falla o se reintentan por separado; nunca se devuelve lo leído como si fuera todo.
- **API desactivada:** un servicio sin la API habilitada se trata como vacío, comprobando el motivo exacto del error (en GCP `SERVICE_DISABLED`), no cualquier 403.
- **Contexto:** comprobar `ctx.Err()` entre páginas si el cliente no lo hace. Los clientes REST de Compute de GCP (v1.74.1 y v1.75.0) no pasan el `ctx` a las peticiones de List y AggregatedList.
- **Identificadores:** `NativeID` es el id estable del proveedor (no el nombre si puede reutilizarse); si no hay id, una clave única y estable (Cloud SQL: `proyecto:nombre`).
- **Atributos:** solo lo que aporta a la búsqueda o al histórico. Rastrear un campo volátil (contadores, marcas de tiempo) genera cambios falsos; la suite lo detecta solo si cambia entre dos lecturas del test.
- **Solo lectura:** el proveedor no modifica nada en la nube. Los permisos mínimos se documentan en `deploy/onboarding/README.md` con su fuente oficial.

## 5. Límites actuales

- **Conexiones por proveedor (paso 6):** los modos de credencial, su validación y los formularios de la UI están en el núcleo y en la SPA. Un proveedor nuevo compila y se recolecta con la línea de `providers/all`, pero no se puede dar de alta una conexión suya sin esos cambios. Pendiente de decidir si el descriptor debe declarar sus modos de credencial.
