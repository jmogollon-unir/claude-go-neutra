# TicketFlow

Plataforma de gestión de incidencias de soporte técnico para varias organizaciones, escrita en Go con `net/http`, `html/template` y SQLite en memoria.

Módulos implementados:

1. **Autenticación y sesiones**: registro, inicio y cierre de sesión, usuario autenticado y recuperación de contraseña, en API y panel web.
2. **Organizaciones, usuarios y roles**: alta, consulta y desactivación de organizaciones; invitación, cambio de rol, desactivación y reactivación de usuarios.
3. **Gestión de tickets**: alta, consulta, edición, estado, asignación y borrado, con búsqueda, filtros, ordenación, paginación y recuento por estado.
4. **Reportes y exportación**: tickets en CSV, PDF y ZIP, e informe mensual por agente.
5. **Auditoría, logs y notificaciones**: registro de acciones, log estructurado y avisos por correo.

## Requisitos y arranque

Solo hace falta Go 1.27.5. No se usa CGO ni ningún servicio externo.

```sh
CGO_ENABLED=0 go run ./cmd/ticketflow
```

El panel queda en <http://127.0.0.1:8080/app/> y la API en `http://127.0.0.1:8080/api/v1`.

La base de datos vive en memoria: se crea y se carga desde `fixtures/` en cada arranque, y **todos los cambios se pierden al parar**.

Hay que ejecutar el programa desde la raíz del repositorio o indicar `TICKETFLOW_FIXTURES_DIR`.

## Configuración

| Variable | Por defecto | Descripción |
|---|---|---|
| `TICKETFLOW_ADDR` | `127.0.0.1:8080` | Dirección de escucha |
| `TICKETFLOW_FIXTURES_DIR` | `fixtures` | Carpeta con los datos de prueba |
| `TICKETFLOW_TOKEN_TTL` | `8h` | Vida de los tokens de acceso |
| `TICKETFLOW_RESET_CODE_TTL` | `15m` | Vida de los códigos de recuperación |
| `TICKETFLOW_INVITE_TTL` | `72h` | Vida de las invitaciones |
| `TICKETFLOW_BASE_URL` | según `TICKETFLOW_ADDR` | Dirección pública de los enlaces enviados por correo, p. ej. `https://soporte.example` |
| `TICKETFLOW_COOKIE_SECURE` | `false` | Marca la cookie como `Secure`; actívalo si se sirve por HTTPS |
| `TICKETFLOW_LOG_FORMAT` | `json` | Formato del log: `json` o `text` |
| `TICKETFLOW_LOG_LEVEL` | `info` | `debug`, `info`, `warn` o `error` |
| `TICKETFLOW_MAIL_LOG` | `false` | Escribe los correos en el log. Solo para desarrollo: incluyen códigos y enlaces de invitación. Requiere nivel `info` o `debug` |

## Datos de prueba

`fixtures/` contiene `organizations.json`, `users.json` y `tickets.json` (12 tickets entre las dos organizaciones). Las cuentas están en `users.json`. Son datos ficticios con contraseñas públicas: no expongas a una red una instancia que las cargue.

| Correo | Contraseña | Rol | Organización |
|---|---|---|---|
| `admin@ticketflow.example` | `Demo-Admin-2026` | `global_admin` | — |
| `admin@acme.example` | `Demo-OrgAdmin-2026` | `org_admin` | Acme Logística |
| `agente@acme.example` | `Demo-Agente-2026` | `agent` | Acme Logística |
| `cliente@acme.example` | `Demo-Cliente-2026` | `client` | Acme Logística |
| `admin@globex.example` | `Demo-OrgAdmin-2026` | `org_admin` | Globex Salud |
| `agente@globex.example` | `Demo-Agente-2026` | `agent` | Globex Salud |
| `cliente@globex.example` | `Demo-Cliente-2026` | `client` | Globex Salud |

## API

Los cuerpos son JSON (`Content-Type: application/json`, máximo 64 KiB, sin campos desconocidos). Las rutas protegidas exigen `Authorization: Bearer <token>`.

