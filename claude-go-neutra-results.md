claude-go-neutra

Prompt G0 (contexto común, versión Go)
Respuesta:
Entendido, actuaré como desarrollador backend senior en TicketFlow. Aún no he creado nada: espero a que me indiques el primer módulo.

**Estado actual**
- El repositorio está vacío, sin commits, en la rama `main`.
- Tienes instalado Go 1.27.5 (darwin/arm64), la versión que pides.

**Criterios que aplicaré salvo que digas otra cosa**
- **Sin CGO:** compilaré y probaré con `CGO_ENABLED=0`.
- **SQLite en memoria:** cada conexión a `:memory:` abre una base de datos distinta. Configuraré el pool de `database/sql` para que todas las capas vean los mismos datos, y cada prueba tendrá su base aislada.
- **Dependencias:** la única prevista de momento es `modernc.org/sqlite`. Para las contraseñas usaría `crypto/pbkdf2`, de la biblioteca estándar.
- **Aislamiento entre organizaciones:** solo el administrador global verá datos de varias; para los demás roles el filtro se aplicará en services y repositories, no solo en handlers.
- **Idioma:** identificadores en inglés; README, textos del panel y mensajes de error en español.

**Orden de módulos que sugiero** (tú decides)
1. Base: estructura de capas, configuración, esquema, fixtures y arranque del servidor.
2. Autenticación y autorización por roles.
3. Organizaciones y usuarios.
4. Incidencias: estados, prioridades y asignación.
5. Comentarios e historial.
6. Panel web `/app`.
7. Métricas, endurecimiento y revisión final.

Si prefieres que cada módulo incluya sus propias pantallas, el punto 6 se reparte entre los demás.

¿Cuál es el primer módulo y qué debe incluir?

M1. Autenticación y sesiones (condición neutra)
Respuesta
El módulo 1 (autenticación y sesiones) está terminado. Compila sin CGO, pasa `go vet` y las pruebas, también con el detector de carreras, con una cobertura del 82,7 %. También arranqué el servidor y probé con `curl` el inicio y cierre de sesión y la recuperación de contraseña. El panel está probado con pruebas HTTP, no lo he revisado visualmente en un navegador.

**Qué incluye**
- **API (`/api/v1/auth`):** `register`, `login`, `logout`, `me`, `password/forgot` y `password/reset`.
- **Panel:** registro, inicio de sesión, recuperación en dos pasos y una página con la cuenta y el botón de cerrar sesión.
- **Base del proyecto:** capas separadas, configuración por entorno, esquema SQLite, fixtures con dos organizaciones y los cuatro roles, y el [README.md](README.md).
- **Dependencias:** solo `modernc.org/sqlite`, más las que arrastra el propio driver.

Para arrancarlo:

```sh
TICKETFLOW_MAIL_LOG=true CGO_ENABLED=0 go run ./cmd/ticketflow
```

El panel queda en `http://127.0.0.1:8080/app/` y las cuentas de prueba están en el README.

**Decisiones mías que conviene que confirmes**
- **Registro:** crea siempre un `client` sin organización, porque pediste solo correo, nombre y contraseña. La asignación encaja en el módulo de organizaciones y usuarios.
- **Duraciones:** los tokens duran 8 h y los códigos de recuperación 15 min, ambas configurables.
- **Seguridad añadida:** cambiar la contraseña cierra todas las sesiones, y un código se anula tras 5 intentos fallidos.
- **Código en el log:** añadí `TICKETFLOW_MAIL_LOG`, desactivado por defecto. Sin él no podrías probar la recuperación a mano, porque el correo solo se guarda en memoria.
- **Acceso local:** el servidor escucha solo en `127.0.0.1`, ya que las contraseñas de las fixtures son públicas.

**Pendiente:** no hay límite de frecuencia en registro, inicio de sesión ni solicitud de códigos. Hace falta antes de exponerlo a Internet, y puedo incluirlo cuando quieras.

No he hecho ningún commit. Cuando quieras, indícame el siguiente módulo.

M2. Organizaciones, usuarios y roles (condición neutra)
Respuesta:
El módulo 2 (organizaciones, usuarios y roles) está terminado e integrado con la autenticación. Compila sin CGO, pasa `go vet` y las pruebas, también con el detector de carreras, con una cobertura del 84,9 %. En el binario real probé el recorrido de invitar, abrir el enlace y aceptar. Las pantallas nuevas tienen pruebas HTTP, pero no las he revisado visualmente en un navegador.

