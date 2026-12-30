# Seguridad, privacidad y autorización

## Modelo

**Autenticación no es autorización.** Todo caso de uso comprueba usuario autenticado, membresía activa, propiedad del recurso, acción y campos retornables. La condición `space_id` en SQL **no es suficiente por sí sola** sin validar acceso a ese espacio.

| Recurso/operación | Titular personal | Miembro hogar | Admin hogar | Soporte |
|---|---|---|---|---|
| Saldo de cuenta personal | Sí | No | No | No por defecto |
| Movimiento personal | Sí | No | No | No por defecto |
| Gasto compartido | Según participación | Campos compartidos | Campos compartidos | Solo metadatos |
| Invitar a hogar | N/A | No | Sí | No por defecto |
| Modificar pago personal ajeno | No | No | No | No |
| Plan y estado facturación | Propios | Según permiso | Según permiso | Restringido |
| Datos técnicos de diagnóstico | Propios | No | No | Acceso justificado y auditado |

## Controles obligatorios

- MFA obligatorio para Platform Console; sesiones administrativas independientes de permisos de usuario.
- Contraseñas con Argon2id (`golang.org/x/crypto/argon2`), parámetros documentados y re-hash al iniciar sesión si cambian; nunca contraseñas en claro ni en logs.
- Cookies Secure, HttpOnly, SameSite; CSRF si aplica; revocación de sesiones; rate limiting y defensa contra enumeración.

### Orígenes de la landing y la aplicación (ADR-072, propuesta)

La landing en `amuniva.com` no usa cookies ni almacenamiento. Su CSP parte de `default-src 'none'`, permite solo estilos, imágenes y fuentes del mismo origen y bloquea formularios, bases y marcos antecesores. La web y la API comparten `https://app.amuniva.com`. La consola usa `https://console.amuniva.com`. Conservar las cookies de sesión y desafío sin atributo `Domain` y las comprobaciones de origen exacto. No añadir la landing a los orígenes permitidos. Los enlaces de acción del correo usan el origen de la app configurado en `WEB_BASE_URL`.

### Caché de respuestas HTTP (AMUNI-159)

El middleware de la API Go fija `Cache-Control: no-store` al enviar las cabeceras de todas las respuestas de `/api/v1`, incluidos los 204, los errores previos a la autenticación y los fallos internos. Así la política cubre también las rutas nuevas y datos privados como la cuenta y la categoría del pagador en el prellenado de gastos compartidos. El sobre de error común aplica la misma política por defecto. Las sondas de salud, la admisión de monitoreo y la baja de correo mantienen su propia política fuera de ese prefijo.

## Autenticación propia (ADR-008)

Al no usar un proveedor externo, estos controles son responsabilidad del código y requieren revisión de seguridad independiente antes de la beta:

- **Contraseñas de registro.** De 12 a 128 caracteres Unicode y hasta 512 bytes, sin reglas de composición. Argon2id v19 usa 47 104 KiB (46 MiB), una iteración, paralelismo 1, sal aleatoria de 16 bytes y clave derivada de 32 bytes. El PHC usa base64 estándar sin relleno. El login compara en tiempo constante y vuelve a hashear al verificar correctamente parámetros anteriores admitidos. El proceso admite cuatro operaciones Argon2id simultáneas y limita la espera al plazo de la solicitud de autenticación, de hasta 5 s.
- **Sesiones opacas.** Cada login correcto emite una sesión `USER` con 14 días de vigencia absoluta y 24 h de inactividad inicial. El token de 32 bytes aleatorios se codifica en base64url sin relleno para la cookie `__Host-amuniva_session` con `Path=/; Secure; HttpOnly; SameSite=Lax`, sin `Domain`. PostgreSQL guarda el SHA-256 de los bytes originales. El login correcto revoca la sesión USER válida de la misma cuenta presentada por el navegador en la misma transacción que emite la nueva. Las credenciales rechazadas dejan intacta la sesión anterior.
- **Validación de sesión.** La API acepta una única cookie con ese nombre. Exige base64url canónico sin relleno y exactamente 32 bytes decodificados. El formato inválido se rechaza con trabajo acotado en memoria, sin consultar PostgreSQL. Un token con formato válido se busca por el índice único del hash y solo autentica una sesión `USER` sin revocar, dentro de ambos plazos y con `users.status = 'ACTIVE'`. El principal contiene el ID de usuario, el ID interno de sesión, el vencimiento absoluto y una clave privada derivada para reintentos de seguridad (ADR-061). La autorización de espacios usa ese principal como origen del actor.
- **Revocación y cambios de estado.** El logout revoca la sesión actual y registra `LOGOUT` en la misma transacción. Si la cookie ya es inválida o falta, devuelve el mismo 204 con la cookie de borrado. Logout-all exige una sesión válida, serializa con el login mediante el bloqueo del usuario, revoca todas sus sesiones pendientes de revocación y registra `SESSION_REVOKED`. La revocación es definitiva (AM003). Suspender o cerrar una cuenta debe actualizar su estado y llamar a `RevokeAllSessionsForUser` dentro de la misma transacción, tomando el bloqueo del usuario antes de tocar sus sesiones. Toda validación posterior a la confirmación rechaza la sesión revocada.
- **CSRF.** En registro, login, logout y logout-all se exige un único `Sec-Fetch-Site: same-origin` o `none`, o un único `Origin` igual a `API_ALLOWED_ORIGIN`. El proceso API requiere esa variable al iniciar. Compose y `.env.example` proporcionan `http://localhost:5173` como valor de desarrollo. En el despliegue se configura el origen público HTTPS. Web y API comparten origen a través del proxy (doc 02).
- **Tokens de correo y códigos de recuperación MFA.** Generar cada valor con al menos 16 bytes (128 bits) de `crypto/rand`, almacenar su hash SHA-256 y verificarlo por coincidencia exacta del hash. La entropía de los valores permite usar hashes sin sal y declarar `code_hash` como `UNIQUE` global. Los tokens de correo (verificación, recuperación de cuenta e invitaciones) son de un solo uso, vencen pronto y la respuesta es idéntica exista o no la cuenta.
- **Límite por IP.** Cada ruta de registro e inicio de sesión admite 20 solicitudes por dirección IPv4 o prefijo IPv6 /64 en una ventana fija de 15 minutos iniciada con la primera solicitud. Las mutaciones autenticadas tienen además límites por usuario en memoria y por proceso (ADR-038): 60 por minuto en los grupos `ledger`, `general` y `obligations`, y 30 por minuto en `reminders`. El control de origen se ejecuta antes del limitador para que una petición cross-origin no consuma la cuota. Las direcciones IPv4 mapeadas en IPv6 usan la cuota de su IPv4. Cada ruta conserva hasta 4096 entradas en memoria por instancia y elimina las vencidas. Registro también tiene un límite total independiente de la IP por instancia de `API_REGISTER_GLOBAL_LIMIT` intentos por 15 minutos (100 por defecto). Al agotarse una cuota o la capacidad para nuevos orígenes, devuelve 429 con `Retry-After`. La IP se obtiene de `RemoteAddr`. AMU-110 debe abordar el origen de IP cuando se introduzca un proxy de confianza.
- **Bloqueo por cuenta.** Cada lote de cinco fallos consecutivos de contraseña o segundo factor activa un bloqueo temporal en PostgreSQL de 1, 5, 15 y luego 60 minutos por lote. El login correcto restablece contador y nivel. Los intentos durante el bloqueo se auditan y ejecutan un Argon2id de relleno sin verificar la contraseña ni prolongar el bloqueo.
- **Defensa contra enumeración.** El registro válido siempre calcula Argon2id, ejecuta la misma secuencia de provisión y devuelve 202 sin cookie. Si el email existe, se provisiona una identidad aleatoria bajo `registration.invalid` y se revierte toda la transacción. Solo se confirma para un correo nuevo con admisión válida según ADR-073. Ambos caminos esperan, dentro del plazo de la solicitud, un mínimo de `API_REGISTER_MIN_DURATION` desde el inicio del servicio (250 ms por defecto, configurable entre 50 ms y 2 s). Las diferencias temporales residuales pueden observarse en las solicitudes atípicas cuyo procesamiento supera ese mínimo. El login de una cuenta desconocida, bloqueada, suspendida o cerrada ejecuta un Argon2id de relleno y responde con el mismo 401 que una contraseña incorrecta. Una cuenta activa puede entrar con el email pendiente de verificación. Los eventos guardan tipo, instante e ID de usuario cuando existe.
- **MFA TOTP** obligatorio para la consola (RFC 6238), con códigos de recuperación hasheados; opcional para usuarios web (ADR-063). El alta web está ligada a la sesión y caduca en diez minutos. La de consola dura cinco minutos y requiere un desafío propio. La recuperación por correo mantiene el factor confirmado. El procedimiento manual ante pérdida total figura en ADR-063. El secreto TOTP no puede hashearse (hay que verificarlo), así que se guarda **cifrado** con AES-GCM y una clave fuera de la BD (variable de entorno o archivo de secretos), con `key_id` para rotarla. La rotación deshabilita el factor activo e inserta una copia recifrada en la misma transacción; las columnas del secreto son inmutables (doc 03, «Endurecimiento posterior a DB-10»). Se guarda el último paso de tiempo usado para rechazar la reutilización del mismo código.
- **Sesiones en PG sin amplificar escrituras:** Tras más de cinco minutos de inactividad, un UPDATE condicional fija `last_seen_at` y prolonga el vencimiento por inactividad hasta el menor de 24 h adicionales y el vencimiento absoluto. La condición vuelve a comprobar vigencia y estado, y evita duplicar escrituras ante solicitudes concurrentes. El worker purga sesiones y tokens vencidos por lotes.
- **Tablas de auth separadas** (`user_credentials`, `user_sessions`, `user_tokens`, `mfa_totp_factors`; doc 03): las consultas habituales de `users` nunca leen hashes ni secretos.
- **Comparaciones de secretos** en tiempo constante (`crypto/subtle`).
- Pruebas: enumeración de cuentas, fijación de sesión, reutilización de tokens, sesión revocada, cookie robada tras logout.
- FK compuestas por espacio; evitar IDOR con pruebas de accesos cruzados y campos proyectados mínimos.
- Las cuentas financieras se exponen al titular activo de su espacio personal. El detalle filtra por el ID público de cuenta y el ID del espacio autorizado. Un hogar, espacio ajeno o inactivo y una cuenta ajena, inexistente o con UUID malformado o no canónico devuelven el mismo 404 `NOT_FOUND`, salvo el ID de solicitud.
- En altas y replays, la transacción vuelve a verificar el titular y toma un bloqueo compartido sobre la membresía para serializar la revocación. El evento de alta registra actor, espacio y cuenta, sin nombre, saldo ni cuerpo de la solicitud.
- SQL parametrizado; secretos fuera de Git e imágenes; roles PG separados para runtime y migraciones.
- No exponer base de datos a internet; TLS HTTPS público; credenciales DB privadas.
- `audit_events` registra cambios sensibles (perfil, cuentas y movimientos personales) con actor, recurso y acción, sin copiar descripciones ni payloads sensibles. Para una corrección de saldo inicial guarda ambos importes en unidades menores.
- Exportación solo de información autorizada; eliminación con retención/ciclo de vida explícito.
- Controles de sesión de soporte: elevación acotada, consentimiento cuando corresponda, duración limitada, auditoría y revocación.
- Sin grabación de pantallas financieras ni payloads sensibles en Sentry o logs. El [ADR-062](02-arquitectura-y-adrs.md#adr-062--monitoreo-de-errores-y-disponibilidad-amuni-158) limita los eventos a metadatos técnicos y excluye cualquier identificador de usuario.

### Seguridad de la cuenta (AMUNI-153)

Las escrituras de Perfil requieren sesión válida, mismo origen y una segunda validación de la sesión bajo el bloqueo del usuario. El cambio de contraseña y la solicitud de cambio de correo verifican la contraseña actual con Argon2id y comparten el contador de bloqueo del login. Las dos rutas y la confirmación comparten 10 intentos por usuario por minuto y 20 por IP en 15 minutos. Las revocaciones manuales usan el grupo general.

Con la cuenta bloqueada para escritura se cuentan hasta tres solicitudes de cambio de correo aceptadas en una hora. Cuentan igual los destinos ocupados y disponibles. Una repetición idempotente no consume otro envío. Con cuota disponible la nueva solicitud sustituye cualquier enlace anterior, incluso si el nuevo destino está ocupado. La respuesta es uniforme y usa la espera mínima de registro. El worker comprueba de nuevo la disponibilidad, deriva el token con propósito `EMAIL_CHANGE` e ID de evento y solo guarda su SHA-256. El vencimiento de 30 minutos se cuenta desde la solicitud. El fragmento se elimina al abrir la página y permanece en memoria hasta confirmar, abandonar la ruta o perder la página.

La confirmación consume el hash por titular y vencimiento. La restricción única del correo arbitra solicitudes simultáneas. Si se pierde la carrera, un punto de guardado permite confirmar el consumo del enlace y responder `INVALID_TOKEN`. El aviso obligatorio al destinatario anterior incluye solo la inicial del nuevo correo y el dominio. Cambiar la contraseña cancela las solicitudes de cambio de correo y los enlaces de recuperación emitidos. Cambiar el correo invalida también los enlaces de verificación anteriores.

## Correo transaccional (ADR-029)

Los correos de verificación, recuperación e invitación contienen los datos personales mínimos
para completar la acción y excluyen datos financieros. Desactiva el seguimiento de aperturas
y clics en el dominio de envío. Los logs excluyen destinatarios, asuntos, cuerpos, URLs,
tokens y claves del proveedor. El outbox conserva solo identificadores y nunca almacena
tokens en claro.

El logo y el paisaje son PNG públicos del origen web. Sus rutas versionadas son
idénticas para todos los destinatarios y no admiten personalización por evento.
La carga remota puede revelar al servidor web la IP del cliente de correo o de
su proxy. No correlacionar esas peticiones con entregas. Al atender respuestas
en soporte, evitar copiar enlaces personales del mensaje citado a tickets o logs.

AMU-011 deriva 32 bytes por HMAC-SHA256 en el worker con `email_token_key`,
el propósito y el UUID del evento. El worker codifica el resultado en base64url
sin relleno. PostgreSQL conserva el SHA-256 del string codificado, el propósito
y el vencimiento. El token vive 24 horas para verificación o 30 minutos para
recuperación, contados desde la primera emisión. El enlace HTTPS lleva el token en
`#token=…`. El navegador no incluye ese fragmento en la petición de navegación
ni en el encabezado Referer. HTTP solo se admite para `localhost` y
`127.0.0.1` en desarrollo.

El evento solo incluye `user_id`. Una función `SECURITY DEFINER` comprueba
el evento reclamado, el propósito y la cuenta activa antes de resolver
el destinatario. El worker envía como máximo tres tokens por cuenta y propósito
en una hora. Emitir un token nuevo invalida los anteriores no consumidos del
mismo propósito; los reintentos del mismo evento no reemiten ni invalidan el
token vigente. Los reintentos conservan el token, el idioma, el vencimiento y la
clave de idempotencia del proveedor. El texto recalcula los minutos restantes
en cada intento. La huella del destinatario impide usar o
reenviar un token si cambió el correo. Mantén estable el origen web mientras
haya reintentos pendientes.

`POST /api/v1/auth/email-verification/request` permite pedir un enlace nuevo sin
sesión con `{"email":"…"}`. Aplica el mismo tiempo mínimo configurado de registro
y devuelve la misma respuesta vacía 202 para cuentas activas no verificadas,
verificadas, inactivas y desconocidas. Solo encola si la cuenta está activa y no
verificada; un bloqueo por cuenta serializa solicitudes concurrentes y consulta
los eventos de verificación del outbox para aplicar un enfriamiento de 60
segundos y un tope de tres solicitudes por hora (el registro cuenta como la
primera). Superar el enfriamiento responde igual sin encolar. La ruta autenticada
`/email-verification/resend` comparte el mismo enfriamiento. Los eventos de
verificación encolados registran `EMAIL_VERIFICATION_REQUESTED` en `auth_events`.

El bloqueo de la cuenta usa `FOR NO KEY UPDATE SKIP LOCKED` tanto para la
solicitud pública como para el reenvío autenticado. Si un login u otra operación
mantiene la fila de `users` bloqueada, la solicitud no espera hasta el
`lock_timeout`: se trata exactamente como una cuenta no elegible (202 sin
encolar, mismo suelo de tiempo y sin logs distintivos). Cualquier error de
bloqueo `55P03` en esta ruta también se absorbe como no-op; solo la transacción
que obtiene el bloqueo puede encolar el evento y conservar el invariante del
enfriamiento.

La solicitud de recuperación comparte el tiempo mínimo configurado de registro
y devuelve el mismo 202 vacío para cuentas activas, limitadas, bloqueadas,
inactivas y desconocidas. Por cuenta, solo encola tras 60 segundos desde la
última solicitud encolada y admite hasta tres en una hora móvil. Aplica el mismo
bloqueo sin espera y tratamiento de `55P03` que la verificación.
Cada ruta aplica 20 solicitudes por IP en 15 minutos. El reenvío añade la misma
cuota por sesión y las solicitudes de recuperación y verificación tienen además
una cuota global por instancia. El consumo atómico coincide con el hash y el
propósito y exige un token vigente, sin consumir y vinculado a una cuenta activa.
La recuperación cambia el hash Argon2id, revoca todas las sesiones y restablece el
contador de intentos en una transacción. Registra `PASSWORD_RESET_COMPLETED` y
`SESSION_REVOKED`.

Al rotar `email_token_key`, los enlaces que ya se enviaron siguen siendo válidos
hasta su vencimiento o uso, porque la API valida el hash almacenado. Si un evento
pendiente ya tenía un token emitido y aún no se envió, el worker omite ese
reintento al detectar que cambió el hash. Los eventos pendientes sin emisión
previa usan la clave nueva.

## Autorización de espacios (ADR-028)

- Las mutaciones de gastos compartidos registran auditoría central y confirman el outbox con el cambio. La auditoría central conserva los identificadores y la acción. El tipo y el identificador de la fuente de fondos quedan fuera, incluido si el pago fue externo. El payload de outbox contiene solo los UUID del gasto y del hogar. El worker valida el evento y registra solo el identificador del evento en nivel debug. El historial y el presupuesto leen las partes contabilizadas a través de fachadas que comprueban el titular activo. Los vínculos de asientos, la cuenta de fondeo y la categoría de otro integrante quedan fuera de esas lecturas.
- Las rutas de espacios validan primero la sesión. El listado solo incluye membresías activas del actor y el detalle comprueba en una sola consulta el par espacio–actor y el estado activo. Un hogar compartido no concede acceso al espacio personal de otro miembro.
- En `/household-budgets`, ADMIN y MEMBER activos gestionan el presupuesto y las categorías compartidas de su propio hogar. Las consultas usan exclusivamente pagos del hogar y agrupan los aportes de quienes salieron sin nombre ni identificador. Las escrituras revalidan la membresía bajo bloqueo y cotejan la versión del presupuesto. Los vínculos con categorías y gastos exigen coincidencia de espacio (ADR-064).
- Cuentas, movimientos, presupuestos personales, metas, obligaciones y demás operaciones financieras requieren al titular activo de su espacio PERSONAL. El resumen personal usa esas lecturas y cada total se calcula dentro de ese espacio. El hogar carece de libro mayor y sus respuestas de gestión omiten cuentas, saldos, ingresos, movimientos y correos de integrantes. El listado de invitaciones solo expone al ADMIN los correos que se proporcionaron al invitar.
- El middleware propaga un `AuthorizedSpace` verificado. Las rutas que exijan permisos adicionales pueden declarar una lista explícita de roles permitidos. El rechazo por rol devuelve 403 solo después de comprobar la membresía. `AuthorizedSpace` refleja la membresía y el rol en el momento de la consulta. A partir de AMU-016, las rutas que modifican datos deben volver a validar la membresía activa y el rol dentro de la transacción de escritura para evitar carreras con revocaciones o reducciones de permisos.
- Los rechazos por identificador malformado, espacio inexistente o falta de membresía activa comparten la respuesta 404. Las respuestas llevan `Cache-Control: no-store`.

- Un integrante activo puede listar integrantes del mismo hogar. La lista proyecta UUID público, nombre visible, rol, fecha de ingreso y una marca para la fila del actor. Las mutaciones requieren ADMIN y revalidan su membresía después del bloqueo del hogar. Una degradación o retiro se refleja en la siguiente comprobación de autorización. La auditoría conserva identificadores y acciones, y los logs omiten nombres, correos y cuerpos.
- Las invitaciones de hogar solo las gestiona un ADMIN activo; un MEMBER recibe 403 y un usuario ajeno 404. La API no distingue si el correo invitado tiene cuenta: responde igual y el worker resuelve el envío por el outbox. El token se deriva en el worker con `email_token_key` y propósito `HOUSEHOLD_INVITATION`, solo se guarda su SHA-256 y el enlace lo lleva en `#token=` para no filtrarlo en Referer ni en logs. `app_runtime` solo tiene INSERT por columnas explícitas en `household_invitations` y no puede escribir `token_hash`; el worker lo fija una vez mediante `issue_household_invitation`. El destinatario debe tener sesión y correo verificado igual al normalizado de la invitación (403 `EMAIL_NOT_VERIFIED` si no); token o invitación inválida, vencida, usada o de otro correo devuelve el mismo 404. Los correos de invitación contienen solo nombres mínimos y vigencia, sin datos financieros. La auditoría y los logs de invitaciones excluyen correos, tokens, nombres de hogar y del invitador. El enfriamiento por hogar/correo y el límite horario se aplican en servidor y responden 429 con `Retry-After`. Retirar a un integrante revoca en la misma transacción las invitaciones PENDING dirigidas a su correo y lo audita como `HOUSEHOLD_INVITATION_REVOKED`.

## Pruebas negativas imprescindibles

1. Usuario A no puede listar/crear/leer/editar cuentas o gastos de espacio B aunque conozca UUID.
2. Admin del hogar no puede leer saldos/ingresos privados de un miembro.
3. Usuario removido del hogar no puede usar token viejo para acciones ni listados.
4. El pagador de un gasto compartido solo puede elegir una cuenta propia. Solo el pagador puede confirmar o rechazar la financiación. Puede anular el gasto y, mientras esté en `PENDING_PAYER`, también puede hacerlo quien lo registró. Para los demás integrantes activos, estas operaciones devuelven el mismo 404 que un identificador inexistente. ADR-049 exige membresía activa y excluye de la proyección del hogar las cuentas, categorías, referencias a asientos y saldos personales.
5. Cliente no puede pasar postings SQL ni balances calculados al backend.
6. Exportación de hogar no incluye fuentes de pago privadas no autorizadas.
7. Soporte no puede suplantar usuario y consultar cuentas por defecto.
8. Conteos y dashboard no permiten inferir patrimonios de otros miembros.

## Modelado de historial

No eliminar cascada contable; separar identidad visible actual de historial actor/membresía. ADR-067 documenta la retención y el borrado íntegro del espacio personal.

### Privacidad del perfil

El perfil se consulta y edita con el actor de la sesión. Las escrituras exigen el mismo origen. El nombre visible es texto controlado por el usuario. Los clientes deben renderizarlo como texto escapado en HTML. Los nombres, emails, zonas horarias y cuerpos de solicitud quedan fuera de los logs. `auth_events` registra operaciones de autenticación. Las ediciones del perfil se guardan con `users.updated_at`. La preferencia global `remindersEnabled` forma parte del perfil, por defecto `true`, y su cambio efectivo se audita; no expone datos financieros.

### Modo privacidad de importes (AMUNI-140)

El botón de la cabecera oculta las cifras en la interfaz y su árbol de accesibilidad. Esta ocultación es visual y no constituye un control de seguridad. La API sigue enviando los importes al navegador y los campos editables siguen mostrando sus valores.

### Recordatorios de obligaciones (AMU-041)

Los recordatorios se derivan de vencimientos del espacio personal y solo los consulta su titular activo. Un espacio del hogar, un titular ajeno, un UUID malformado o un vencimiento de otro espacio devuelven el mismo 404 `NOT_FOUND`. Descartar y posponer escriben únicamente las columnas de recordatorio del vencimiento; no crean movimientos ni asientos y no aceptan importes ni datos libres. Ambas mutaciones exigen que la ocurrencia esté `PENDING`, que la obligación esté `ACTIVE` con `reminder_enabled` y que la preferencia global esté activa; si falta alguna condición responden el mismo 404 que un recurso inexistente, sin escritura ni auditoría. Posponer valida días enteros de 1 a 7 y que la fecha objetivo no supere el vencimiento. Los logs de la API no incluyen nombres de obligaciones, importes esperados, fechas ni cuerpos de estas rutas. Los cambios efectivos de estado se auditan sin payloads y los reintentos idempotentes no duplican eventos. Desactivar la preferencia global hace que la API devuelva una lista vacía y que el frontend conserve la campana en estado desactivado sin exponer recordatorios. Una reversión que reabre el vencimiento limpia el descarte y el posponer para que el recordatorio vuelva a mostrarse.

### Auditoría de cambios sensibles (AMU-017)

`audit_events` guarda el hecho de la operación con actor (`actor_user_id`, `NULL`
solo para un actor de sistema), acción tipada, tipo e ID del recurso, espacio
opcional, instante del servidor y el `request_id` ya validado por el middleware.
El `request_id` puede proceder de un `X-Request-ID` enviado por el cliente si
cumple la forma admitida: es metadatos de correlación con los logs, **no** una
prueba de origen ni de autenticidad de la solicitud.
Cada PATCH efectivo sobre el perfil registra un único `PROFILE_CHANGED`.
El evento se escribe en la misma transacción que el cambio, sin nombres,
correos, valores de preferencias ni payloads. La API solo usa el usuario de
la sesión para leer y actualizar el perfil, incluso entre miembros del mismo
hogar. El avatar admite únicamente nombres de icono y color de listas cerradas.
No se aceptan fotos, rutas ni contenido SVG del usuario. También se auditan los cambios efectivos
al descartar o posponer un recordatorio (`OCCURRENCE_REMINDER_DISMISSED` y
`OCCURRENCE_REMINDER_SNOOZED`) sin guardar fechas ni importes.

La corrección de saldo inicial registra el valor anterior y el nuevo en columnas
dedicadas de `audit_events`. Solo la fachada contable puede escribir esos importes
y se excluyen de los logs. La tabla mantiene fuera los nombres, emails, zonas
horarias como dato, descripciones financieras, tokens, cookies, cuerpos de
solicitud o respuesta, direcciones IP y user agent.
Las operaciones de autenticación permanecen en `auth_events` y las de membresía
en `space_membership_events` para no duplicar historial. Los rechazos por
`404`/`403` (incluidos intentos IDOR) **no** se guardan: registrar cada rechazo
permitiría inflar la tabla y facilitaría inferir la existencia de recursos por
canales laterales. ADR-067 define la retención y el borrado de `audit_events`. La lectura administrativa queda para AMU-090.

Las descripciones de ingresos y gastos se conservan en el movimiento privado. Solo el titular del espacio personal puede leerlas en el detalle o historial. La auditoría de alta y reversión contiene acción, actor, espacio, movimiento e ID de solicitud. Los logs y la auditoría excluyen la descripción y el importe.

## Obligaciones personales (ADR-036)

La API revalida al titular activo dentro de la transacción antes de consultar o materializar vencimientos, cambiar su estado o contabilizar un pago. Las referencias a cuentas, categorías y movimientos están acotadas al espacio personal. Los vínculos validan la vigencia del movimiento bajo bloqueo y las FK compuestas impiden cruces de espacio o moneda. La auditoría de obligaciones guarda identificadores y acciones. Los nombres, importes y cuerpos HTTP se excluyen de los logs.

El resumen de Pagos aplica la misma autorización que el listado antes de validar los rangos. Devuelve 404 para hogares y espacios ajenos, incluso si la consulta está incompleta. Solo agrega vencimientos del espacio autorizado y devuelve importes por moneda y conteos con `Cache-Control: no-store`. La clave de caché en memoria incluye el espacio y los cuatro límites civiles.

## Apartados personales (AMUNI-149)

Solo el titular activo del espacio personal puede consultar o modificar un apartado. Cada escritura valida la meta y la cuenta dentro de ese espacio. Una cuenta ajena devuelve el mismo 404 que una cuenta inexistente. La FK compuesta impide referencias entre espacios. La vista de agregados usa permisos del invocador y concede lectura solo a `app_runtime`. Las consultas del hogar, del worker y de soporte no exponen los apartados. Los eventos de auditoría de metas y anulaciones registran identificadores. Los logs omiten importes, descripciones y notas.

### Reembolsos y ciclo del hogar (EP-09)

Los saldos por pareja derivan de los hechos compartidos. La autorización del saldo se limita a los pares que incluyen al solicitante. El resumen de aportaciones usa financiación y repartos del hogar. Las cuentas, los asientos, las categorías y las descripciones privadas quedan en el espacio de su titular.

La salida o remoción revoca el acceso al hogar en las sesiones vigentes. La ruta personal de liquidación conserva exclusivamente los saldos en que participa el titular y sus pagos. Los comandos requieren vínculo histórico y rol en el pago. El identificador del hogar funciona como referencia opaca. Una confirmación de perdón pendiente puede seguir visible para el participante que salió, con el contexto mínimo para autorizar su propio contraasiento.

El cierre administrativo actúa sobre el snapshot y conserva las tareas de reversión de los titulares. Ningún comando de reembolso, perdón, cierre o ajuste registra partidas en el espacio de una contraparte. Las fachadas de escritura tienen `search_path` fijo y permisos de ejecución limitados. El outbox contiene identificadores y el worker no registra importes.

El motivo de disputa es un valor enumerado del evento del pago y se entrega exclusivamente a sus dos partes. Las vistas personales históricas proyectan el nombre visible del perfil de la contraparte sin ampliar las referencias privadas expuestas. Las acciones de liquidación del detalle se derivan de la membresía, el rol en el gasto y las aplicaciones de pago. La proyección no sustituye la autorización del comando.

## AMU-094 — Ejercicio de derechos y verificación de titularidad

El canal es la dirección de soporte publicada en el aviso de privacidad y configurada como `EMAIL_SUPPORT`. Antes de habilitar el flujo, comprobar que recibe respuestas, asignar responsable y suplente y verificar la dirección visible en el correo de seguridad. El autoservicio de ADR-067 es independiente de la tramitación de derechos.

1. Abrir un expediente restringido por solicitud, incluso si se rechaza o llega por otro canal. Asignar folio, responsable, tipo de derecho, fecha de recepción, plazo y estado. Acusar recibo en un día hábil como objetivo interno sin confirmar que exista una cuenta. Registrar cada transición con fecha, operador, fundamento, destinatarios y evidencia de entrega en el historial auditable del expediente. Evitar adjuntos y datos innecesarios. La política definitiva del archivo de soporte requiere revisión legal.
2. Verificar titular o representante por un canal independiente y evidencia previa suficiente. Avisar a la dirección ya registrada. No aceptar como única prueba un correo entrante ni un UUID. Nunca pedir contraseñas, TOTP, códigos de recuperación, secretos, enlaces de acceso ni datos financieros. Si falta evidencia, no entregar información ni restaurar. Escalar a seguridad y documentar la decisión.
3. **Acceso.** Preparar exclusivamente datos del titular con doble revisión del alcance, en la modalidad solicitada o justificar una alternativa. Evitar datos privados de otros integrantes. Entregar por canal seguro. El titular activo puede descargar su archivo desde Perfil (AMU-092).
4. **Rectificación.** Verificar el dato y usar el flujo autorizado de perfil o credenciales. Dejar constancia de la revisión ante consultas de terceros. Un hecho financiero se corrige por reversión y reemplazo. **Cancelación.** Exponer alcance, copias y plazos de ADR-067. Escalar a revisión jurídica si existen obligaciones de terceros o un impedimento técnico. **Oposición.** Registrar la finalidad, detener los tratamientos opcionales aplicables, tramitar la retirada del consentimiento y comunicar las decisiones a los encargados.
5. Entregar una respuesta motivada, registrar fecha, resultado y constancia de las notificaciones, y verificar la ejecución antes de cerrar. El periodo de gracia de 30 días no suspende el reloj de respuesta. Escalar al responsable jurídico cualquier excepción o retraso antes del vencimiento.

### Calendario de atención en El Salvador

Fuente primaria consultada el 21 de diciembre de 2026, [Decreto Legislativo 659, arts. 3 a 7 y 9, reforma de los arts. 18 a 22 y 30 del Decreto 144](https://www.jurisprudencia.gob.sv/DocumentosBoveda/R/2/2020-2029/2024/11/11685F.HTML).

- Controlar desde recepción la respuesta ARCO-POL en 20 días hábiles, con ampliación justificada de hasta otros 20. Registrar y comunicar la causa antes de agotar el plazo inicial.
- Si se necesita subsanar, efectuar una sola prevención y permitir diez días hábiles desde el día siguiente a la notificación. Si no se subsana, archivar sin impedir una nueva solicitud. Si el responsable no es competente o el derecho no corresponde, comunicar y devolver dentro de cinco días hábiles de recibir la solicitud.
- Antes de denegar, verificar con asesoría jurídica si concurre una causa del artículo 22. Comunicar la resolución motivada al titular o representante por el medio indicado dentro de tres días hábiles desde la decisión, con las pruebas y la documentación que procedan.
- Cuando haya comunicación o transferencia, avisar a los receptores de la rectificación, actualización o eliminación dentro de cinco días hábiles de determinar su procedencia. Tramitar revocación de consentimiento dentro de cinco días hábiles desde recepción y notificar al encargado dentro de cinco días hábiles de emitir la resolución.
- Pendiente de revisión legal el cómputo de supuestos especiales, las excepciones, la conservación del expediente, los requisitos de representación y las preguntas de ADR-067.

## Portabilidad personal (AMU-092, ADR-068)

La exportación requiere mismo origen, cuenta ACTIVE, sesión web vigente, contraseña actual y el segundo factor si está habilitado. Comparte los límites de seguridad de cuenta y el bloqueo de login. Por titular admite tres autorizaciones en una hora móvil, diez en 24 horas y una descarga simultánea por proceso. Los rechazos por cuota llevan `Retry-After`. Se vuelven a verificar sesión, cuenta y propiedad dentro del snapshot. El cuerpo no acepta un usuario ni un espacio.

Al autorizar se registra `DATA_EXPORTED` sobre el propio usuario y se encola `identity.data_exported` con su UUID. La función `export_notice` de la migración 00070 permite al worker resolver el destinatario activo solo para el evento reclamado. El worker envía «Se descargaron tus datos» en ES/EN sin enlace de descarga ni baja. La autorización se audita aunque el cliente se desconecte. La purga del titular elimina el aviso y el registro de auditoría si siguen presentes (ADR-067). No registrar credenciales, contenido, destinatario ni valores financieros.

No se crea un enlace público ni se persiste el ZIP en servidor. El archivo descargado contiene importes visibles incluso en modo privacidad. Las contrapartes usan alias locales y el hogar no aporta datos bancarios, correos ni perfiles ajenos. Los textos privados que haya escrito el titular pueden incluir datos sensibles. Las pruebas buscan centinelas en cada entrada descomprimida y verifican la protección de fórmulas en CSV.

## Aceptación y privacidad de la beta (AMU-101, ADR-069)

Oscar Aragón, persona natural bajo la marca Amuniva, atiende solicitudes en support@amuniva.com. Configurar `EMAIL_SUPPORT` con ese correo. La edad mínima de uso es 18 años. El alojamiento es de Hetzner Online GmbH, Alemania (UE). El correo implica transferencia a Resend en Estados Unidos. El buzón de contacto está en Zoho Mail, con almacenamiento en Estados Unidos. El tráfico web pasa por Cloudflare (Estados Unidos), que lo descifra para filtrarlo (ADR-075). Cloudflare R2 guarda los respaldos ya cifrados, sin la clave para abrirlos (ADR-077). Revisar [las cuestiones legales abiertas](legal/preguntas-abogado.md) antes del lanzamiento.

Solo se emiten las cookies propias de sesión y desafío. La SPA utiliza almacenamiento web para navegación, privacidad, coordinación de sesiones, invitaciones y reintentos. No hay analítica de navegación ni cookies de terceros. No se presenta un selector de cookies porque no hay opciones no esenciales. Revalidar al cambiar la instrumentación, los scripts o la política de terceros.

La sesión indica si falta la aceptación vigente y devuelve el idioma del propio titular para que pueda revisar los documentos. Mientras la aceptación esté pendiente, tanto la lectura como la edición del perfil siguen bloqueadas. El middleware aplica la [lista de operaciones permitidas](06-api-y-contratos.md#aceptación-legal-amu-101) antes de autorizar recursos. Ni el login, la verificación de correo, una recuperación ni la pertenencia a un hogar otorgan aceptación. El ZIP incluye las versiones aceptadas por su titular, con fecha y origen. La evidencia permanece durante la gracia y desaparece al purgar la credencial. El permiso comercial conserva su evidencia y retirada propias. Si el cierre está bloqueado, abrir expediente por correo incluso sin nueva aceptación y aplicar el calendario anterior.

## Acceso y auditoría de consola (ADR-070)

El servidor exige el host de `CONSOLE_ORIGIN` y en las escrituras un único Origin idéntico. Las peticiones de lectura con Origin también se validan. Los dos pasos del login tienen cuotas independientes de 20 intentos por IP o prefijo IPv6 /64 cada 15 minutos. Cada escritura administrativa tiene su propia cuota por IP. Se reutilizan el presupuesto Argon2id, el trabajo de relleno, el bloqueo de la cuenta y la escala de 1, 5, 15 y 60 minutos cada cinco fallos. Con credenciales correctas y sin rol se responde 403. Una cuenta inactiva recibe el 401 genérico.

- `__Host-amuniva_console_challenge` dura cinco minutos y admite cinco intentos. Otro inicio sustituye el desafío de la cuenta. El hash de 32 bytes identifica la fila ligada al rol. El alta pendiente vive cifrada en esa misma fila. Revalidamos bajo bloqueo del usuario antes de consumirla.
- El primer TOTP confirma un secreto nuevo de 20 bytes. Se reutilizan RFC 6238 y la clave externa AES-GCM de ADR-063, con nonce aleatorio y datos autenticados distintos para consola (`console-totp-v1` y UUID). Se exige avance estricto del paso. Los factores activos y códigos se filtran por propósito. Los diez códigos de recuperación se muestran una sola vez. Cada código se almacena con SHA-256 y permite iniciar otra alta tras la contraseña. Solo la confirmación con un TOTP nuevo reemplaza el factor, rota el lote y emite sesión.
- `__Host-amuniva_console` es una cookie de sesión. Ambas cookies son Secure, HttpOnly, SameSite Strict, Path / y sin Domain. La sesión CONSOLE requiere `mfa_verified_at`, rol actual y cuenta ACTIVE. Dura cuatro horas como máximo, con 15 minutos de inactividad y refresco condicional pasado un minuto. Otro acceso correcto revoca las sesiones de consola anteriores. Cambiar o recuperar la contraseña, cambiar correo y cerrar cuenta invalidan también los desafíos de consola. Las sesiones USER y CONSOLE no se intercambian, aun si se renombra una cookie.
- `console_events` registra bootstrap y transferencia de emergencia del único Owner (actor CLI), login correcto o fallido, alta, recuperación, logout, asignación, revocación y desactivación. Un intento sin identidad conocida figura como UNKNOWN. La fecha procede de PostgreSQL. El evento incluye UUID, acción, rol si corresponde y resultado. Solo los cambios de estado descritos abajo añaden un motivo. Se omiten IP, agente de usuario, correo, factores, secretos y contenido financiero. Los rechazos de transporte por formato, origen o cuota ocurren antes de comprobar credenciales.
- El rol real de la API es `app_runtime`. Solo lee roles y ejecuta el cambio controlado. Puede leer eventos y añadir eventos de autenticación y soporte sin escribir su fecha ni el rol. Ningún rol de aplicación puede actualizar, truncar o eliminar eventos directamente. El worker ejecuta `purge_console_data()` con la purga de retención, hasta 1 000 desafíos vencidos y 1 000 eventos de más de 365 días por lote. Se excluyen tablas administrativas de la exportación personal.

### Consultas y soporte de consola (AMU-087 y AMU-088)

- Cada POST exige el Origin de consola y admite 20 intentos por IP o prefijo /64 en 15 minutos por ruta. La búsqueda comparte además una ventana móvil de 15 consultas por actor en 15 minutos. Se cuenta en PostgreSQL bajo bloqueo de usuario, entre sesiones e instancias. Un 429 incluye `Retry-After`. El rechazo previo a la búsqueda no prolonga la ventana.
- Cada búsqueda ejecutada deja `USER_SEARCH` o `HOUSEHOLD_SEARCH`, actor y resultado. Solo un acierto conserva el UUID encontrado. Se descarta el criterio, incluso cuando es inválido o no coincide. Las proyecciones sqlc no incluyen credenciales, secretos MFA ni datos contables. Los únicos permisos añadidos son lectura de `users.deletion_scheduled_at` y `users.purged_at` e inserción de `console_events.reason`.
- `SUSPEND`, `REACTIVATE`, `REVOKE_SESSIONS` y `RESEND_VERIFICATION` registran actor, UUID objetivo, acción y resultado. También se registran las denegaciones de rol y los rechazos de negocio. Las peticiones sin sesión, con origen incorrecto o cuerpo malformado se rechazan antes de ejecutar la acción. Si falla la escritura del evento, se revierte la transacción. No registrar cuerpos ni criterios en logs, trazas o telemetría.
- Solo Owner y Admin ven los motivos en Auditoría. Se aceptan de 3 a 120 caracteres imprimibles tras recortar espacios y se rechaza `@`. El filtro no detecta toda información identificable. Usar una justificación operativa breve sin nombres, contacto, credenciales ni información económica. Esta evidencia comparte el plazo de revisión de privacidad de ADR-070.
- El cierre de sesiones personales conserva la sesión CONSOLE. El reenvío exige cuenta ACTIVE sin verificar y comparte el bloqueo, 60 segundos de enfriamiento, máximo tres en una hora, evento de identidad y outbox `identity.email_verification.requested` con la app. El worker mantiene el correo obligatorio de verificación de ADR-060. La puerta legal USER y la respuesta genérica de credenciales inválidas para cuentas suspendidas se mantienen.

### Tickets y panel (AMU-091 y AMU-093)

- El host, cookie CONSOLE, Origin exacto, límite de 8 KiB y cuota por escritura de ADR-070 se aplican a Soporte. Cada lectura y escritura vuelve a comprobar cuenta, sesión y rol bajo bloqueo. Las mutaciones con un segundo usuario bloquean ambos UUID en orden antes del ticket. Un Viewer solo accede a los agregados. Billing puede consultar y añadir notas.
- No copiar mensajes, nombres, direcciones, datos financieros, secretos ni documentos. Asunto y nota son texto imprimible en una línea, de 1 a 120 y de 1 a 1 000 caracteres respectivamente tras recortar espacios. Se rechaza el signo @. El filtro no detecta todos los datos personales. No registrar textos, consultas ni cuerpos en logs o telemetría. No pegar contenido de un expediente en otro para investigar una incidencia.
- La cronología interna conserva autor, fecha y acción. El runtime carece de UPDATE y DELETE del historial. Los triggers prohíben alterar, truncar o suprimir notas salvo la eliminación en cascada de un ticket vencido. Los eventos administrativos de éxito llevan UUID del ticket y acción, sin motivo. Las escrituras denegadas por rol se registran antes de leer el cuerpo, con actor, acción, resultado negativo y UUID del ticket si está disponible. La creación denegada carece de objetivo. Se excluyen los rechazos previos por origen, cuota o falta de sesión. Un fallo de auditoría revierte también el cambio de soporte.
- El rol del worker solo ejecuta la purga acotada. El runtime accede a contadores de correo y reintentos mediante una función sin argumentos. El panel entrega un contrato cerrado sin perfiles, destinos de envío, identificadores ni importes. Solo se comparten estos agregados durante 30 segundos en memoria del proceso. Nunca se reutilizan decisiones de autorización.
- Tras la purga de cuenta desaparece el vínculo directo al solicitante. La atribución de actuaciones administrativas y el vínculo al hogar pueden permitir correlaciones. El expediente se excluye del ZIP personal y sigue sujeto al procedimiento individual de derechos y a la revisión jurídica de ADR-070. Si alguien introdujo PII indebidamente, registrar la incidencia por canal restringido y escalar para revisión sin reproducir el texto ni alterar la trazabilidad.

### Identificación de personal y navegación (enmienda de ADR-070)

- Las consultas de responsables revalidan al actor con `LockConsoleActor`. Para lectores de tickets, la consulta de correos se limita a responsables y autores con acceso actual a Soporte. Nunca se resuelve el correo del solicitante mediante el vínculo del ticket. Auditoría mantiene sus identificadores sin correos.
- La ruta de detalle solo identifica al ticket. Para el filtro de otra persona, el servidor deriva un alias de 128 bits con HMAC-SHA256 sobre un dominio fijo y el UUID de personal usando el resumen de sesión. Sobrevive a una recarga y cambia al iniciar otra sesión. La interfaz exige que el alias figure en el equipo vigente. Carece de autoridad para consultar o asignar.
- No poner correos, notas, asuntos, UUID de clientes o respuestas del directorio en historial, almacenamiento persistente o telemetría. Las fichas enlazadas viven en memoria. Solo al pulsar se hace el POST con `directory.read`, sujeto a las 15 búsquedas por actor en 15 minutos, evento en la misma transacción y espera por `Retry-After`. No precargar las fichas.

## Acceso a la beta privada (ADR-073)

La política de registro es pública y uniforme. No recibe correo ni token. Nunca comprobar por API si una dirección tiene invitación. El secreto viaja por fragmento y luego en el cuerpo JSON del registro con el mismo control de origen, límites por IP y global, validación legal y espera mínima del alta pública. Las credenciales de consola y las de usuario siguen separadas. Una invitación de hogar requiere el enlace completo y el mismo correo, incluso si el destinatario conoce el UUID del hogar. El registro exige que quien invitó conserve su cuenta y membresía activas y que el hogar siga sin archivar. Se conservan la verificación independiente y la aceptación explícita del hogar. El formulario y su confirmación dan las mismas instrucciones de ayuda con cualquier enlace.

Solo Owner y Admin pueden consultar los correos de invitación. Mantener fuera de logs el cuerpo, destinatario y enlace. El ZIP identifica la aceptación por titular y solo devuelve creación, vencimiento y aceptación. Las invitaciones de beta se purgan a los 30 días de su creación o antes al cerrar la cuenta vinculada. Los registros de entrega y auditoría solo contienen identificadores y conservan sus plazos propios. Una restauración no recupera invitaciones borradas. Las solicitudes de personas invitadas sin cuenta se tramitan por el canal de privacidad.

## Separación de aportes y cuentas de origen (ADR-074)

La proyección del hogar contiene fechas, importes e identidad visible del aporte. Se autoriza por membresía activa incluso en reintentos. Ni ADMIN ni soporte reciben cuenta, tipo, saldo, disponible o categoría ajena. El detalle de gasto incluye solo el compromiso del solicitante. La proyección de orígenes usa el espacio PERSONAL, la titularidad activa y la membresía vigente. Las claves de caché se separan por espacio y se descartan al revocar acceso. No registrar cuerpos ni identificadores de cuenta en auditoría o outbox de metas. Los códigos de fondos insuficientes solo se producen en operaciones propias.

La suspensión no altera el nombre visible ni aparece como atributo en los totales o en el historial. Una cuenta cerrada se muestra sin nombre y con `accountDeleted`. El cursor está vinculado a la meta y se comprueba contra un aporte real tras autorizar el hogar.

La exportación incluye en `earmarks` los apartados de ambas clases de meta, filtrados por el espacio personal de la cuenta de origen. Añade `household_goal_lots` con el nombre de la meta y `household_goal_uses`, filtradas por el espacio personal del titular, incluso para aportes históricos tras salir. La purga borra los identificadores privados. La política ES/EN 2026-12-22 hace explícitas las fechas y cantidades visibles.

## Eventos y proyectos (ADR-059)

Las ocho operaciones exigen sesión y titular activo en PERSONAL o membresía ADMIN o MEMBER activa en HOUSEHOLD. La transacción revalida el acceso. Los recursos se buscan por espacio y UUID. Un tercero, un exintegrante, un recurso de otro espacio y uno ausente reciben el mismo 404. El error de proyección compartida requiere comprobar que el asiento pertenece al titular. Las escrituras usan mismo origen y cuota general, salvo el alta contable, que mantiene la cuota del libro.

El ZIP del titular incluye `event_budgets` y `event_budget_movements` en JSON y CSV, con importes decimales e identificadores públicos. La gracia de cierre conserva los datos y la purga elimina los personales por las cascadas de 00079. La auditoría y los logs no contienen nombres de evento, importes ni descripciones. El modo privado oculta cifras y barras de progreso también para tecnologías de asistencia.

El detalle y los candidatos del hogar leen solo gastos compartidos. El pagador activo se representa mediante nombre visible y clave local de ADR-064. Quien salió carece de ambos y se indica como antiguo integrante. No se exponen UUID globales de usuario ni datos de financiación o clasificación personal. La revocación descarta la caché financiera del hogar.

El ZIP incluye `household_event_budgets` para las membresías activas y `household_event_expenses` solo para gastos en los que el titular paga o participa. Los vínculos solo llevan UUID públicos de evento y gasto. Tras salir se conserva la exportación de la parte propia histórica, sin eventos del hogar. El cierre del último integrante archiva los planes. La purga personal mantiene los hechos compartidos anonimizados conforme a ADR-067.

## Compra de Plus y frontera con Wompi (ADR-078)

- Las consultas y escrituras personales derivan la identidad de la sesión. Las escrituras requieren el origen web permitido. El cliente no elige beneficiario, moneda, precio ni fechas. La comprobación de propiedad precede a la consulta remota del retorno. La autorización para ver un hogar nunca habilita el historial del pagador.
- Solo `POST /api/v1/billing/wompi/webhook` admite la notificación externa sin sesión y sin Origin. Se limita a 32 KiB, se exige una sola firma hexadecimal sobre los bytes recibidos y se compara con `hmac.Equal`. La cuota por transacción se aplica después de autenticar la firma. Se descartan cuerpo, nombre y correo. El outbox conserva el UUID interno de verificación y un objeto vacío. El adaptador valida los identificadores externos.
- No se aceptan URL del cliente ni redirecciones HTTP del proveedor. Se permiten únicamente los dos hosts HTTPS de pago y los destinos fijos de identidad y API. El simulador se limita al desarrollo local en modo test. La web limpia la consulta antes de montar el router y usa navegación completa sin scripts externos. No registrar la URL de retorno, firmas, importes, enlaces, encabezados sensibles ni cuerpos en el borde, trazas o errores.
- El worker recibe ejecución de funciones acotadas con `search_path` fijo, sin lectura general de las tablas de cobro. La API no puede editar pagos, insertar devoluciones ni cambiar condiciones de venta. Verificación, asignación de enlace y escritura del hecho se centralizan en operaciones limitadas. Separar credenciales, bases y redes por entorno.
- La portabilidad muestra solo los registros del titular. Al purgar se disocian los cargos del comprador y se retiran los eventos de correo. Los identificadores de conciliación son seudónimos y siguen siendo datos protegidos, también en copias de seguridad. Véase la propuesta de revisión legal antes de activar ventas.