| Método y ruta (bajo `/api/v1`) | Cuerpo | Éxito | Errores propios |
|---|---|---|---|
| `POST /auth/register` | `email`, `name`, `password` | 201, usuario | 409 `email_taken`, 422 `validation_error` |
| `POST /auth/login` | `email`, `password` | 200, token | 401 `invalid_credentials` |
| `POST /auth/logout` (protegida) | — | 204 | 401 `unauthenticated` |
| `GET /auth/me` (protegida) | — | 200, usuario | 401 `unauthenticated` |
| `POST /auth/password/forgot` | `email` | 202 | 422 `validation_error` |
| `POST /auth/password/reset` | `email`, `code`, `password` | 204 | 400 `invalid_code`, 422 `validation_error` |

Las operaciones con cuerpo pueden responder además 400 `invalid_json`, 413 `body_too_large` o 415 `unsupported_media_type`. Las rutas o métodos inexistentes devuelven el 404 o 405 en texto plano de `net/http`.

Formato de error:

```json
{"error": {"code": "validation_error", "message": "Revisa los campos indicados.",
           "fields": {"password": "La contraseña debe tener entre 8 y 128 caracteres."}}}
```

Ejemplo:

```sh
curl -s http://127.0.0.1:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"agente@acme.example","password":"Demo-Agente-2026"}'
```

```json
{"access_token": "…", "token_type": "Bearer", "expires_at": "…", "user": {"id": 3, "role": "agent", "…": "…"}}
```

### Organizaciones y usuarios

Todas las rutas están protegidas salvo la de aceptar una invitación.

| Método y ruta (bajo `/api/v1`) | Quién | Cuerpo | Éxito |
|---|---|---|---|
| `GET /organizations` | global | — | 200, `{"organizations": [...]}` |
| `POST /organizations` | global | `name` | 201, organización |
| `GET /organizations/{orgID}` | global | — | 200, organización |
| `POST /organizations/{orgID}/deactivate` | global | — | 200, organización |
| `GET /organizations/{orgID}/users` | global, admin. de la org. | — | 200, `{"users": [...]}` |
| `POST /organizations/{orgID}/invitations` | global, admin. de la org. | `email`, `role` | 201, invitación (sin token) |
| `POST /invitations/accept` | pública | `token`, `name`, `password` | 201, usuario |
| `PUT /organizations/{orgID}/users/{userID}/role` | global, admin. de la org. | `role` | 200, usuario |
| `POST /organizations/{orgID}/users/{userID}/deactivate` | global, admin. de la org. | — | 200, usuario |
| `POST /organizations/{orgID}/users/{userID}/reactivate` | global, admin. de la org. | — | 200, usuario |

| Estado | Código | Cuándo |
|---|---|---|
| 400 | `invalid_invitation` | Invitación inexistente, usada, sustituida o caducada |
| 403 | `forbidden` | El rol o la organización del usuario no lo permiten |
| 404 | `not_found` | La organización o el usuario no existen, o el usuario es de otra organización |
| 409 | `organization_exists` | Nombre repetido (sin distinguir mayúsculas ASCII) |
| 409 | `organization_inactive` | Cambio sobre una organización desactivada |
| 409 | `account_exists` | El correo invitado ya tiene una cuenta que no se puede incorporar |
| 409 | `self_modification` | Intento de cambiar el propio rol o desactivarse |
| 422 | `validation_error` | Datos no válidos, incluido un rol no asignable |

Ejemplo:

```sh
curl -s http://127.0.0.1:8080/api/v1/organizations/1/invitations \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"email":"nueva@acme.example","role":"agent"}'
```

## Roles y permisos

| Operación | `global_admin` | `org_admin` | `agent` | `client` |
|---|---|---|---|---|
| Crear, consultar y desactivar organizaciones | Sí | No | No | No |
| Listar, invitar, cambiar rol, desactivar y reactivar usuarios | En todas | En la suya | No | No |

- Dentro de una organización se asignan `org_admin`, `agent` y `client`. **`global_admin` no se puede conceder** por API ni panel; solo existe a través de las fixtures.
- Nadie puede cambiar su propio rol ni desactivarse, así que un administrador no se queda fuera por error.
- Los cambios de rol se aplican en la siguiente petición. Los permisos se vuelven a comprobar en la transacción que escribe.

### Invitaciones

