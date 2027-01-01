---
title: Inventario criptográfico y CBOM
description: Qué claves y configuraciones TLS lee Cloudminati, cómo las clasifica frente a los ordenadores cuánticos y cómo exportar un CBOM en CycloneDX.
section: guides
order: 5
alt: cryptography
---

## Qué se recoge

Cloudminati lee la criptografía que las nubes exponen en sus APIs, con el mismo rol de solo lectura que el resto del inventario:

| Origen | Qué se guarda |
|---|---|
| AWS KMS y Cloud KMS de Google | Cada clave como un recurso de tipo `crypto_key`: algoritmo, tamaño, curva o conjunto de parámetros, uso, estado y si la gestiona el cliente o el proveedor. Nunca el material de la clave. |
| Balanceadores de AWS (ALB, NLB) | Cada listener HTTPS o TLS con su política de seguridad, las versiones de TLS y las suites que acepta y si ofrece intercambio de claves poscuántico. |
| CloudFront | La versión mínima de TLS de cada distribución, traducida con la tabla de protocolos de CloudFront. Una distribución con el certificado por defecto acepta TLS 1.0. |
| Balanceadores de Google Cloud | La política SSL de cada proxy HTTPS o SSL, o la de por defecto (TLS 1.0 en adelante) si no tiene. |
| Certificados | Los [certificados](../sintaxis-busqueda/#certificados-tls) que ya están en el inventario, con sus algoritmos de clave y de firma. |

No analiza el código de las aplicaciones ni el TLS que termina una aplicación por su cuenta: solo lo que configura la nube.

## Claves vulnerables a la computación cuántica

Un ordenador cuántico suficientemente grande rompería la criptografía RSA y la de curvas elípticas, así que toda clave RSA, EC, Ed25519 o SM2 cuenta como vulnerable. Las claves simétricas (AES, HMAC) y los algoritmos poscuánticos (ML-DSA, ML-KEM, SLH-DSA) cuentan como resistentes. En TLS, Cloudminati anota si TLS 1.3 ofrece un intercambio de claves poscuántico híbrido (por ejemplo `X25519MLKEM768`), que impide que el tráfico de hoy se grabe ahora y se descifre más adelante.

El resumen de cada cliente, proyecto y cuenta muestra las claves de KMS, las vulnerables, los endpoints TLS, los débiles y los que no tienen intercambio poscuántico. Cada cifra abre la búsqueda correspondiente: `key:quantum-vulnerable`, `tls:weak`, `tls:no-pq` y el resto están en la [guía de búsqueda](../sintaxis-busqueda/#claves-y-tls).

## Política TLS

Un listener es débil si acepta una versión de TLS anterior al mínimo de la política (TLS 1.2 por defecto) o una suite cuyo nombre contiene una parte débil (por defecto RC4, DES, 3DES, NULL, EXPORT y anon). Un administrador la cambia en «Política TLS», en la página «Certificados». Como la política de certificados, se aplica al consultar: cambiarla no recalcula nada y no genera avisos.

## Exportar el CBOM

Un CBOM (Cryptography Bill of Materials) enumera los activos criptográficos de un sistema en un formato estándar. «Descargar CBOM», en el bloque «Criptografía» de cada resumen, descarga el de ese ámbito en CycloneDX 1.7 JSON. Contiene:

- un componente por algoritmo distinto, con el nombre del registro de CycloneDX, la primitiva, la curva, el nivel de seguridad clásico y el nivel de seguridad cuántica del NIST;
- una clave por clave de KMS y un certificado por huella, enlazados con sus algoritmos;
- un componente de protocolo por política TLS y versión, con sus suites, sus identificadores IANA y los grupos poscuánticos que documenta cada proveedor;
- en `evidence.occurrences` de cada activo, el ARN o el self link de cada recurso donde aparece, con su cliente, proyecto y cuenta.

El mismo fichero sale de la API y de la herramienta `get_cbom` del [endpoint MCP](../agentes-ia/):

```bash
curl -b cookies.txt "https://cloudminati.example.com/api/cbom?client_id=12" -o cbom.cdx.json
```

Sin `client_id`, `project_id` ni `account_id` cubre toda la instancia. Los recursos eliminados no aparecen.

## Permisos y coste

Leer las claves y las políticas TLS necesita los permisos de [Conectar cuentas de AWS](../conectar-aws/) y [Conectar proyectos de GCP](../conectar-gcp/). Una cuenta con el rol anterior sigue sincronizando: el TLS aparece como no disponible y la ficha de la cuenta avisa de que el rol está desactualizado hasta que se actualice.

Las lecturas de KMS pasan por la política de la clave además de por IAM. Una clave cuya política no delega en IAM aparece sin sus metadatos y la sincronización no falla. AWS factura las peticiones a KMS por encima de un nivel gratuito de 20.000 al mes por cuenta, compartido con las cargas de la propia cuenta; Cloudminati hace aproximadamente una petición por región y sincronización, más dos por cada clave gestionada por el cliente. Es una estimación, no una medida.
