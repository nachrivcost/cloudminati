---
title: Configuración inicial
description: Qué ajustar tras instalar Cloudminati y antes de conectar cuentas, en orden, desde los usuarios y el SSO hasta la retención.
section: install
order: 3
alt: initial-setup
---

Esta guía empieza donde acaban [Instalar con Docker Compose](../instalar-compose/) e [Instalar en Kubernetes](../instalar-kubernetes/): la instancia arranca y ya existe el primer administrador. Todo se hace desde la interfaz, con un usuario administrador.

Solo los pasos 1 y 5 son necesarios para empezar. El resto se puede hacer más adelante.

## 1. Da acceso a tu equipo

En **Usuarios → Nuevo usuario**, indica el email, el nombre, el rol y una contraseña inicial de al menos 12 caracteres. Hay dos roles:

| Acción | Usuario | Administrador |
|---|---|---|
| Ver el inventario, buscar y consultar el histórico | Sí | Sí |
| Validar el acceso de una cuenta y sincronizarla | Sí | Sí |
| Asignar cuentas a un proyecto y moverlas entre proyectos | Sí | Sí |
| Poner valores de atributos, notas y enlaces | Sí | Sí |
| Crear clientes, proyectos, cuentas y conexiones | | Sí |
| Dar de alta y revocar agentes | | Sí |
| Gestionar usuarios, SSO, atributos, políticas y retención | | Sí |

Todos los usuarios ven todos los clientes: no hay permisos por cliente.

Cada persona cambia su contraseña en su menú, abajo a la izquierda. Para retirar el acceso a alguien, desactiva su usuario. **Cerrar sesiones** cierra las que tenga abiertas y revoca sus tokens para agentes de IA. Siempre tiene que quedar al menos un administrador activo.

## 2. Activa el inicio de sesión único (opcional)

Cloudminati admite cualquier proveedor de identidad compatible con OpenID Connect.

1. En el proveedor, registra una aplicación web con esta URL de redirección, con la dirección pública de tu instancia:

   ```text
   https://cloudminati.example.com/api/auth/oidc/callback
   ```

2. En **Usuarios → Inicio de sesión único (OIDC) → Configurar**, rellena:

   | Campo | Qué poner |
   |---|---|
   | Emisor (issuer) | La URL del proveedor. **Probar** comprueba que responde y que su configuración es válida. Tiene que ser HTTPS. |
   | Client ID y client secret | Los de la aplicación registrada. El secreto se guarda cifrado. Déjalo vacío si el cliente es público, solo con PKCE. |
   | URL pública de Cloudminati | La dirección que usan los navegadores, sin ruta. |
   | Scopes | Los que necesite tu proveedor para enviar el email y los grupos. `openid` se añade siempre. |
   | Claim de grupos | El campo del token con los grupos. Por defecto, `groups`. |
   | Grupos con rol Administrador y con rol Usuario | Los nombres o identificadores tal como los envía el proveedor. |
   | Usuarios que no están en ninguno de esos grupos | Si no entran o si entran como Usuario. |

3. Guarda y entra con el botón de SSO desde otra ventana, sin cerrar tu sesión de administrador.

El rol se recalcula en cada inicio de sesión a partir de los grupos. Un usuario nuevo se crea al entrar por primera vez. Si su email ya pertenece a un usuario local, el inicio de sesión se rechaza. También se rechaza si el proveedor indica que el email no está verificado.

Conserva un administrador local: puede entrar aunque el proveedor de identidad no responda.

### Google

1. En la consola de Google Cloud, abre **Google Auth Platform** y configura la aplicación. En **Público**, elige **Interno** si tu organización usa Google Workspace: solo podrán entrar sus cuentas. Con cuentas personales solo está disponible **Usuarios externos**, y mientras la aplicación esté en modo de prueba hay que añadir cada cuenta a los usuarios de prueba.
2. En **Clientes**, crea uno de tipo **Aplicación web** con la URL de redirección del primer paso.
3. En Cloudminati, usa el emisor `https://accounts.google.com` y deja los scopes por defecto.