- El enlace es de un solo uso y caduca. Abrirlo no lo consume; lo consume el envío del formulario.
- Volver a invitar el mismo correo a la misma organización anula el enlace anterior.
- Deja de valer si se desactiva la organización o si quien invitó pierde el permiso.
- Se puede invitar un correo sin cuenta o el de un cliente registrado **sin organización**. En ese caso la cuenta se incorpora con el nombre y la contraseña indicados al aceptar y se cierran sus sesiones, porque el registro no verifica la propiedad del correo.
- Cualquier otra cuenta existente da `account_exists`: un usuario pertenece como máximo a una organización.

### Desactivación

- Un **usuario** desactivado no puede iniciar sesión ni recuperar la contraseña, y sus sesiones y códigos se eliminan. Al reactivarlo debe volver a entrar.
- Una **organización** desactivada produce el mismo efecto en todos sus usuarios, anula sus invitaciones y no admite cambios. No hay operación para reactivarla.

## Tickets

### Endpoints

Todos exigen token.

| Método y ruta (bajo `/api/v1`) | Cuerpo | Éxito |
|---|---|---|
| `POST /tickets` | `title`, `description`, `category`; opcionales `priority`, `tags`, `organization_id` | 201, ticket |
| `GET /tickets` | — | 200, página de tickets |
| `GET /tickets/counts` | — | 200, recuento por estado |
| `GET /tickets/{id}` | — | 200, ticket |
| `PATCH /tickets/{id}` | alguno de `title`, `description`, `priority`, `category`, `tags` | 200, ticket |
| `PUT /tickets/{id}/status` | `status` | 200, ticket |
| `PUT /tickets/{id}/assignee` | `assignee_id` (número, o `null` para desasignar) | 200, ticket |
| `DELETE /tickets/{id}` | — | 204 |

Errores propios: 404 `not_found` (no existe o no es visible), 403 `forbidden`, 409 `ticket_closed`, 409 `organization_inactive`, 422 `validation_error` y 400 `invalid_query`.

### Valores y límites

| Campo | Valores |
|---|---|
| `priority` | `low`, `medium` (por defecto), `high`, `urgent` |
| `status` | `open` (inicial), `in_progress`, `on_hold`, `resolved`, `closed` |
| `title` | 1 a 200 caracteres, una línea |
| `description` | 1 a 5000 caracteres |
| `category` | Texto libre, 1 a 50 caracteres; se guarda en minúsculas |
| `tags` | Hasta 10, de 30 caracteres como máximo, sin comas; en minúsculas y sin repetidos |

### Listado: búsqueda, filtros, orden y paginación

Todos los parámetros son opcionales y los filtros se combinan con **Y**.

| Parámetro | Descripción |
|---|---|
| `q` | Palabras que deben aparecer **todas** en el título o la descripción. No distingue mayúsculas ni tildes. Máximo 10 palabras y 200 caracteres |
| `status`, `priority`, `category`, `tag` | Coincidencia exacta |
| `assignee` | Identificador del agente, o `none` para los tickets sin asignar |
| `organization_id` | Útil para el administrador global; nunca amplía lo visible |
| `created_from`, `created_to` | `AAAA-MM-DD` (días completos en UTC) o RFC 3339. Ambos extremos incluidos |
| `sort` | `created_at` (por defecto), `updated_at`, `id`, `title`, `description`, `priority`, `status`, `category`, `tags`, `organization`, `creator`, `assignee` |
| `dir` | `asc` o `desc` (por defecto) |
| `page`, `per_page` | Desde 1; `per_page` es 20 por defecto y 100 como máximo |

`priority` y `status` se ordenan por urgencia y por flujo de trabajo, no alfabéticamente. Los tickets sin agente o sin etiquetas quedan al final.

Los parámetros vacíos se ignoran. Los desconocidos, repetidos o no válidos devuelven 422, para que una errata no produzca en silencio un listado sin filtrar. `sort` solo admite los campos de la lista: el texto del cliente nunca llega a la consulta SQL.

`GET /tickets/counts` admite los mismos filtros (no `sort`, `dir`, `page` ni `per_page`).

```sh
curl -s "http://127.0.0.1:8080/api/v1/tickets?q=impresora&status=open&sort=priority&dir=desc" \
  -H "Authorization: Bearer $TOKEN"
```