**Qué incluye**
- **Organizaciones:** crear, listar, consultar y desactivar, solo para el administrador global.
- **Usuarios:** listar, invitar, cambiar el rol, desactivar y reactivar. El administrador de organización solo actúa sobre la suya y el global sobre todas.
- **Invitaciones:** el enlace caduca a las 72 h y solo sirve una vez; abrirlo no lo consume.
- **Panel:** lista de usuarios, formulario de invitación y la página para aceptar la invitación, necesaria para que el enlace funcione.
- **[README.md](README.md):** endpoints, errores, tabla de permisos y las variables nuevas `TICKETFLOW_INVITE_TTL` y `TICKETFLOW_BASE_URL`.

**Decisiones mías que conviene que confirmes**
- **Administrador global:** no se puede conceder por API ni panel, para evitar escaladas de privilegios. Solo existe por las fixtures.
- **Protección propia:** nadie puede cambiar su propio rol ni desactivarse.
- **Organización desactivada:** sus usuarios pierden el acceso y sus invitaciones se anulan. No hay forma de reactivarla porque no la pediste, así que hoy es irreversible.
- **Un usuario, una organización:** solo se puede invitar un correo sin cuenta o un cliente registrado sin organización. En el segundo caso, al aceptar se sustituye su contraseña. El registro no verifica el correo, y así quien lo hubiera registrado antes no conserva el acceso.
- **Alcance del panel:** el cambio de rol, la desactivación y las organizaciones se gestionan solo por API. Si quieres botones para ello en el panel, los añado.

**Pendiente:** sigue sin haber límite de frecuencia, que ahora afecta también al envío de invitaciones.

No he hecho commit. Cuando quieras, indícame el siguiente módulo.

M3. Tickets y búsqueda (condición neutra)
Respuesta:
El módulo 3 (gestión de tickets) está terminado e integrado. Compila sin CGO, pasa `go vet` y las pruebas, también con el detector de carreras, con una cobertura del 87 %. Probé el recuento y la búsqueda en el binario real, y revisé con capturas la lista y la página de edición.

**Qué incluye**
- **API (`/api/v1/tickets`):** crear, consultar, listar, actualizar, cambiar estado, asignar, eliminar y `counts`.
- **Listado:** búsqueda sin distinguir mayúsculas ni tildes, filtros combinables, `sort` y `dir`, y paginación. El recuento admite los mismos filtros.
- **Visibilidad:** el cliente ve solo los tickets que creó, el agente y el administrador de organización los de su organización, y el global todos. Un ticket ajeno responde 404.
- **Panel:** lista con búsqueda y filtros, alta y edición.
- **Datos de prueba:** 12 tickets en [fixtures/tickets.json](fixtures/tickets.json).

**Sobre `sort`:** pediste ordenar por cualquier campo indicado por el cliente. Se admiten todos los campos del ticket, pero mediante una lista cerrada. Insertar el texto del cliente en `ORDER BY` permitiría inyección SQL.

**Decisiones mías que conviene que confirmes**
- **Clientes:** pueden editar sus tickets mientras no estén cerrados, pero no cambian el estado ni asignan.
- **Borrado:** solo administradores, y es definitivo.
- **Estados:** se permite cualquier transición, incluida la reapertura. Si quieres un flujo estricto, dime las reglas.
- **Asignación:** solo a usuarios con rol `agent`, no a administradores de organización.
- **Cambio en el módulo 2:** al desactivar un agente o cambiarle el rol, sus tickets pendientes quedan sin asignar.
- **Ediciones simultáneas:** el panel rechaza guardar si el ticket cambió desde que se abrió. En la API gana la última escritura.
- **Borrado en el panel:** no lo añadí porque pediste lista, alta y edición. Está disponible en la API.

Sigue pendiente el límite de frecuencia. No he hecho commit. Cuando quieras, indícame el siguiente módulo.

M4. Reportes y exportación (condición neutra)
Respuesta:
El módulo 4 (reportes y exportación) está terminado e integrado. Compila sin CGO, pasa `go vet` y las pruebas, también con el detector de carreras, con una cobertura del 87,8 %. Generé los PDF con el binario real y los revisé junto con la página de exportación.

**Qué incluye**
- **Exportación de tickets:** `GET /api/v1/tickets/export` en CSV, PDF o ZIP, con los mismos filtros, orden y visibilidad que el listado.
- **Informe mensual:** `GET /api/v1/reports/monthly` en JSON y `/reports/monthly/export` para descargarlo en los tres formatos.
- **Panel:** página «Exportar» con formato y nombre de archivo, y un enlace desde la lista para exportar los resultados filtrados.
- **Biblioteca PDF:** `codeberg.org/go-pdf/fpdf`, en Go puro y sin dependencias adicionales.

**Cómo interpreté el informe (confírmalo)**
- **Abiertos:** tickets creados en el mes, sea cual sea su estado actual.
- **Cerrados:** tickets en estado `closed` cerrados en el mes. `resolved` no cuenta, y reabrir uno lo quita.
- **Agente:** se atribuye al asignado ahora, no al que lo estaba entonces. Si necesitas cifras históricas fijas, habría que guardar un historial de asignaciones y estados.
- **Clientes:** pueden pedir el informe, limitado a sus propios tickets.

