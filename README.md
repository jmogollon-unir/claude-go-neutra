# TicketFlow

Plataforma de gestión de incidencias de soporte técnico para varias organizaciones, escrita en Go con `net/http`, `html/template` y SQLite en memoria.

Módulos implementados:

1. **Autenticación y sesiones**: registro, inicio y cierre de sesión, usuario autenticado y recuperación de contraseña, en API y panel web.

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
| `TICKETFLOW_COOKIE_SECURE` | `false` | Marca la cookie como `Secure`; actívalo si se sirve por HTTPS |
| `TICKETFLOW_MAIL_LOG` | `false` | Escribe los correos en el log. Solo para desarrollo: incluyen los códigos |

## Cuentas de prueba

Definidas en `fixtures/users.json`. Son datos ficticios con contraseñas públicas: no expongas a una red una instancia que las cargue.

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

## Panel web

| Ruta | Contenido |
|---|---|
| `/app/register` | Registro |
| `/app/login` | Inicio de sesión |
| `/app/forgot` | Solicitud del código de recuperación |
| `/app/reset` | Canje del código y nueva contraseña |
| `/app/` | Datos del usuario autenticado y cierre de sesión |

Para probar la recuperación a mano, arranca con `TICKETFLOW_MAIL_LOG=true` y copia el código del log.

## Reglas de autenticación

- El registro crea siempre un usuario `client` **sin organización**. Asignar organización y rol queda para la gestión de usuarios.
- El correo se normaliza a minúsculas y es único. La contraseña tiene entre 8 y 128 caracteres.
- Las contraseñas se derivan con PBKDF2-HMAC-SHA256 (600 000 iteraciones y sal aleatoria).
- Los tokens son 256 bits aleatorios; en la base de datos solo se guarda su SHA-256. Cada inicio de sesión crea uno independiente y el cierre revoca solo el usado.
- El código de recuperación tiene 8 caracteres, es de un solo uso y caduca. Pedir otro anula el anterior y 5 fallos lo invalidan. Se admite en minúsculas, con espacios o guiones.
- Cambiar la contraseña cierra todas las sesiones del usuario.
- Solicitar un código responde igual exista o no la cuenta. El registro sí indica si un correo ya está en uso.
- El panel usa cookie `HttpOnly` y `SameSite=Lax`, y rechaza envíos desde otros orígenes con `http.CrossOriginProtection`.

**Limitación conocida:** no hay límite de frecuencia en registro, inicio de sesión ni solicitud de códigos. Debe añadirse antes de exponer el servicio a Internet.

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
internal/fixtures/      carga de los datos de prueba
fixtures/               datos de prueba en JSON
```

Las dependencias van de `handlers` a `services` y de `services` a `repositories`.

El pool de `database/sql` se limita a **una conexión**, porque cada conexión a `:memory:` es una base de datos distinta. Las consultas se serializan y, dentro de una transacción, solo debe usarse `*sql.Tx` (usar `*sql.DB` produciría un interbloqueo).

## Dependencias

| Módulo | Motivo |
|---|---|
| `modernc.org/sqlite` | Driver de SQLite en Go puro: permite compilar sin CGO |

El resto de entradas de `go.mod` son dependencias indirectas del driver. Enrutado, plantillas, criptografía, protección CSRF y logs salen de la biblioteca estándar.

## Pruebas

```sh
CGO_ENABLED=0 go test ./...
go test -race ./...
go test -coverpkg=./internal/... ./...   # cobertura contando las pruebas de integración
```

Cada prueba usa su propia base en memoria y las del servicio controlan el reloj para verificar las caducidades. Las pruebas usan un coste de PBKDF2 reducido para ser rápidas.