```json
{"tickets": [{"id": 1, "title": "…", "…": "…"}], "page": 1, "per_page": 20, "total": 1, "total_pages": 1}
```

```json
{"counts": {"open": 3, "in_progress": 2, "on_hold": 1, "resolved": 1, "closed": 1}, "total": 8}
```

### Permisos

| Operación | `global_admin` | `org_admin` | `agent` | `client` |
|---|---|---|---|---|
| Ver, listar y contar | Todos | De su organización | De su organización | Solo los que creó |
| Crear | En cualquier organización (indicándola) | En la suya | En la suya | En la suya |
| Editar contenido | Sí | Sí | Sí | Los suyos, si no están cerrados |
| Cambiar estado y asignar | Sí | Sí | Sí | No |
| Eliminar | Sí | Sí | No | No |

- Un cliente registrado sin organización no ve ni puede crear tickets.
- Se permite cualquier cambio entre estados, incluida la reapertura.
- Solo se puede asignar a un **agente activo** de la organización del ticket.
- Si un agente se desactiva o cambia de rol, sus tickets que no estén resueltos ni cerrados quedan sin asignar.
- En una organización desactivada los tickets solo se pueden consultar.
- El borrado es definitivo.
- En la API gana la última escritura. El panel, en cambio, rechaza guardar si el ticket cambió desde que se abrió.

## Reportes y exportación

| Método y ruta (bajo `/api/v1`) | Parámetros | Respuesta |
|---|---|---|
| `GET /tickets/export` | `format`; opcionales `filename`, filtros del listado, `sort`, `dir` | Archivo |
| `GET /reports/monthly` | opcionales `month`, `organization_id` | JSON |
| `GET /reports/monthly/export` | `format`; opcionales `filename`, `month`, `organization_id` | Archivo |

Todos exigen token. Los parámetros desconocidos, repetidos o no válidos devuelven 422.

```sh
curl -sOJ "http://127.0.0.1:8080/api/v1/tickets/export?format=zip&filename=abiertos&status=open" \
  -H "Authorization: Bearer $TOKEN"
```

### Formatos

| `format` | Contenido |
|---|---|
| `csv` | Todos los datos. UTF-8 con BOM (para Excel), separado por comas y con fin de línea CRLF |
| `pdf` | Tickets: número, título, estado, prioridad y fecha de creación. Informe: la tabla mensual con totales |
| `zip` | El CSV y el PDF anteriores. Los nombres internos son fijos (`tickets.*` o `resumen-AAAA-MM.*`) |

- **Mismas reglas que el listado:** búsqueda, filtros, orden y visibilidad. No hay paginación: se exporta todo lo que cumple los criterios.
- **Límite:** 5000 tickets. Si hay más, se devuelve 422 en vez de un archivo incompleto.
- **Nombre de salida:** `filename` admite hasta 100 letras, cifras, espacios, puntos, guiones y guiones bajos, sin empezar por punto. La extensión se añade sola. Sin él se usa `tickets-AAAA-MM-DD` o `resumen-AAAA-MM`.
- **Fórmulas en CSV:** las celdas que empiezan por `=`, `+`, `-`, `@`, tabulador o salto de línea llevan delante un apóstrofo para que la hoja de cálculo no las ejecute.
- **Caracteres en PDF:** se usan las fuentes básicas (cp1252), que cubren el español. Emojis y alfabetos no latinos salen como `.`; el CSV los conserva.

### Informe mensual por agente

Para el mes `AAAA-MM` en UTC (por defecto, el actual):

- **Abiertos:** tickets **creados** en el mes, sea cual sea su estado actual.
- **Cerrados:** tickets en estado `closed` cuya fecha de cierre cae en el mes. `resolved` no cuenta como cerrado, y reabrir un ticket lo quita del recuento.
- Ambos se atribuyen al **agente asignado ahora**, no al que lo estaba entonces. Los tickets sin agente van en la fila «Sin asignar».

```json
{"month": "2026-11", "total_opened": 3, "total_closed": 1,
 "rows": [{"organization_id": 1, "organization_name": "Acme Logística",
           "agent_id": 3, "agent_name": "Carlos Medina", "opened": 3, "closed": 1}]}
```