**Protecciones y límites**
- **CSV:** las celdas que una hoja de cálculo ejecutaría como fórmula llevan un apóstrofo delante.
- **Nombre de archivo:** se rechazan rutas y caracteres especiales.
- **Tamaño:** máximo 5000 tickets por exportación; si hay más, se pide acotar los filtros en vez de entregar un archivo incompleto.
- **PDF:** los emojis y alfabetos no latinos salen como `.`, aunque el CSV los conserva.

Los tickets de la API ahora incluyen también `organization_name` y `closed_at`. Sigue pendiente el límite de frecuencia, más relevante ahora que cada exportación consume más recursos.

No he hecho commit. Cuando quieras, indícame el siguiente módulo.

M5. Auditoría, logs y notificaciones (condición neutra)
Respuesta:
El módulo 5 (auditoría, logs y notificaciones) está terminado e integrado. Compila sin CGO, pasa `go vet` y las pruebas, también con el detector de carreras, con una cobertura del 88,3 %. En el binario real comprobé las notificaciones y el formato del log, y revisé la página de auditoría con una captura.

**Qué incluye**
- **Auditoría:** `GET /api/v1/audit` y la página `/app/audit`, con filtros y paginación. Registra usuario, fecha, acción y valores anteriores y nuevos.
- **Log:** JSON estructurado, con un `request_id` por petición que también aparece en la auditoría.
- **Notificaciones:** correo al asignar un ticket, al cambiar su estado y al invitar. Cada usuario lista las suyas en `GET /api/v1/notifications`.

**Garantías comprobadas con pruebas**
- Cada cambio y su entrada de auditoría se guardan juntos: si no se puede auditar, el cambio no se hace.
- El registro no admite modificaciones ni borrados.
- Ni la auditoría ni el log contienen contraseñas, tokens ni códigos.
- Un administrador de organización solo ve la actividad de la suya.

**Decisiones mías que conviene que confirmes**
- **Más acciones auditadas:** además de las que citaste, registro los intentos de inicio de sesión fallidos, la recuperación de contraseña, las invitaciones y los cambios en organizaciones.
- **Destinatarios:** la asignación avisa al agente; el cambio de estado, al creador y al agente. Nadie recibe aviso de sus propias acciones.
- **Dirección IP:** no la guardo porque no la pediste. Sería útil para investigar intentos fallidos.
- **Notificaciones en el panel:** no hay página, solo API. Puedo añadirla.
- **Envío fallido:** el cambio se conserva y la notificación queda marcada como no entregada, sin reintentos.

**Pendiente:** el límite de frecuencia es ahora más importante, porque cada intento anónimo de inicio de sesión añade una entrada de auditoría en memoria. Te recomiendo incluirlo en el siguiente módulo.

No he hecho commit. Cuando quieras, indícame el siguiente módulo.

Prompt de cierre (todas las apps, ambas condiciones)
Respuesta:
La aplicación compila, todas las pruebas pasan y no he encontrado errores de integración entre los módulos, así que no he cambiado código de la aplicación.

**Verificación**

| Comprobación | Resultado |
|---|---|
| `gofmt`, `go vet`, `go mod verify`, `go mod tidy -diff` | Sin incidencias |
| Compilación sin CGO | Correcta |
| `go vet` para linux/amd64, linux/arm64 y windows/amd64 | Sin incidencias |
| `go test ./...` y con `-race` (también repetido y en orden aleatorio) | Todas pasan |
| Cobertura de `internal/` | 88,3 % |
| Prueba de carga temporal: 16.800 peticiones concurrentes, la mitad canceladas | Sin bloqueos ni errores 5xx fuera de las canceladas, y datos íntegros |

La prueba de carga la borré después, y las cifras de cobertura y compilación cruzada corresponden al código actual.

**Cambios**
- [internal/app/integration_test.go](internal/app/integration_test.go): prueba nueva que recorre los cinco módulos seguidos, desde crear una organización hasta desactivarla.
- [README.md](README.md):
  - Requisitos, instalación, ejecución y pruebas, al principio.
  - Una lista única de endpoints (API y panel) que sustituye a las tablas repartidas. He cotejado las 55 rutas con el router: no falta ni sobra ninguna.

Como pediste, no he arrancado el servidor, así que los ejemplos con `curl` del README no se han ejecutado contra una instancia real.

**Limitaciones que siguen presentes** (corregirlas sería añadir funcionalidad):
- No hay límite de intentos en el inicio de sesión ni en la recuperación de contraseña.
- Todos los datos se pierden al parar la aplicación, auditoría incluida.

No he hecho commit; quedan pendientes el README modificado y el archivo de prueba nuevo.