Google no envía los grupos del usuario, así que el rol se decide con otro campo del token:

| Qué necesitas | Claim de grupos | Grupos |
|---|---|---|
| Elegir quién entra y quién administra | `email` | Los correos con rol Administrador y con rol Usuario, en minúsculas |
| Que entre todo un dominio de Workspace, como Usuario | `hd` | El dominio, por ejemplo `example.com`, con rol Usuario |

Si la aplicación es externa, elige que **no entren** los usuarios que no están en ninguno de los grupos. Con la otra opción podría entrar cualquier cuenta de Google. Para asignar roles por grupos de Google, usa Dex con su conector de Google.

### Dex

1. Añade un cliente en `staticClients` con la URL de redirección del primer paso en `redirectURIs`.
2. En Cloudminati, usa como emisor el valor de `issuer` de la configuración de Dex, escrito exactamente igual.
3. Añade `groups` a los scopes. Sin él, Dex no envía los grupos y se rechaza a quien dependa de ellos para entrar.

## 3. Añade los registries de imágenes de terceros (opcional)

Cloudminati escanea las imágenes de contenedor que usan los recursos para saber qué software llevan. Las de ECR y Artifact Registry de las cuentas vinculadas se leen con el rol de cada cuenta y no necesitan nada más.

Para las de un registry privado (Harbor, GitLab y similares), o para evitar los límites de descarga de Docker Hub, ve a **Conexiones → Registries de imágenes → Añadir credencial** e indica el nombre del host, el usuario y una contraseña o token de solo lectura. Se guarda cifrada y no se vuelve a mostrar.

Si el registry está en una red interna o solo responde por HTTP, hay que permitirlo además con una [variable](../variables/#escaneo-de-imágenes).

## 4. Revisa las políticas (opcional)

| Dónde | Qué decide | Por defecto |
|---|---|---|
| **Retención** | Cuántos días se conservan los recursos eliminados y los eventos de cambio | 90 y 365 días |
| **Certificados → Política** | Qué es un certificado débil y cuándo está próximo a caducar | RSA de menos de 2048 bits, firmas MD2, MD5 o SHA-1, y 30 días |
| **Certificados → Política TLS** | Qué configuración TLS de balanceadores y CDN es débil | Por debajo de TLS 1.2 o con una suite débil |
| **Agentes → Obsoleto tras** | Cuántas horas sin informes hacen obsoletos los datos de un agente | 24 horas |

Las políticas de certificados y TLS se aplican al consultar: cambiarlas no recalcula nada.

## 5. Crea los clientes y los proyectos

Toda cuenta cloud pertenece a un proyecto, y todo proyecto, a un cliente:

1. En **Clientes → Nuevo cliente**, crea el cliente.
2. Dentro del cliente, **Nuevo proyecto**. Es un proyecto de negocio («Tienda online», «Datos»), no un proyecto de Google Cloud.

Con nombres cortos y estables se busca mejor, porque los filtros `client:` y `project:` comparan el nombre completo.

## 6. Define tus atributos (opcional)

Los atributos recogen lo que la nube no sabe: el nivel de soporte de un cliente, si un recurso es un CMS, la fecha de renovación de un contrato. En **Atributos → Nuevo atributo** eliges el nombre, el tipo (sí/no, texto, número, fecha, lista de una opción o de varias) y a qué niveles se aplica.

El valor se pone después en la ficha de cada cliente, proyecto, cuenta o recurso, y se busca con `attr:`. El tipo no se puede cambiar una vez creado el atributo, y los valores no se heredan de un nivel a otro.

## Siguiente paso

Conecta las cuentas: [AWS](../conectar-aws/) o [Google Cloud](../conectar-gcp/). Antes de dar la instancia por terminada, deja programada la [copia de seguridad](../copias/) y guarda la [clave de cifrado](../clave-cifrado/) fuera de la máquina.