| Rol | Alcance de exportaciones e informe |
|---|---|
| `global_admin` | Todas las organizaciones |
| `org_admin`, `agent` | Su organización; el informe incluye a los agentes activos aunque no tengan actividad |
| `client` | Solo sus tickets; el informe muestra únicamente a los agentes que los atienden |

## Auditoría

`GET /api/v1/audit` y la página `/app/audit`, solo para administradores: el global ve todo y el de organización, lo relativo a la suya (incluido lo que haga en ella el administrador global).

| Parámetro | Descripción |
|---|---|
| `action` | Una de las acciones de la tabla siguiente |
| `user_id`, `user_email` | Quién actuó |
| `entity_type`, `entity_id` | Sobre qué: `user`, `organization` o `ticket` |
| `organization_id` | Organización; nunca amplía lo visible |
| `from`, `to` | `AAAA-MM-DD` o RFC 3339, extremos incluidos |
| `page`, `per_page` | Como en los tickets. Orden: de la más reciente a la más antigua |

| Acciones | Datos guardados |
|---|---|
| `auth.register`, `auth.login`, `auth.logout`, `auth.password_reset_requested`, `auth.password_reset` | Correo y rol en el registro |
| `auth.login_failed` | Correo intentado, solo si tiene forma de correo |
| `organization.create`, `organization.deactivate` | Nombre al crear |
| `user.invite`, `user.invitation_accepted`, `user.role_change`, `user.deactivate`, `user.reactivate` | Correo y, si procede, rol anterior y nuevo |
| `ticket.create`, `ticket.delete` | Copia del ticket |
| `ticket.update`, `ticket.status_change`, `ticket.assign` | Valor anterior y nuevo de cada campo |
| `export.tickets`, `export.monthly_report` | Formato, nombre, filtros y número de filas |

```json
{"id": 12, "at": "2026-12-09T21:39:55.66Z", "user_id": 2, "user_email": "admin@acme.example",
 "organization_id": 1, "action": "ticket.status_change", "entity_type": "ticket", "entity_id": 1,
 "data": {"status": {"from": "open", "to": "in_progress"}}, "request_id": "GLZM7…"}
```

- La entrada se guarda **en la misma transacción** que el cambio: si no se puede auditar, el cambio no se hace. Una exportación que no se pueda auditar no se entrega.
- El registro es de solo inserción (lo impiden disparadores de la base de datos) y nunca contiene contraseñas, tokens ni códigos.
- No se audita lo que no cambia nada, ni las consultas, ni la carga de fixtures.
- Como el resto de datos, **se pierde al parar la aplicación**.

## Log de la aplicación

Salida estructurada con `log/slog` por la salida de error, en JSON por defecto. Cada petición produce un registro con método, ruta, estado, duración, usuario y `request_id`. Ese identificador se devuelve en la cabecera `X-Request-ID` y aparece en las entradas de auditoría. No se registran cuerpos, cadenas de consulta ni cabeceras.

```json
{"time":"…","level":"INFO","msg":"petición","method":"PUT","path":"/api/v1/tickets/1/status","status":200,"duration_ms":0,"user_id":2,"request_id":"GLZM7…"}
```

## Notificaciones

| Cuándo | Quién recibe el correo |
|---|---|
| Se asigna un ticket | El nuevo agente |
| Cambia el estado | Quien creó el ticket y el agente asignado |
| Se invita a un usuario | La persona invitada |

- Nadie recibe aviso de sus propias acciones. Tampoco quien esté desactivado o ya no pueda ver el ticket.
- Dejar un ticket sin asignar no genera aviso.
- `GET /api/v1/notifications` (con `page` y `per_page`) lista las **propias**. El enlace de invitación nunca se incluye. Quien es invitado ve ese aviso en su lista después de aceptar, que es cuando demuestra que el correo es suyo.
- Los correos se envían tras confirmar el cambio. Si el envío de un aviso de ticket falla, el cambio se conserva, se registra el error y la notificación queda con `delivered: false`; no hay reintentos. Si falla el de una invitación, la operación devuelve error y se puede repetir.

## Panel web

