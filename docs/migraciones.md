# Migraciones de esquema: guía para desarrolladores

Cómo cambiar el esquema sin perder datos ni cortar el servicio al actualizar.

## Cómo se aplican

- Las migraciones viven en `internal/db/migrations`: SQL embebido (`NNNNN_descripcion.sql`) o Go (lista `Go`, para migraciones de datos). Solo van hacia delante: no hay comando `down`.
- `cloudminati migrate` las aplica con un *advisory lock*; en Helm corre en el contenedor de inicio de cada pod y en Compose en el servicio `migrate`.
- El servidor no arranca si el esquema es más nuevo que el binario, si hay migraciones pendientes o si falta una extensión; `migrate` también rechaza una BD más nueva.
- Todo cambio de esquema, extensiones incluidas, va en una migración.

## Por qué expand/contract

En Kubernetes la actualización es continua: el contenedor de inicio del primer pod nuevo migra mientras los pods de la versión anterior siguen sirviendo con el esquema nuevo. Por eso **el esquema de la versión N tiene que funcionar con el código de la versión N-1**. Un cambio destructivo se reparte en dos versiones:

1. **Expand (versión N):** se añade lo nuevo sin quitar nada. El código escribe en lo viejo y en lo nuevo y lee de lo nuevo si está relleno.
2. **Contract (versión N+1 o posterior):** cuando ninguna versión soportada usa lo viejo, se borra.

## Reglas

| Cambio | Cómo |
|---|---|
| Columna nueva | Admite `NULL` o tiene `DEFAULT` constante (no reescribe la tabla en PostgreSQL 11+). |
| `NOT NULL` en una columna existente | Expand: columna con valor por defecto y relleno; contract: `NOT NULL` cuando todo esté relleno. |
| Renombrar columna o tabla | Nunca de golpe: columna nueva, doble escritura, relleno, lectura de la nueva y borrado de la vieja en una versión posterior. |
| Borrar columna o tabla | Primero una versión que deje de usarla; el borrado, en la siguiente, apuntado en `tools/upgradetest/exceptions.txt`. |
| Cambiar el tipo | Solo ensanchar sin reescritura (`varchar(n)` a `text`, `int` a `bigint` en tablas pequeñas); si no, como un renombrado. |
| Relleno de datos | Migración en Go, por lotes, idempotente. Si cambia valores que ya existían, la columna va en `exceptions.txt`. |
| Índice en una tabla grande | `CREATE INDEX CONCURRENTLY` en una migración con `-- +goose NO TRANSACTION`, y sin más sentencias en el fichero. |
| Restricción nueva | `ADD CONSTRAINT ... NOT VALID` y `VALIDATE CONSTRAINT` aparte, para no bloquear escrituras. |
| Esquema de River | Fijado en `00002_river.go`: subir River con esquema nuevo exige migración nueva. |

En tablas grandes (`resources`, `change_events`, `audit_events`, `inventory_items`) toda sentencia que tome un bloqueo exclusivo lleva `SET LOCAL lock_timeout = '2s'`: mejor que la migración falle y se reintente a que pare las búsquedas.

## Cómo se comprueba

El job `upgrade` de CI instala las dos versiones publicadas anteriores (N-1 y N-2), las puebla por la API con el proveedor sintético (jerarquía, origen de descubrimiento, cuentas sincronizadas dos veces, movimientos, usuarios y un agente con inventario), copia todas las tablas, migra con la imagen nueva y exige que:

- cada fila anterior siga igual en las columnas que conserva (salvo lo de `exceptions.txt`);
- la versión anterior se niegue a migrar y a arrancar con el esquema nuevo;
- la versión nueva sirva los mismos totales, usuarios y agentes, y sincronice.

En local, con dos imágenes ya construidas:

```sh
go run ./tools/upgradetest -from cloudminati:1.0.0 -to cloudminati:dev
```

`-keep` deja los contenedores para inspeccionarlos. Si el seed falla contra una versión antigua porque la API cambió, adaptarlo en `tools/upgradetest/seed.go` sin romper las versiones que siguen soportadas.