| Ruta | Contenido |
|---|---|
| `/app/register` | Registro |
| `/app/login` | Inicio de sesión |
| `/app/forgot` | Solicitud del código de recuperación |
| `/app/reset` | Canje del código y nueva contraseña |
| `/app/` | Datos del usuario autenticado y cierre de sesión |
| `/app/users` | Lista de usuarios y formulario de invitación (el administrador global elige la organización) |
| `/app/invitations/accept` | Aceptación de una invitación desde el enlace del correo |
| `/app/tickets` | Lista de tickets con búsqueda, filtros, orden y paginación |
| `/app/tickets/new` | Alta de un ticket |
| `/app/tickets/{id}` | Consulta y edición; el personal cambia además estado y agente |
| `/app/export` | Exportación de tickets y del informe mensual, eligiendo formato y nombre |
| `/app/audit` | Registro de auditoría con filtros (solo administradores) |

Para probar la recuperación o las invitaciones a mano, arranca con `TICKETFLOW_MAIL_LOG=true` y copia del log el código o el enlace.

En la gestión de usuarios, el panel permite listar e invitar. El borrado de tickets, el cambio de rol, la desactivación y la gestión de organizaciones están disponibles en la API.

## Reglas de autenticación

- El registro crea siempre un usuario `client` **sin organización**. Se incorpora a una mediante una invitación.
- El correo se normaliza a minúsculas y es único. La contraseña tiene entre 8 y 128 caracteres.
- Las contraseñas se derivan con PBKDF2-HMAC-SHA256 (600 000 iteraciones y sal aleatoria).
- Los tokens son 256 bits aleatorios; en la base de datos solo se guarda su SHA-256. Cada inicio de sesión crea uno independiente y el cierre revoca solo el usado.
- El código de recuperación tiene 8 caracteres, es de un solo uso y caduca. Pedir otro anula el anterior y 5 fallos lo invalidan. Se admite en minúsculas, con espacios o guiones.
- Cambiar la contraseña cierra todas las sesiones del usuario.
- Solicitar un código responde igual exista o no la cuenta. El registro sí indica si un correo ya está en uso.
- El panel usa cookie `HttpOnly` y `SameSite=Lax`, y rechaza envíos desde otros orígenes con `http.CrossOriginProtection`.

**Limitación conocida:** no hay límite de frecuencia en registro, inicio de sesión, solicitud de códigos, envío de invitaciones ni exportaciones. Las peticiones anónimas, además, añaden datos en memoria (cuentas y auditoría). Debe añadirse antes de exponer el servicio a Internet.

## Arquitectura

```
cmd/ticketflow/         arranque y apagado ordenado del servidor
internal/app/           ensamblado de las capas y pruebas de integración
internal/config/        variables de entorno
internal/handlers/      API REST, panel web y middleware
internal/services/      reglas de negocio
internal/repositories/  SQL y esquema (schema.sql)
internal/models/        entidades del dominio
internal/templates/     plantillas HTML y CSS embebidos
internal/mail/          interfaz de envío e implementación en memoria
internal/export/        generación de CSV, PDF y ZIP
internal/logging/       log estructurado
internal/fixtures/      carga de los datos de prueba
fixtures/               datos de prueba en JSON
```

Las dependencias van de `handlers` a `services` y de `services` a `repositories`.

El pool de `database/sql` se limita a **una conexión**, porque cada conexión a `:memory:` es una base de datos distinta. Las consultas se serializan y, dentro de una transacción, solo debe usarse `*sql.Tx` (usar `*sql.DB` produciría un interbloqueo).

## Dependencias

| Módulo | Motivo |
|---|---|
| `modernc.org/sqlite` | Driver de SQLite en Go puro: permite compilar sin CGO |
| `codeberg.org/go-pdf/fpdf` | Generación de PDF en Go puro, con fuentes incluidas y sin dependencias adicionales. Es la continuación mantenida de `github.com/go-pdf/fpdf` |

El resto de entradas de `go.mod` son dependencias indirectas del driver. CSV, ZIP, enrutado, plantillas, criptografía, protección CSRF y logs salen de la biblioteca estándar.

## Pruebas

```sh
CGO_ENABLED=0 go test ./...
go test -race ./...
go test -coverpkg=./internal/... ./...   # cobertura contando las pruebas de integración
```

Cada prueba usa su propia base en memoria y las del servicio controlan el reloj para verificar las caducidades. Las pruebas usan un coste de PBKDF2 reducido para ser rápidas.
