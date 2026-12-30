# API Go y contrato HTTP

Base `/api/v1`; servidor Go con `net/http` de la librería estándar (patrones de ruta con método y comodines, Go 1.22+); contrato en `api/openapi.yaml` (ADR-019), que es la **fuente de verdad** del contrato HTTP y del que se genera el cliente TypeScript del frontend; respuestas JSON y errores estables. Este documento resume el comportamiento; ante cualquier diferencia manda `api/openapi.yaml` y el código. El contrato de registro e inicio de sesión corresponde a AMU-010. El contrato de sesión y cierre de sesión corresponde a AMU-014. Las seis rutas de cuentas descritas abajo (listar, crear, consultar, editar, archivar y reactivar) están implementadas.

## Rutas implementadas

Rutas relativas a `/api/v1` (salvo las sondas operativas, que se indican con su ruta completa):

| Método | Ruta | Operación |
|---|---|---|
| GET | `/auth/registration` | Política global y contacto de registro |
| POST | `/auth/register` | Registro por invitación o público según ADR-073 |
| POST | `/auth/login` | Inicio de sesión o emisión de desafío |
| POST | `/auth/login/verify` | Completar el segundo paso |
| GET | `/me/totp` | Estado y cantidad de códigos disponibles |
| POST | `/me/totp/setup` | Alta pendiente |
| POST | `/me/totp/confirm` | Activar y recibir códigos |
| POST | `/me/totp/regenerate` | Sustituir los códigos |
| POST | `/me/totp/disable` | Retirar el factor |
| GET | `/auth/session` | Consultar sesión actual, idioma y estado legal |
| POST | `/me/legal-acceptance` | Aceptar los dos documentos vigentes (ADR-069) |
| POST | `/auth/logout` | Cerrar sesión actual |
| POST | `/auth/logout-all` | Cerrar todas las sesiones del usuario |
| POST | `/auth/email-verification/request` | Solicitar un enlace de verificación por correo sin sesión |
| POST | `/auth/email-verification/resend` | Solicitar otro enlace de verificación con sesión |
| POST | `/auth/email-verification/confirm` | Verificar la dirección de correo |
| POST | `/auth/password-reset/request` | Solicitar un enlace de recuperación |
| POST | `/auth/password-reset/confirm` | Cambiar la contraseña con un enlace de recuperación |
| GET | `/me/shared-expense-inbox` | Consultar tareas propias de gastos compartidos |
| GET | `/me/profile` | Consultar el perfil propio |
| POST | `/me/password` | Cambiar la contraseña con la actual |
| POST | `/me/export` | Descargar el ZIP personal con reautenticación (ADR-068) |
| POST | `/me/email-change` | Solicitar un enlace para el nuevo correo |
| POST | `/me/email-change/confirm` | Confirmar el nuevo correo con sesión y token |
| GET | `/me/sessions` | Listar las sesiones web activas propias |
| DELETE | `/me/sessions/{sessionId}` | Revocar una sesión web propia por su UUID público |
| POST | `/me/sessions/revoke-others` | Cerrar las demás sesiones web propias |
| PATCH | `/me/profile` | Editar las preferencias propias |
| GET | `/spaces` | Listar espacios con membresía activa |
| GET | `/spaces/{spaceId}` | Detalle de un espacio con membresía activa |
| GET | `/spaces/{spaceId}/categories` | Listar categorías personales |
| GET,POST | `/spaces/{spaceId}/accounts` | Listar/crear cuentas |
| GET,PATCH | `/spaces/{spaceId}/accounts/{accountId}` | Consultar/editar cuenta y saldo registrado |
| POST | `/spaces/{spaceId}/accounts/{accountId}/archive` | Archivar cuenta |
| POST | `/spaces/{spaceId}/accounts/{accountId}/reactivate` | Reactivar cuenta |
| GET,POST | `/spaces/{spaceId}/transactions` | Historial con cursor / alta unificada de movimientos |
| GET | `/spaces/{spaceId}/transactions/{transactionId}` | Consultar un movimiento |
| PATCH | `/spaces/{spaceId}/transactions/{transactionId}` | Editar metadatos de un movimiento |
| POST | `/spaces/{spaceId}/transactions/{transactionId}/reversal` | Revertir un movimiento |
| GET,POST | `/spaces/{spaceId}/accounts/{accountId}/installment-purchases` | Listar compras a cuotas / registrar compra a cuotas |
| GET | `/spaces/{spaceId}/shared-expenses/contributions` | Consultar aportaciones por integrante |
| GET,PUT | `/spaces/{spaceId}/shared-expenses/default-split` | Consultar y editar la regla de reparto |
| GET | `/spaces/{spaceId}/shared-expense-activity` | Consultar actividad contable propia de gastos compartidos |
| GET,POST | `/spaces/{spaceId}/shared-expenses` | Listar y registrar gastos compartidos |
| POST | `/spaces/{spaceId}/shared-expenses/{expenseId}/replacements` | Editar y crear el reemplazo |
| GET | `/spaces/{spaceId}/shared-expense-activity/{expenseId}/funding` | Prellenado personal exclusivo del pagador activo |
| GET | `/spaces/{spaceId}/shared-expenses/{expenseId}` | Detalle de gasto compartido |
| POST | `/spaces/{spaceId}/shared-expenses/{expenseId}/commands` | Confirmar, responder o anular |
| GET | `/health/live` | Sonda de vida (fuera de `/api/v1`) |
| GET | `/health/ready` | Sonda de disponibilidad (fuera de `/api/v1`) |
| GET | `/api/v1/ping` | Ping operativo |

### Rutas propuestas/futuras (no implementadas)

No existen todavía en el backend ni en `api/openapi.yaml`; se listan solo como planificación:

| Método | Ruta | Operación |
|---|---|---|
| POST | `/spaces/{spaceId}/transactions/income` | Ingreso |
| POST | `/spaces/{spaceId}/transactions/expense` | Gasto |
| POST | `/spaces/{spaceId}/transactions/transfer` | Transferencia |
| POST | `/spaces/{spaceId}/transactions/card-payment` | Pago TC |
| GET | `/spaces/{spaceId}/dashboard` | Resumen seguro |
| POST | `/households/{householdId}/settlements` | Acuerdo de reembolso |

El alta actual de ingresos, gastos, transferencias y pagos de tarjeta es un único `POST /api/v1/spaces/{spaceId}/transactions` con el campo `type`.

### Gastos compartidos

El listado admite `before` con el `nextCursor` de la página anterior y devuelve hasta 50 gastos en orden descendente por fecha y registro. El detalle se acota al hogar de la ruta. Ambas respuestas incluyen los hechos compartidos, puntos básicos cuando corresponda, `canEdit`, enlaces opcionales `replaces` y `replacedBy` y la indicación `respondOnReplacement` si el actor debe responder sobre el nuevo gasto.

`POST /spaces/{spaceId}/shared-expenses/{expenseId}/replacements` usa el cuerpo completo del registro, conserva el pagador y devuelve 201 con el UUID del reemplazo. La bandeja ofrece `EDIT_RESPONSE` con los datos anteriores y actuales. En `commands` del reemplazo, `ACCEPT_EDIT` exige categoría activa propia y `REJECT_EDIT` omite financiación y categoría. Ambas acciones confirman también la anulación pendiente del actor. Todas las escrituras requieren `Idempotency-Key`. Un tercero o exintegrante recibe 404. Los conflictos 409 distinguen `SHARED_EXPENSE_REIMBURSEMENT_APPLIED`, `SHARED_EXPENSE_REPLACEMENT_PENDING`, `SHARED_EXPENSE_STATE_CONFLICT` e `IDEMPOTENCY_KEY_REUSED` (ADR-065).

`expenseDate` admite hoy o cualquier fecha pasada dentro del intervalo contable. Hoy se calcula en la zona IANA del perfil de quien registra. Una fecha futura devuelve `400 VALIDATION_FAILED` con el campo `expenseDate`. La comprobación se hace al reservar una clave nueva. Un replay válido devuelve el identificador original. Los asientos del pagador y de los participantes usan la fecha del gasto.

El efectivo insuficiente devuelve `422 INSUFFICIENT_CASH`. Si la cuenta de fondeo está archivada, anular devuelve `409 FUNDING_ACCOUNT_ARCHIVED`. El pagador puede reactivarla y volver a solicitar la anulación.

El registro por el pagador y `CONFIRM_PAYER` exigen `accountId` de una cuenta o tarjeta propia activa. Quien registra para otro integrante omite la cuenta.

La confirmación del pagador, las respuestas de participantes y la anulación usan la ruta `commands`. Cada mutación se acota al actor y al hogar. La bandeja personal lista confirmaciones del pagador, respuestas a partes y confirmaciones de anulación pendientes para el actor con membresía activa. Admite el cursor `before` y devuelve hasta 50 tareas por página. El cursor opaco conserva la fecha y el identificador de orden de la última tarea. Sigue funcionando si esa tarea ya se resolvió y solo filtra las tareas del solicitante. Un cursor inválido devuelve `400 VALIDATION_FAILED` en el campo `cursor`. Cada tarea ordinaria incluye descripción, fecha, importe total, `payerId`, `payerName` y la parte del actor en `allocationMinor` (nula si el pagador no tiene parte). No incluye cuentas ni datos personales. El gasto del hogar expone `registeredById` y `registeredByName`: mientras está en `PENDING_PAYER`, el registrador que no es pagador puede anularlo. Un integrante sin permiso para `CONFIRM_PAYER`, `REJECT_PAYER` o `VOID` recibe `404 NOT_FOUND`. Un actor autorizado en un estado incompatible recibe `409 SHARED_EXPENSE_STATE_CONFLICT`. El registrador conserva el replay de su anulación original. La regla de reparto (`PUT .../default-split`) devuelve `400 VALIDATION_FAILED` en `body` para pesos inválidos y para integrantes retirados o ajenos; no usa 409 ni 422.

El espacio personal ofrece una vista paginada de los asientos propios originados por gastos compartidos. Expone la categoría personal, el consumo y la financiación como campos separados. Una reversión invierte el signo de los importes y conserva la categoría del original. Las vistas del hogar quedan sin acceso a esos vínculos. El historial general incluye los originales y contraasientos de consumo con `sharedExpense: {householdId, expenseId}`. Ese par permite consultar el detalle del gasto en el hogar. El importe del historial es la parte de consumo y `accountId` es nulo cuando la contrapartida es interna. En una misma fecha se ordenan primero los movimientos ordinarios y después los compartidos. La actividad específica conserva el importe financiado. La reversión ordinaria de un asiento compartido propio devuelve `409 SHARED_EXPENSE_REVERSAL_REQUIRED` y se resuelve por el comando de anulación del hogar.

En `shared-expense-activity`, una devolución tiene `kind=ADJUSTMENT`, consumo negativo en `expenseMinor` y financiación negativa en `fundedMinor` para el pagador. Los demás participantes tienen financiación cero. El contraasiento invierte ambos importes. En `transactions`, el UUID de la actividad permite consultar la parte propia de consumo. La devolución tiene `type=ADJUSTMENT`, `sharedExpense`, `adjustment=null` e importe negativo. El movimiento `REVERSAL` conserva el importe firmado del original y revierte su efecto. El filtro de cuenta incluye la cuenta que recibió la devolución y la de su reversión. Los adelantos sin consumo propio quedan fuera del historial general y de su paginación.

Las aportaciones suman por integrante los gastos `CONFIRMED` y `DISPUTED` financiados. `paidMinor` suma los pagos confirmados, `allocatedMinor` suma el reparto y `netMinor` resta el segundo del primero. Se incluyen integrantes activos sin actividad e integrantes retirados con aportaciones históricas vigentes. Los gastos pendientes de confirmación, rechazados o con anulación iniciada quedan fuera del cálculo.

La regla por defecto se consulta con membresía activa y solo un ADMIN puede reemplazarla. Comienza en `EQUAL` con pesos vacíos. `PERCENT` guarda pesos en puntos básicos que suman 10 000. Cuando un integrante incluido deja de estar activo, la consulta devuelve `EQUAL` mientras esa regla no sea aplicable. Editar la regla no modifica los gastos históricos.

## Registro e inicio de sesión

Ambas rutas reciben un único objeto JSON de hasta 8 KiB y exigen `Content-Type: application/json` y el control de origen del doc 05. El login admite únicamente `email` y `password`. El registro exige además `acceptedLegalVersion` con la fecha exacta de los textos aceptados. Todos son strings sin claves duplicadas. Ejemplo de registro

```json
{"email":"persona@example.test","password":"frase de ejemplo","acceptedLegalVersion":"2026-12-24"}
```

El email se recorta, pasa a minúsculas y normaliza la parte local a Unicode NFC. Admite hasta 254 caracteres, una sola arroba, ambas partes presentes y ningún espacio en el valor normalizado. La parte local excluye caracteres Unicode de control (`Cc`), de formato (`Cf`, incluidos los controles bidireccionales), sin asignar (`Cn`), de uso privado (`Co`) y sustitutos (`Cs`). En ambas partes se rechazan puntos iniciales, finales o consecutivos. El dominio debe contener al menos un punto. Sus etiquetas ASCII tienen de 1 a 63 caracteres entre `a-z`, `0-9` y guiones, con letras o dígitos en ambos extremos. Por ahora se admiten dominios ASCII sin conversión de nombres internacionalizados. El registro exige de 12 a 128 caracteres de contraseña. El inicio de sesión acepta entre 1 y 128 caracteres para contrastar credenciales existentes. Ambos limitan la contraseña a 512 bytes.

- `POST /api/v1/auth/register` devuelve 202 sin cuerpo ni cookie tanto para un registro nuevo como para un email duplicado. El alta provisiona usuario, credencial, aceptación legal, espacio personal en USD, membresía OWNER, cuentas de sistema del libro mayor y evento de verificación en una transacción.
- En el registro, `locale` es opcional. Admite exactamente `es` o `en` y se asume `es` al omitirlo. Un valor inválido devuelve 400. Determina `preferredLocale`, las categorías iniciales y el idioma de verificación y bienvenida. Un duplicado conserva intacta la cuenta existente.
- `POST /api/v1/auth/login` sin 2FA devuelve 204 y emite la cookie `__Host-amuniva_session`. Con 2FA devuelve 202 sin sesión y emite `__Host-amuniva_challenge` por cinco minutos. Enviar el mismo `email` y `code` a `POST /api/v1/auth/login/verify` con esa cookie para recibir la sesión (204). Una contraseña incorrecta, un email desconocido o una cuenta bloqueada, suspendida o cerrada reciben el mismo 401.
- Un 400 de validación incluye `error.details.fields` con los nombres de los campos inválidos, o `body` o `contentType` para el formato. El 429 incluye `Retry-After` en segundos. Las respuestas de las rutas de autenticación se sirven con `Cache-Control: no-store` incluso cuando se rechaza el origen.

## Sesión y cierre de sesión

Las tres rutas usan la cookie `__Host-amuniva_session` y devuelven `Cache-Control: no-store`. Los POST no requieren cuerpo y aplican el control de origen antes de validar la cookie.

- `GET /auth/session` devuelve 200 con `userId` (UUID público), `expiresAt` (vencimiento absoluto en UTC, RFC 3339), `preferredLocale` (obligatorio, `es` o `en`), `legalVersion` (fecha ISO) y `legalAcceptanceRequired` (booleano).
- `POST /auth/logout` devuelve 204 y borra la cookie. Una cookie ausente o inválida recibe la misma respuesta.
- `POST /auth/logout-all` requiere una sesión válida. Devuelve 204 y borra la cookie tras confirmar la revocación de todas las sesiones del usuario.
- Una sesión ausente o inválida en una ruta que exige autenticación devuelve 401 `UNAUTHENTICATED`. Si llegó una cookie de sesión inválida, la respuesta la borra con `Path=/; Secure; HttpOnly; SameSite=Lax; Max-Age=0` y una fecha vencida. Si falla el acceso a la base, la API devuelve 503 `AUTH_UNAVAILABLE` y conserva la cookie para permitir un reintento.

## Aceptación legal (AMU-101)

`POST /me/legal-acceptance` exige sesión, mismo origen y el único campo `{"acceptedLegalVersion":"2026-12-24"}`. Devuelve 204, incluso al repetir. No usa `Idempotency-Key`. Aplica la cuota general de escrituras por usuario. Un valor ausente, desconocido, antiguo o de tipo incorrecto da 400 `VALIDATION_FAILED`, también en registro. El cliente conserva la fecha de los documentos que mostró y no sustituye la versión al reintentar.

Si falta la evidencia vigente, la API devuelve 403 `LEGAL_ACCEPTANCE_REQUIRED` para toda operación autenticada salvo las siguientes, relativas a `/api/v1`. Los patrones GET también cubren HEAD según el router.

- `GET /auth/session`, `POST /auth/logout` y `POST /auth/logout-all`.
- `POST /me/legal-acceptance`, `GET /me/totp` y `POST /me/password`. Se puede verificar el segundo factor para una operación permitida. Configurar o deshabilitar el factor requiere aceptación.
- `POST /me/export`, `GET /me/deletion` y `POST /me/deletion`. Mantienen sus pruebas de identidad y límites. El ZIP v1 añade `legal_acceptances` en JSON y CSV con `text_version`, `recorded_at` y `source`.

Las rutas públicas siguen independientes de sesión, incluidas entrada y desafío, alta, recuperación, solicitud y confirmación públicas de verificación, baja de correo y sondas. La admisión del monitor sigue reservada al proxy. La SPA sirve `/terms` y `/privacy` sin pedir datos de cuenta. Perfil y todos los espacios están bloqueados hasta aceptar.

## Seguridad en Perfil (AMUNI-153)

Las rutas de seguridad de `/me` exigen sesión y devuelven `Cache-Control: no-store`. Las mutaciones requieren mismo origen. `POST /me/password` y `POST /me/email-change` reciben `currentPassword` y respectivamente `newPassword` o `newEmail`. Con 2FA activo también requieren `code`. Exigen una única `Idempotency-Key`. Repetir el intento en la misma sesión durante 60 minutos devuelve el éxito previo. Cambiar el contenido con la misma clave o reutilizar una reserva vencida aún pendiente de purga devuelve 409. Después de la purga se procesa como un intento nuevo. El 400 `INVALID_CREDENTIALS` mantiene la sesión. La contraseña nueva sigue la política de registro.

La solicitud de correo devuelve 202 aunque la dirección esté ocupada. Confirmar requiere `token` y devuelve 400 `INVALID_TOKEN` para enlaces inválidos, ajenos, vencidos, consumidos o en conflicto. Las demás escrituras correctas devuelven 204. Revocar un UUID ajeno, inválido o inactivo devuelve 404. La lista contiene únicamente `id`, `browser`, `createdAt`, `lastSeenAt` y `current`.

### Segundo factor web (ADR-063)

`GET /me/totp` devuelve `enabled` y `remaining`. Todos los POST de `/me/totp` requieren `Idempotency-Key`. El alta recibe `currentPassword` y devuelve `secret` en Base32. Confirmar en la misma sesión con `code` antes de diez minutos devuelve `codes` una sola vez. Regenerar exige `currentPassword` y `code` y entrega diez códigos nuevos. Las tres entregas devuelven 200 y sus repeticiones 409. La baja exige las mismas credenciales que la regeneración y devuelve 204. Los códigos de recuperación tienen 26 caracteres y solo se aceptan tras la activación.

## Verificación y recuperación (AMU-011)

Las cinco rutas POST exigen el mismo origen, `Content-Type: application/json`
y un único objeto de hasta 8 KiB. Rechazan claves desconocidas o duplicadas y
valores que no sean strings. Incluso los errores llevan `Cache-Control: no-store`.
`/email-verification/resend` exige un cuerpo JSON `{}` con
`Content-Type: application/json` (no acepta cuerpo vacío).

| Ruta bajo `/api/v1/auth` | Cuerpo | Respuesta |
|---|---|---|
| `/email-verification/request` | `{"email":"persona@example.test"}` | 202 sin cuerpo para todo correo válido, exista o no una cuenta activa y verificada, con tiempo mínimo constante. Solo encola si la cuenta está activa, sin verificar y con el bloqueo de cuenta obtenido (`SKIP LOCKED`); una fila bloqueada se trata como no elegible. |
| `/email-verification/resend` | `{}` | 202 sin cuerpo con sesión válida. Si ya está verificado, la cuenta está bloqueada por otra operación o está dentro del enfriamiento por cuenta, no encola otro correo. |
| `/email-verification/confirm` | `{"token":"…"}` | 204 tras verificar el correo. |
| `/password-reset/request` | `{"email":"persona@example.test"}` | 202 sin cuerpo para todo correo válido, exista o no una cuenta activa. |
| `/password-reset/confirm` | `{"token":"…","newPassword":"…"}` | 204 tras cambiar la contraseña y revocar todas las sesiones. Borra la cookie de sesión si llegó una. |

Los tokens son de uso único y se reciben desde el fragmento del enlace. Verificar
el correo o confirmar un cambio de contraseña no requiere sesión. Los tokens
desconocidos, vencidos, consumidos, malformados, de otro propósito o de una
cuenta inactiva reciben 400 `INVALID_TOKEN`. `newPassword` cumple la política
del registro. Una contraseña inválida devuelve 400 `VALIDATION_FAILED` sin
consumir el token. La recuperación no inicia una sesión y el estado de
verificación no impide iniciar sesión en una cuenta activa.

Solicitar o reenviar un enlace de verificación comparte un enfriamiento por
cuenta de 60 segundos y un máximo de tres solicitudes por hora (el registro
cuenta como la primera). Si se supera, la API responde 202 sin encolar para no
filtrar el estado de la cuenta. Emitir un token nuevo invalida los anteriores
no consumidos del mismo propósito; los reintentos del mismo evento del outbox
conservan el token y su clave de idempotencia.

Cada ruta tiene su propia cuota por IP y el reenvío aplica también una cuota por
sesión. La solicitud de recuperación tiene además una cuota global por
instancia de `API_PASSWORD_RESET_GLOBAL_LIMIT` solicitudes por 15 minutos
(100 por defecto) y la de verificación usa
`API_EMAIL_VERIFICATION_GLOBAL_LIMIT` con los mismos valores por defecto. El 429
`RATE_LIMITED` incluye `Retry-After`. Una sesión inválida o ausente al reenviar
devuelve 401 `UNAUTHENTICATED`.

## Perfil, avatar y preferencias

`GET /api/v1/me/profile` y `PATCH /api/v1/me/profile` devuelven 200 con `email` y `emailVerified` (booleano), ambos de solo lectura, `displayName` (string o `null`), `preferredLocale`, `timeZone`, `remindersEnabled` (booleano, `true` por defecto), `avatarIcon`, `avatarColor`, `weekStart` y `hideAmountsByDefault`. Ambas rutas usan el actor de la sesión y responden con `Cache-Control: no-store`. Los cambios se aplican al titular y conservan sus espacios y membresías. Se registra un único `PROFILE_CHANGED` por PATCH efectivo, sin valores.

El PATCH exige el mismo origen y un único objeto `application/json` de hasta 8 KiB, con al menos uno de los campos siguientes. Los campos omitidos conservan su valor.

- `displayName` admite `null` para borrar el nombre. Los strings se normalizan a NFC y se recortan los espacios de los extremos. El nombre resultante admite de 1 a 60 caracteres Unicode y hasta 240 bytes. Se rechazan las categorías Cc, Cf, Cn, Co, Cs, Zl y Zp, incluso en los extremos. Un nombre compuesto solo por espacios es inválido.
- `preferredLocale` admite exactamente `es` o `en`. Solo un cambio efectivo traduce en la misma transacción las categorías personales, incluidas las archivadas, cuyo tipo y nombre coinciden exactamente con el catálogo del idioma anterior. Si el destino ya existe para ese tipo según `lower(name)`, se conserva el nombre de origen. Los demás nombres, los identificadores, las asignaciones, los movimientos y el catálogo independiente del hogar permanecen intactos.
- `timeZone` admite nombres IANA ASCII de hasta 64 bytes que `time.LoadLocation` pueda resolver. Se excluye `Local`. La API incorpora `time/tzdata` para resolver zonas en la imagen distroless.
- `remindersEnabled` es booleano; desactiva o activa los recordatorios in-app del usuario. No admite `null`.
- `avatarIcon` y `avatarColor` usan los nombres enumerados en OpenAPI. Ambos admiten `null`. Con icono nulo se muestran iniciales sobre verde de marca. Con icono y color nulo se muestra el icono en verde de marca.
- `weekStart` admite `MONDAY` (predeterminado) o `SUNDAY`.
- `hideAmountsByDefault` es booleano y su valor inicial es `false`. Su efecto visual se implementará en AMUNI-140.

El `PATCH` pertenece al grupo `general`, limitado a 60 solicitudes por minuto por usuario autenticado (ADR-038); superar la cuota devuelve 429 `RATE_LIMITED` con `Retry-After`. Una sesión ausente, vencida o revocada devuelve 401 `UNAUTHENTICATED`. Un origen rechazado en un PATCH autenticado devuelve 403 `FORBIDDEN_ORIGIN`. Campos desconocidos o duplicados, tipos incorrectos, un objeto vacío o valores inválidos devuelven 400 `VALIDATION_FAILED` con `error.details.fields`.

## Espacios

- `GET /api/v1/spaces` devuelve 200 con un arreglo de espacios donde el usuario tiene membresía activa, ordenado por creación y luego por ID. Un listado vacío se representa como `[]`.
- `GET /api/v1/spaces/{spaceId}` devuelve 200 con un objeto del mismo formato para cualquier rol activo. Cada objeto contiene `id`, `kind`, `name`, `currencyCode` y `role`. Los tipos son `PERSONAL` y `HOUSEHOLD`, y los roles son `OWNER`, `ADMIN` y `MEMBER`.
- Ambas rutas exigen sesión válida y devuelven `Cache-Control: no-store`. Si falla una consulta de sesión o membresía, devuelven 503 `AUTH_UNAVAILABLE`.
- El detalle exige un UUID canónico en minúsculas. Un identificador malformado devuelve 404 `NOT_FOUND` sin consultar la membresía. Un espacio inexistente, ajeno o con membresía inactiva devuelve la misma respuesta en estado, cuerpo y encabezados, salvo el ID de solicitud.
- Cuando una ruta exige roles específicos, devuelve 403 `FORBIDDEN` únicamente tras verificar una membresía activa que no tiene un rol permitido.

### Gestión de hogares

| Ruta | Respuesta |
|---|---|
| `POST /api/v1/households` | 201 con el espacio y `Location` a su detalle. Acepta `{name}`, usa la moneda del espacio personal y crea la membresía ADMIN del actor. |
| `PATCH /api/v1/spaces/{spaceId}` | 200 con el espacio renombrado. Acepta `{name}`. |
| `GET /api/v1/spaces/{spaceId}/members` | 200 con un arreglo de integrantes activos ordenados por fecha de ingreso e ID interno. Contiene `id` (UUID público del usuario), `displayName` (puede ser `null`), `role`, `joinedAt` en UTC e `isSelf`. |
| `PATCH /api/v1/spaces/{spaceId}/members/{memberId}` | 204. Acepta `{role}` con `ADMIN` o `MEMBER`. |
| `DELETE /api/v1/spaces/{spaceId}/members/{memberId}` | 204. Marca al integrante como `REMOVED` y registra la fecha de retiro. |

El nombre tiene de 1 a 80 caracteres tras recortar espacios y rechaza controles. El POST exige una sola `Idempotency-Key`. La misma clave y nombre recortado devuelven el hogar vigente mientras el actor siga siendo integrante activo. Otro nombre con la misma clave devuelve 409 `IDEMPOTENCY_KEY_REUSED`. Una segunda membresía activa devuelve 409 `HOUSEHOLD_LIMIT_REACHED`.

Las rutas requieren sesión. Las escrituras exigen mismo origen y usan el grupo de límite `general`. Los cambios de un hogar existente requieren ADMIN y una membresía MEMBER activa recibe 403 `FORBIDDEN`. Un espacio personal, inexistente o ajeno devuelve 404 `NOT_FOUND`, igual que un integrante objetivo inexistente, inactivo o de otro hogar. Degradar al último ADMIN devuelve 409 `LAST_ADMIN`. El retiro propio devuelve 409 `HOUSEHOLD_SELF_REMOVAL`. Repetir un nombre o rol vigente deja el estado intacto. Los conflictos transitorios de bloqueo devuelven 503 `TRANSIENT_CONFLICT` y `Retry-After: 1`.

## Cuentas financieras personales

Las rutas de cuentas requieren sesión y membresía activa como titular del espacio PERSONAL. Devuelven JSON con `Cache-Control: no-store`. Un espacio ajeno, inexistente, HOUSEHOLD o con membresía inactiva devuelve 404 `NOT_FOUND`. Las rutas con `accountId` devuelven el mismo 404 para una cuenta ajena, inexistente o con identificador malformado o no canónico. Los identificadores son UUID canónicos en minúsculas.

- `GET /api/v1/spaces/{spaceId}/accounts` devuelve 200 con `{"accounts":[]}` o una lista de cuentas ordenada por creación e ID. El parámetro opcional `status` acepta una sola aparición con valor `ACTIVE`, `ARCHIVED` o `ALL`. Por omisión devuelve solo las activas. Un valor inválido, vacío o repetido devuelve 400 `VALIDATION_FAILED`.
- `GET /api/v1/spaces/{spaceId}/accounts/{accountId}` devuelve 200 con una cuenta activa o archivada.
- `POST /api/v1/spaces/{spaceId}/accounts` devuelve 201 con una cuenta y `Location: /api/v1/spaces/{spaceId}/accounts/{accountId}`.

Una cuenta contiene `id`, `name`, `type`, `class`, `status`, `includeInOverview`, `currency`, `balance`, `openingBalanceEditable`, `creditCard` y `createdAt`. La bandera `openingBalanceEditable` indica que la cuenta está activa y carece de movimientos visibles y de partidas distintas de aperturas y sus correcciones. Cuando vale `true`, `balance` es el saldo inicial vigente. El saldo decimal usa la escala de la moneda y se lee del libro mayor materializado. Es débitos menos créditos para activos y créditos menos débitos para pasivos. ADR-016 permite saldos negativos para BANK, OTHER_ASSET y pasivos. La contabilización en CASH exige un saldo final de al menos cero; un asiento que infringe esa regla devuelve 422 `INSUFFICIENT_CASH` (SQLSTATE `AM117`). La contabilización en RECEIVABLE exige un saldo pendiente de al menos cero; un asiento o ajuste que lo deje negativo devuelve 422 `RECEIVABLE_OVERPAYMENT` (SQLSTATE `AM122`). Para revertir un ingreso ya gastado puede ser necesario revertir primero los gastos posteriores. `creditCard` es `null` para los tipos distintos de `CREDIT_CARD`. Para tarjetas es un objeto con `limit` (string decimal o `null`), `statementDay` (1 a 31 o `null`), `paymentDueDay` (1 a 31 o `null`) y `color` (`green`, `sage`, `moss`, `clay`, `terracotta`, `sand`, `ocean`, `plum` o `charcoal`). Si un mes tiene menos días que el número configurado, la fecha calculada usa el último día del mes y el número guardado no cambia. El detalle de una cuenta `CREDIT_CARD` enriquece la respuesta con `installments` y `paymentObligationId` (obligación `ACTIVE` ligada a la tarjeta; `null` si no existe).

El POST de creación exige el mismo origen, un objeto `application/json` de hasta 8 KiB y un único encabezado `Idempotency-Key`. La clave admite de 1 a 180 caracteres ASCII, empieza con una letra o dígito y puede incluir puntos, guiones, guiones bajos y virgulillas en el resto. Se rechazan claves JSON duplicadas, campos desconocidos y valores `null`.

- `name` es obligatorio, se normaliza a NFC y se recortan espacios en los extremos. Admite de 1 a 60 caracteres gráficos Unicode y rechaza controles y caracteres de formato o sin asignar.
- `type` es obligatorio. `CASH`, `BANK`, `OTHER_ASSET` y `RECEIVABLE` son activos. `CREDIT_CARD`, `OTHER_LIABILITY`, `LOAN` e `INFORMAL_DEBT` son pasivos.
- `openingBalance` es obligatorio y admite cero. El valor declara cuánto tiene el usuario en un activo o cuánto debe en un pasivo. Se expresa como string decimal de dígitos ASCII, con punto opcional, sin signo, exponente ni espacios. La fracción no puede exceder la escala de la moneda y el máximo es 10¹⁴ unidades menores.
- `includeInOverview` es un booleano opcional que vale `true` por omisión. `creditCard` es un objeto opcional exclusivo de `CREDIT_CARD`. Todos sus campos son opcionales. `color` vale `green` por omisión. `limit` sigue las reglas de `openingBalance`, y los días deben ser enteros del 1 al 31.
- `loan` es un objeto obligatorio para `LOAN` e `INFORMAL_DEBT` y prohibido en otros tipos (ADR-041). Exige `creditor` (1–120 normalizado) y `originalAmount` positivo; para `LOAN` exige además `annualRate` (decimal ASCII de hasta 4 decimales, 0 a 999.9999), `termMonths` (1 a 600), `paymentDay` (1 a 31) y `startDate`; `installment` es opcional. Para `INFORMAL_DEBT` los opcionales admiten omitirse. Si se envía `disbursementAccountId`, debe ser una cuenta activa `ASSET` del espacio, `openingBalance` debe ser cero y se contabiliza un `LOAN_DISBURSEMENT` por `originalAmount` en la misma transacción; si no, la apertura representa la deuda vigente.
- `receivable` es un objeto obligatorio para `RECEIVABLE` y prohibido en otros tipos (ADR-042). Exige `debtor` (1–120 normalizado) y `originalAmount` positivo; `expectedDate` (1900-01-01 a 9999-12-31) y `note` (1–500) son opcionales. Sin `sourceAccountId`, `openingBalance` no puede superar `originalAmount` y representa lo que ya se debía. Con `sourceAccountId` (cuenta activa `ASSET` distinta de `RECEIVABLE`), `openingBalance` debe ser cero y se registra un `TRANSFER` por `originalAmount` desde esa cuenta en la misma transacción.

Una sesión ausente o inválida devuelve 401 `UNAUTHENTICATED`. Un POST autorizado para el espacio con origen rechazado devuelve 403 `FORBIDDEN_ORIGIN`. Los campos o claves de idempotencia inválidos devuelven 400 `VALIDATION_FAILED`. Un cuerpo superior a 8 KiB devuelve 413 `PAYLOAD_TOO_LARGE`. Repetir la clave con la misma solicitud normalizada devuelve el 201 original con el mismo cuerpo y `Location`. Reutilizarla con una solicitud distinta devuelve 409 `IDEMPOTENCY_KEY_REUSED`. La clave pertenece al actor y a la operación de creación. El hash incluye el espacio.

### Edición, archivo y reactivación (AMU-109)

- `PATCH /api/v1/spaces/{spaceId}/accounts/{accountId}` devuelve 200 con la cuenta actualizada. Requiere un objeto `application/json` de hasta 8 KiB con al menos un campo. `name` sigue las reglas de creación e `includeInOverview` admite un booleano. En tarjetas, `creditLimit` admite un string decimal con las reglas de `openingBalance`, y `statementDay` y `dueDay` admiten enteros del 1 al 31. Esos tres campos admiten `null` para borrar el dato. `cardColor` acepta un valor de la paleta y se devuelve como `creditCard.color`. Solo se auditan los cambios efectivos de metadatos, sin registrar el color ni modificar el libro mayor. Si todos los valores coinciden, se devuelve 200 sin actualizar la cuenta ni generar un evento. La respuesta conserva los nombres `creditCard.limit`, `creditCard.statementDay` y `creditCard.paymentDueDay`. Los campos omitidos conservan su valor. Se rechazan campos duplicados, desconocidos o inaplicables con 400 `VALIDATION_FAILED`.
- `POST /api/v1/spaces/{spaceId}/accounts/{accountId}/archive` y `POST /api/v1/spaces/{spaceId}/accounts/{accountId}/reactivate` aceptan cuerpo vacío o `{}` con tipo `application/json` cuando se envía el objeto. Devuelven 200 con la cuenta y son idempotentes. Repetir el estado solicitado devuelve la cuenta actual sin otro evento de auditoría. Se puede archivar con cualquier saldo tras liberar los apartados vigentes. El saldo y el historial siguen disponibles.
- Las tres escrituras requieren mismo origen y pertenecen al grupo `general`, limitado a 60 solicitudes por minuto por usuario autenticado (ADR-038). La edición también se permite en cuentas archivadas. En una edición concurrente del mismo campo se aplica el último cambio según el orden de bloqueo. Las cuentas de sistema quedan fuera de estas rutas.

### Corrección del saldo inicial (AMUNI-135)

`POST /api/v1/spaces/{spaceId}/accounts/{accountId}/opening-balance-correction` devuelve 200 con la cuenta actualizada. Exige mismo origen, `Content-Type: application/json`, una cabecera `Idempotency-Key` y un único objeto de hasta 8 KiB con `openingBalance`, un string con las mismas reglas del alta. Por ejemplo, `{"openingBalance":"123.45"}`. El alta de cuenta y la corrección de saldo inicial pertenecen al grupo `ledger`, limitado a 60 solicitudes por minuto por usuario autenticado (ADR-038).

- `400 VALIDATION_FAILED` para una clave, cuerpo o importe inválido. `404 NOT_FOUND` para una cuenta o un espacio no accesible.
- `409 OPENING_BALANCE_NOT_EDITABLE` si la cuenta está archivada, ya tiene actividad ajena a la apertura y sus correcciones, o el importe equivale al saldo inicial vigente.
- La clave se reserva para el actor y la operación de corrección. El hash incluye el espacio, la cuenta y el importe normalizado. Una solicitud equivalente devuelve 200 con la representación actual de la cuenta sin repetir la corrección. Una solicitud válida con la misma clave y otro hash devuelve `409 IDEMPOTENCY_KEY_REUSED`.

### Ajuste de saldo (AMUNI-136)

`POST /api/v1/spaces/{spaceId}/accounts/{accountId}/balance-adjustment` devuelve 201 con el movimiento `ADJUSTMENT` y `Location` a su detalle. Requiere sesión del titular del espacio personal, mismo origen y una sola `Idempotency-Key`. Usa el grupo `ledger` con 429 `RATE_LIMITED` y `Retry-After`. Un espacio o cuenta ajena, incluido un hogar, devuelve 404.

El cuerpo JSON de hasta 8 KiB exige `actualBalance` como string decimal firmado, con la escala de la moneda y rango `int64` en unidades menores. En pasivos, positivo expresa deuda y negativo crédito a favor. `effectiveDate` admite una fecha entre 1970-01-01 y hoy en la zona del perfil y aplica hoy cuando se omite. `note` es opcional y sigue la validación de la descripción de movimientos. La diferencia absoluta del movimiento admite hasta 10¹⁴ unidades menores. El efectivo negativo devuelve 422 `INSUFFICIENT_CASH`; el saldo pendiente negativo de una cuenta por cobrar devuelve 422 `RECEIVABLE_OVERPAYMENT`.

Los conflictos son 409 `ACCOUNT_ARCHIVED`, `BALANCE_ADJUSTMENT_UNAVAILABLE` si la cuenta aún admite corrección de apertura y `BALANCE_UNCHANGED` si no hay diferencia. La misma clave con un comando normalizado equivalente devuelve el 201 original. Si cambia el comando, devuelve 409 `IDEMPOTENCY_KEY_REUSED`. El ajuste aparece en Actividad y usa la ruta de reversión existente. El ajuste y su reversión exponen `adjustment.direction` (`INCREASE` o `DECREASE`) respecto al saldo de la cuenta, con signos opuestos. Los conflictos transitorios de PostgreSQL (40P01, 40001 o 55P03) devuelven 503 `TRANSIENT_CONFLICT` con `Retry-After: 1`; el cliente puede repetir la solicitud con la misma clave.

### Préstamos y otras deudas (AMUNI-138)

- `GET .../accounts/{accountId}/loan` devuelve detalles y resumen del préstamo (`pendingBalance`, `paidPercentage` de 0.00 a 100.00, totales pagados de capital/interés/cargos no revertidos, cuotas restantes estimadas, próxima fecha de pago y cuota sugerida); `PATCH .../loan` edita metadatos y audita `LOAN_DETAILS_UPDATED` solo en cambios efectivos.
- `GET .../loan/suggestion?date=YYYY-MM-DD` devuelve `{principal, interest, fees, total}` con interés mensual redondeado half-up, tasa NULL = 0, cuota configurada o francesa con las cuotas restantes (mínimo 1), capital acotado al pendiente y cargos en cero. `GET .../loan/schedule` devuelve hasta 600 filas informativas sin escribir en el libro mayor.
- `POST .../loan/payments` acepta `{accountId, principal, interest, fees, categoryId?, effectiveDate?, description?}` y devuelve 201 con el movimiento `LOAN_PAYMENT` y `Location`; `POST .../loan/disbursements` acepta `{accountId, amount, effectiveDate?, description?}`. Ambos exigen mismo origen, `Idempotency-Key` y el grupo `ledger`. Un acceso cruzado a préstamo, cuenta, categoría u obligación devuelve 404; los conflictos transitorios devuelven 503 `TRANSIENT_CONFLICT` con `Retry-After: 1`.
- `POST .../obligation-occurrences/{occurrenceId}/loan-payment` usa el mismo cuerpo de pago contra el `loanAccountId` de la obligación, contabiliza y marca pagada la ocurrencia en la misma transacción e idempotencia (204), y revertir el movimiento reabre la ocurrencia.

### Cuentas por cobrar personales (AMUNI-142)

- `GET .../accounts/{accountId}/receivable` devuelve el resumen de una cuenta `RECEIVABLE`: `debtor`, `originalAmount`, `expectedDate`, `note`, `pendingBalance`, `collectedPercentage` (0.00 a 100.00), `principalCollected`, `interestCollected`, `forgivenAmount` y `updatedAt`. `PATCH .../receivable` edita `debtor`, `originalAmount`, `expectedDate` y `note` (los dos últimos admiten `null`) y audita `RECEIVABLE_DETAILS_UPDATED` solo en cambios efectivos.
- `POST .../receivable/collections` acepta `{accountId, principal, interest, categoryId?, effectiveDate?, description?}` y devuelve 201 con el movimiento `RECEIVABLE_COLLECTION` y `Location`. `accountId` es el activo receptor (distinto de `RECEIVABLE`). El capital acredita la cuenta por cobrar y solo el interés acredita `INCOME` con la categoría `INCOME` opcional. Cobrar, condonar, transferir o revertir más de lo pendiente devuelve 422 `RECEIVABLE_OVERPAYMENT`. `POST .../receivable/lendings` acepta `{accountId, amount, effectiveDate?, description?}` y registra un `TRANSFER` desde la cuenta de origen hacia la cuenta por cobrar. Ambos exigen mismo origen, `Idempotency-Key` y el grupo `ledger`; los conflictos transitorios devuelven 503 `TRANSIENT_CONFLICT` con `Retry-After: 1`.
- Condonar usa `POST .../transactions` con `type: "EXPENSE"`, `accountId` igual a la cuenta por cobrar y una categoría de gasto; reduce el pendiente y cuenta en el presupuesto. El `POST .../transactions` genérico rechaza `RECEIVABLE_COLLECTION` e `INCOME` sobre `RECEIVABLE`.

### Compras a cuotas en tarjeta de crédito (AMUNI-143)

- `POST /api/v1/spaces/{spaceId}/accounts/{accountId}/installment-purchases` devuelve 201 con el `Movement` de la compra (`EXPENSE`) y `Location` a `/api/v1/spaces/{spaceId}/transactions/{transactionId}`. Registra en una misma transacción el gasto por el importe total y el plan inmutable con `Idempotency-Key`, mismo origen, grupo `ledger` (429 con `Retry-After`) y 404 uniforme para una tarjeta inexistente, ajena o no `CREDIT_CARD`; una tarjeta archivada devuelve 400 `VALIDATION_FAILED` en `accountId`. Acepta `{amount, installments, firstInstallmentDate?, annualRate?, installment?, categoryId?, effectiveDate?, description?}`: `installments` 2..60; `annualRate` tasa anual 0..999.9999 o omitida (tasa cero); `installment` positiva opcional (sugerida `floor(total/n)` con tasa cero y resto en la última, o francesa informativa con tasa); `firstInstallmentDate` opcional (por defecto la próxima fecha de pago de la tarjeta o el mismo día del mes siguiente); `effectiveDate` opcional hasta hoy en la zona del perfil; una fecha efectiva futura devuelve 400 `VALIDATION_FAILED`.
- `GET /api/v1/spaces/{spaceId}/accounts/{accountId}/installment-purchases` devuelve 200 con `{installmentPurchases: [...], nextCursor}` (cursor opaco ligado a espacio y tarjeta; `pageSize` 1..100, por defecto 20). Ordena por `effectiveDate` descendente y luego por inserción; excluye compras revertidas. Cada elemento expone `transactionId`, `accountId`, `amount`, `currency`, `effectiveDate`, `categoryId`, `description`, `installments`, `installment`, `firstInstallmentDate`, `annualRate`, `paidInstallments`, `pendingInstallments`, `pendingAmount`, `nextInstallmentDate`, `nextInstallmentAmount` y `createdAt`, derivados con el día civil del perfil.
- `GET /api/v1/spaces/{spaceId}/accounts/{accountId}` incluye `installments: {monthlyDue, activePlans, pendingAmount, pendingInstallments}` y `paymentObligationId` en tarjetas `CREDIT_CARD` (en otros tipos ambos son `null`; en el listado `paymentObligationId` también es `null`). `paymentObligationId` es la obligación `ACTIVE` ligada a la tarjeta, o la de menor id interno si hay varias; `Movement` expone `installmentPlan: {installments, installment, firstInstallmentDate, paidInstallments, annualRate}` en la compra (y `null` en movimientos sin plan). El plan no admite edición; para corregirlo se revierte la compra y se registra de nuevo.
- Las obligaciones con `cardAccountId` exponen `cardInstallmentsDue` en sus vencimientos y recordatorios con la suma de cuotas de la tarjeta que vencen en el mes civil de `dueDate`; `POST /obligation-occurrences/{occurrenceId}/card-payment` registra un `CARD_PAYMENT` normal y vincula el vencimiento en una transacción (ADR-036/ADR-043).

## Categorías personales

`GET /api/v1/spaces/{spaceId}/categories` devuelve 200 con `{"categories":[]}` o un arreglo de objetos con `id` (UUIDv7 público), `kind` (`EXPENSE` o `INCOME`), `name` y `active` (booleano). Incluye categorías activas y archivadas. Ordena por tipo (`EXPENSE` primero) y luego por el ID interno de creación.

El parámetro opcional `kind` acepta una sola aparición con valor `INCOME` o `EXPENSE`. Un valor inválido, vacío o repetido devuelve 400 `VALIDATION_FAILED`. La ruta exige sesión válida (401 `UNAUTHENTICATED`) y membresía activa como titular del espacio PERSONAL. Un ID malformado o un espacio inexistente, ajeno o HOUSEHOLD devuelve el mismo 404 `NOT_FOUND`. Todas las respuestas llevan `Cache-Control: no-store`.

Cada nuevo espacio personal recibe diez categorías de gasto y cuatro de ingreso con nombres en el idioma preferido del titular. El registro usa español si se omite `locale`. Al cambiar `preferredLocale`, el PATCH del perfil traduce las coincidencias exactas del catálogo y omite los destinos ocupados.

## Ingresos, gastos, transferencias y reversiones (AMU-026, AMU-028 y AMU-030)

Todas las rutas requieren sesión válida y membresía activa como titular del espacio PERSONAL. Un identificador de ruta malformado, un UUID con representación no canónica, un espacio HOUSEHOLD y un movimiento o espacio inexistente o ajeno devuelven el mismo 404 `NOT_FOUND`. Las respuestas usan JSON y `Cache-Control: no-store`. Los POST exigen mismo origen y exactamente una cabecera `Idempotency-Key` con la sintaxis y retención de las cuentas. El alta y la reversión pertenecen al grupo `ledger`, limitado a 60 solicitudes por minuto por usuario autenticado (ADR-038).

| Método | Ruta relativa a `/api/v1/spaces/{spaceId}` | Respuesta |
|---|---|---|
| POST | `/transactions` | 201 con el movimiento y `Location` al detalle |
| GET | `/transactions` | 200 con `{"transactions":[...],"nextCursor":null}` o un cursor en lugar de `null` |
| GET | `/transactions/{transactionId}` | 200 con el movimiento |
| PATCH | `/transactions/{transactionId}` | 200 con el movimiento actualizado |
| POST | `/transactions/{transactionId}/reversal` | 201 con la reversión y `Location` al detalle de la reversión |

El alta acepta un objeto JSON de hasta 8 KiB con esta forma.

```json
{
  "type": "EXPENSE",
  "accountId": "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0",
  "amount": "45.00",
  "effectiveDate": "2026-11-16",
  "categoryId": "0193d88a-a633-739d-997a-f41a630af065",
  "description": "Supermercado"
}
```

- `type` admite `INCOME`, `EXPENSE`, `TRANSFER` y `CARD_PAYMENT`. `INCOME` exige una cuenta activa de clase `ASSET` (CASH, BANK u OTHER_ASSET). `EXPENSE` admite además cuentas activas de clase `LIABILITY` (CREDIT_CARD, OTHER_LIABILITY, LOAN o INFORMAL_DEBT como cargo explícito; el selector de cuentas de la UI para gastos ordinarios excluye las cuentas de préstamo): una compra con tarjeta registra un único gasto y aumenta el saldo de deuda de la cuenta (débito `EXPENSE`, crédito pasivo). `INCOME` sobre una cuenta de pasivo devuelve 400 `VALIDATION_FAILED`.
- Para `TRANSFER` y `CARD_PAYMENT`, `accountId` identifica el origen de clase `ASSET` y `counterAccountId` identifica el destino obligatorio. Se exige que ambas cuentas sean activas, distintas, de la misma moneda y del espacio `PERSONAL` autorizado. Se debe omitir `categoryId`. La transferencia exige un destino `ASSET`. El pago exige un destino `CREDIT_CARD`, por lo que `OTHER_LIABILITY` devuelve 400 `VALIDATION_FAILED`. Ambos tipos acreditan el origen y debitan el destino sin partidas de ingreso ni gasto. Un pago puede dejar un crédito a favor en la tarjeta. Si deja la cuenta `CASH` por debajo de cero, devuelve 422 `INSUFFICIENT_CASH`; si deja una cuenta `RECEIVABLE` por debajo de cero, devuelve 422 `RECEIVABLE_OVERPAYMENT`.
- `amount` es un string decimal positivo, con escala máxima según la moneda y tope de 10¹⁴ unidades menores. Para USD, `"45"` y `"45.00"` representan el mismo importe. La respuesta usa la escala fija de la moneda.
- `effectiveDate` es una fecha civil válida `YYYY-MM-DD`, desde 1970-01-01 hasta el día actual inclusive según `users.time_zone`. La reversión toma la fecha actual en esa misma zona horaria.
- `categoryId` es opcional y admite el UUID público de una categoría activa del mismo espacio y tipo. Para ingresos y gastos, los IDs de cuenta o categoría ajenos e inexistentes devuelven el mismo 400 `VALIDATION_FAILED` para el campo correspondiente. También se rechazan cuentas no admitidas y categorías archivadas o de tipo incompatible. En transferencias y pagos de tarjeta, se rechazan identificadores iguales con 400 `VALIDATION_FAILED` antes de consultar las cuentas. Con identificadores distintos, un origen o destino ajeno o inexistente devuelve 404 `NOT_FOUND`. Una cuenta archivada, una clase no admitida o monedas incompatibles devuelven 400 `VALIDATION_FAILED`.
- `description` es opcional. Se normaliza a NFC y se recortan espacios externos. Si se envía, debe contener de 1 a 500 caracteres después de normalizar. Se rechazan caracteres de control, de formato, sin asignar y otros caracteres no gráficos.
- Se exige `Content-Type: application/json` para los cuerpos JSON. El alta rechaza claves desconocidas, duplicadas o valores `null`. La reversión acepta un cuerpo vacío o `{}`.
- Un reintento con la misma clave y solicitud canónica devuelve 201 con el mismo ID. Si hubo una edición posterior, la respuesta refleja los metadatos vigentes. El alta mantiene `reversedBy: null` en su respuesta, incluso después de una reversión. La clave se vincula al actor y a la operación. Alta y reversión tienen claves independientes.

El movimiento contiene `id`, `type`, `accountId`, `counterAccountId`, `categoryId`, `amount`, `currency`, `effectiveDate`, `description`, `reversalOf`, `reversedBy`, `obligationPayment`, `adjustment`, `loanPayment`, `receivableCollection` y `createdAt` (ISO 8601 UTC). Los identificadores de recursos son UUID públicos. `categoryId`, `description`, `reversalOf`, `reversedBy`, `obligationPayment`, `adjustment`, `loanPayment` y `receivableCollection` pueden ser `null`. `obligationPayment` expone `{occurrenceId, obligationId, obligationName, dueDate}` cuando el movimiento paga un vencimiento del mismo espacio y titular, y es `null` si no está vinculado o tras desvincularlo o revertirlo; se resuelve en la lectura con un LEFT JOIN acotado por espacio, sin ampliar el acceso de la ruta. `loanPayment` expone `{principal, interest, fees, categoryId}` en `LOAN_PAYMENT` y en su `REVERSAL` (ADR-041). `receivableCollection` expone `{principal, interest, categoryId}` en `RECEIVABLE_COLLECTION` y en su `REVERSAL` (ADR-042). `counterAccountId` contiene el destino en las transferencias, los pagos de tarjeta y sus reversiones, la cuenta de préstamo en movimientos `LOAN_*`, la cuenta por cobrar en `RECEIVABLE_COLLECTION`, y es `null` en ingresos, gastos y sus reversiones. En un detalle leído tras revertir, `reversedBy` apunta al movimiento de tipo `REVERSAL`, que enlaza el original en `reversalOf`. La reversión ordinaria tiene importe positivo y conserva moneda y referencias de cuenta, con categoría y descripción nulas. Para revertir una transferencia o un pago de tarjeta ambas cuentas deben seguir activas. El asiento inverso debita el origen y acredita el destino. En ingresos y gastos, la reversión exige que la cuenta original siga activa y sea compatible con el tipo original: activo para `INCOME`, activo o pasivo para `EXPENSE` (incluidas compras con tarjeta). Las cuentas archivadas deben reactivarse antes de registrar nuevos movimientos o reversiones que las involucren. Un intento devuelve 400 `VALIDATION_FAILED`.

El historial ordena por fecha efectiva descendente. Dentro del día aparecen primero los movimientos ordinarios y luego los compartidos, cada grupo en orden de inserción descendente. Todos los filtros de query son opcionales y se combinan con AND:

- `accountId`: UUID canónico en minúsculas. Coincide con la cuenta primaria o con la contraparte, por lo que incluye transferencias, pagos de tarjeta y sus reversiones en ambos lados. Una cuenta ajena o inexistente devuelve 200 con `{"transactions":[],"nextCursor":null}`, igual que un UUID desconocido; no se usa 404 ni otro estado para no crear un oráculo de existencia.
- `categoryId`: UUID canónico en minúsculas. Coincide con la categoría del movimiento dentro del espacio autorizado, incluida la categoría de `loan_payment_details` en `LOAN_PAYMENT` y la de `receivable_collection_details` en `RECEIVABLE_COLLECTION`. Las transferencias, pagos de tarjeta y reversiones ordinarias carecen de categoría. La devolución tiene su propia categoría personal. Una reversión compartida conserva la categoría del asiento que revierte. Una categoría ajena o inexistente devuelve la misma lista vacía 200.
- `type`: un único parámetro `type` con uno o varios valores separados por comas, sin espacios: `INCOME`, `EXPENSE`, `TRANSFER`, `CARD_PAYMENT`, `ADJUSTMENT`, `LOAN_PAYMENT`, `LOAN_DISBURSEMENT`, `RECEIVABLE_COLLECTION` o `REVERSAL` (por ejemplo `type=INCOME,EXPENSE`). Repetir el parámetro, dejar un valor vacío, usar mayúsculas distintas, valores desconocidos o duplicados devuelve 400 `VALIDATION_FAILED`. El orden de la lista se normaliza como conjunto para la huella del cursor.
- `from` / `to`: fechas civiles válidas `YYYY-MM-DD`, inclusivas sobre `effectiveDate`, entre `0001-01-01` y `9999-12-31`; `from` no puede ser posterior a `to`.
- `limit`: opcional, de 1 a 100 (50 por defecto). No forma parte de la huella del cursor, por lo que puede cambiar entre páginas.

Cualquier parámetro desconocido, con encoding inválido o repetido indebidamente devuelve 400 `VALIDATION_FAILED` con `error.details.fields`. Los filtros no alteran el 404 uniforme de un espacio ajeno, HOUSEHOLD o inexistente.

Para seguir, se envía el `nextCursor` anterior en `cursor`. El cursor es opaco y versionado, usa base64url sin relleno y referencia un movimiento del espacio autorizado. La versión 2 incluye una huella de 16 bytes (SHA-256 truncado) de los filtros normalizados (`accountId`, `categoryId`, `type`, `from`, `to`): reutilizar un cursor con filtros distintos devuelve 400 `VALIDATION_FAILED`. Los cursores de la versión 1 anterior a AMU-029 se aceptan solo sin filtros; si se combinan con algún filtro devuelven 400. Un formato inválido, una versión desconocida o una referencia inexistente o ajena devuelve 400 `VALIDATION_FAILED`.

El importe, la fecha efectiva, las cuentas y el tipo se corrigen revirtiendo el movimiento confirmado y registrando uno nuevo. La reversión aparece en el historial con `type=REVERSAL` y `reversalOf` apuntando al original. El original muestra `reversedBy`.

`PATCH /api/v1/spaces/{spaceId}/transactions/{transactionId}` edita los metadatos según ADR-032 y devuelve 200 con el mismo objeto del GET. Requiere sesión del titular del espacio personal, mismo origen y el tipo de contenido `application/json`. Un espacio o movimiento ajeno, inexistente o malformado devuelve 404 uniforme. La ruta pertenece al grupo `general`, limitado a 60 solicitudes por minuto por usuario autenticado (ADR-038); superar la cuota devuelve 429 `RATE_LIMITED` con `Retry-After` antes de leer el cuerpo, y el control de origen se evalúa antes del limitador.

- El cuerpo debe contener al menos un campo. Se rechazan campos duplicados o desconocidos con 400 `VALIDATION_FAILED`.
- `categoryId` solo se admite en ingresos y gastos. Acepta un UUID público de categoría activa del mismo espacio y tipo, o `null` para quitarla. Una categoría ajena, inexistente, archivada o incompatible devuelve 400.
- `description` sigue la validación del alta. Debe ser un string de 1 a 500 caracteres gráficos después de normalizar a NFC y recortar espacios. Omitir un campo conserva su valor.
- Los tipos editables son `INCOME`, `EXPENSE`, `TRANSFER` y `CARD_PAYMENT`. Una reversión, un movimiento revertido, una cuenta vinculada archivada, `OPENING` o cualquier otro tipo fuera de ese catálogo devuelve 409 `MOVEMENT_NOT_EDITABLE`.
- El PATCH aplica asignaciones parciales sin `Idempotency-Key` ni `If-Match`. La edición efectiva se audita con los campos cambiados y sus identificadores, sin guardar los valores. Repetir la edición con los mismos valores devuelve 200 sin agregar auditoría.
- Al revertir un movimiento que pagó una obligación personal, el vencimiento vuelve a `PENDING` en la misma transacción (ADR-036). Para gastos compartidos (EP-08 / AMU-114) sigue vigente la futura restricción de ADR-032.

Además de los errores comunes, la API responde con los siguientes códigos.

| Estado | Código | Causa |
|---|---|---|
| 409 | `IDEMPOTENCY_KEY_REUSED` | Misma clave y operación con otra solicitud canónica |
| 409 | `ALREADY_REVERSED` | El original ya tiene una reversión |
| 409 | `MOVEMENT_NOT_EDITABLE` | Reversión, original revertido, cuenta vinculada archivada o tipo fuera del catálogo editable, incluido `OPENING` |
| 409 | `NOT_REVERSIBLE` | Se intentó revertir una reversión u otro tipo fuera de este flujo |
| 422 | `INSUFFICIENT_CASH` | El asiento de alta o reversión dejaría el efectivo por debajo de cero |
| 422 | `RECEIVABLE_OVERPAYMENT` | El asiento, ajuste, cobro, condonación, transferencia o reversión dejaría una cuenta por cobrar por debajo de cero |

## Invitaciones de hogar (AMU-052/053)

Las rutas de administración cuelgan de `/api/v1/spaces/{spaceId}/invitations` y exigen rol ADMIN activo; un MEMBER recibe 403 y un espacio ajeno o personal 404. Las rutas del invitado cuelgan de `/api/v1/household-invitations` y exigen sesión con correo verificado; un correo sin verificar recibe 403 `EMAIL_NOT_VERIFIED` y un token o invitación inválida, vencida, usada o de otro correo recibe el mismo 404 `NOT_FOUND`. Las escrituras exigen mismo origen. Las rutas de token (`preview`, `accept` y `decline` por token) comparten el grupo autenticado más estricto existente (`reminders`, 30/min); el resto de mutaciones usa el grupo `general` (60/min) y declara 429 con `Retry-After`.

| Método y ruta | Resultado |
|---|---|
| `GET /api/v1/spaces/{spaceId}/invitations` | 200 con invitaciones PENDING vigentes (`id`, `email`, `createdAt`, `expiresAt`). Las vencidas no aparecen. |
| `POST /api/v1/spaces/{spaceId}/invitations` | 201 con la invitación creada; cuerpo `{email}`, requiere `Idempotency-Key`. La huella idempotente incluye el hogar, por lo que reutilizar la misma clave en otro hogar devuelve 409 `IDEMPOTENCY_KEY_REUSED`. Caducidad de 7 días. Rechaza integrantes activos con 409 `HOUSEHOLD_MEMBER_EXISTS`, capacidad `activos + PENDING vigentes >= 6` con 409 `HOUSEHOLD_FULL`, tope comercial inferior con 409 `PLAN_LIMIT_REACHED`, PENDING vigente duplicada con 409 `INVITATION_ALREADY_PENDING`, enfriamiento de 60 s por hogar y correo o más de 5 envíos por hogar en una hora con 429 y `Retry-After`. Si la invitación PENDING previa del mismo correo estaba vencida, la marca `EXPIRED` e inserta otra. |
| `POST /api/v1/spaces/{spaceId}/invitations/{invitationId}/resend` | 201 con la nueva invitación. En la misma transacción pasa la anterior a `REVOKED` (o `EXPIRED` si estaba vencida) e inserta otra con token y vencimiento nuevos. Aplica los mismos límites con 429 sin modificar la invitación si se rechaza; una invitación no PENDING devuelve 409 `INVITATION_STATE_CONFLICT`. |
| `DELETE /api/v1/spaces/{spaceId}/invitations/{invitationId}` | 204 al pasar una PENDING a `REVOKED`. Una ya respondida o revocada devuelve 409 `INVITATION_STATE_CONFLICT`. |
| `GET /api/v1/household-invitations` | 200 con invitaciones PENDING vigentes para el correo verificado del actor (`id`, `householdName`, `inviterName`, `expiresAt`). |
| `POST /api/v1/household-invitations/preview` | 200 con `{householdName, inviterName, expiresAt}` para el token vigente del correo verificado; si no, 404 uniforme. El token viaja en el cuerpo. |
| `POST /api/v1/household-invitations/accept` y `/decline` | 204. Cuerpo `{token}`. Aceptar bloquea el hogar y la invitación, revalida capacidad y que el actor no tenga otro hogar activo (409 `HOUSEHOLD_LIMIT_REACHED`), crea o reactiva la membresía `MEMBER` y registra el evento; rechazar pasa a `DECLINED`. |
| `POST /api/v1/household-invitations/{invitationId}/accept` y `/decline` | 204. Misma semántica por identificador para las invitaciones del correo verificado del actor. |

El token nunca se devuelve en las respuestas: el worker deriva 32 bytes por HMAC-SHA256, guarda solo el SHA-256 y envía el enlace con el token en el fragmento `#token=`. Aceptar o rechazar por ID una invitación dirigida a otro correo devuelve el mismo 404 byte a byte que un ID inexistente. Retirar a un integrante (`DELETE /api/v1/spaces/{spaceId}/members/{memberId}`) revoca en la misma transacción las invitaciones PENDING del hogar dirigidas a su correo. Los errores nuevos del contrato son `HOUSEHOLD_FULL`, `HOUSEHOLD_MEMBER_EXISTS`, `INVITATION_ALREADY_PENDING`, `INVITATION_STATE_CONFLICT` y `EMAIL_NOT_VERIFIED`.

## Errores

En escrituras financieras, de planificación y de hogar, los conflictos de PostgreSQL `40P01`, `40001` y `55P03` devuelven 503 `TRANSIENT_CONFLICT` con `Retry-After: 1`. Esto incluye los bloqueos previos, la reserva idempotente y la confirmación. El reintento conserva la clave y la solicitud originales.

```json
{"error":{"code":"CURRENCY_MISMATCH","message":"La moneda no coincide.","requestId":"req_123","details":{}}}
```

Familias: AUTH/FORBIDDEN/NOT_FOUND; INVALID_AMOUNT/CURRENCY_MISMATCH; IDEMPOTENCY_CONFLICT; UNBALANCED_JOURNAL; CONCURRENT_MODIFICATION; ALLOCATION_MISMATCH; ALREADY_REVERSED. Nunca devolver SQL/stacktrace ni revelar existencia de recurso de otro espacio. En Go, los errores de dominio se mapean a códigos estables en un único punto (no `err.Error()` hacia el cliente).

| Estado HTTP | Código |
|---|---|
| 400 | `INVALID_REQUEST`, `VALIDATION_FAILED`, `INVALID_TOKEN` |
| 401 | `INVALID_CREDENTIALS`, `UNAUTHENTICATED` |
| 403 | `FORBIDDEN_ORIGIN`, `FORBIDDEN` |
| 404 | `NOT_FOUND` |
| 405 | `METHOD_NOT_ALLOWED` |
| 413 | `PAYLOAD_TOO_LARGE` |
| 429 | `RATE_LIMITED` |
| 500 | `INTERNAL_ERROR` |
| 503 | `NOT_READY`, `AUTH_UNAVAILABLE` |

Los errores incluyen `Content-Type: application/json; charset=utf-8` y
`X-Content-Type-Options: nosniff`. El 405 conserva el encabezado `Allow`.
La API devuelve `X-Request-ID` y lo copia a `error.requestId`. Acepta un
único ID de entrada de 1 a 64 caracteres ASCII, con primera letra o dígito
y el resto entre letras, dígitos, guiones y guiones bajos.

## Salud

Endpoints operativos, fuera de `/api` (no forman parte del contrato de
negocio):

| Método | Ruta | Respuesta |
|---|---|---|
| GET | `/health/live` | 200 `{"status":"ok"}` sin tocar dependencias |
| GET | `/health/ready` | 200 `{"status":"ok"}` si PostgreSQL responde; 503 `NOT_READY` si no |

- Ambos responden `Cache-Control: no-store`, `Content-Type:
  application/json; charset=utf-8` y `X-Content-Type-Options: nosniff`.
- `/health/ready` hace `Ping` al pool con `API_READY_TIMEOUT` (1s por
  defecto; la configuración rechaza valores no positivos, mayores que
  `API_WRITE_TIMEOUT` o superiores a 2s). El resultado se reutiliza durante
  1s y las sondas concurrentes comparten un único ping en vuelo mediante un
  canal de sincronización, sin dependencias nuevas, para evitar estampidas
  contra la base de datos. El ping no se cancela si desaparece el cliente
  que lo originó; su resultado se cachea siempre.
- El 503 usa el sobre de error común (`{"error":{"code":"NOT_READY",…}}`) y
  nunca incluye el error del driver, el host, el usuario, el SQL ni el DSN.
  El fallo se registra en el servidor con un mensaje genérico y el tipo de
  error, no con su texto.
- Las sondas correctas de `/health/*` no se escriben en el access log. Los
  fallos (por ejemplo 503) sí se registran para que una instancia no sana
  sea observable.

## Reglas API

- `amount.minor` es string decimal entero, positivo o no negativo según operación, con el mismo tope que la BD (10¹⁴ unidades menores, doc 03). En Go se parsea con `strconv.ParseInt` a `int64` y se rechaza lo que desborde; nunca pasa por `float64`. En el frontend se trata como string o `bigint`, nunca `number`.
- Decodificación JSON estricta: `DisallowUnknownFields`, límite de tamaño de body (`http.MaxBytesReader`) y validación explícita antes de llegar al dominio.
- Fechas efectivas `YYYY-MM-DD`; `created_at` ISO UTC; timezone configurable para vencimientos.
- Historial con paginación por cursor (`effective_date`,`id`) y filtros autorizados.
- `Idempotency-Key` requerido para POST financiero; hash de payload normalizado vinculado a actor+operación.
- `public_id` UUIDv7 para transacciones/expenses/settlements; ID BIGINT interno nunca publicado.
- Timeouts del servidor HTTP configurados (`ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`) y `context` propagado hasta las queries.
- `/health/live` sin DB para liveness; `/health/ready` verifica dependencias mínimas con protección adecuada.

## Presupuestos mensuales (AMU-034/035/036)

Rutas bajo `/api/v1/spaces/{spaceId}/budgets`. Requieren sesión del titular del espacio personal. Las escrituras requieren mismo origen. El ID de un presupuesto o categoría ajena se trata como inexistente (404).

Las mutaciones de presupuestos están limitadas a 60 solicitudes por minuto por usuario autenticado en el grupo `general` (ADR-038) y declaran 429 `RATE_LIMITED` con `Retry-After`; las lecturas omiten 429. Los límites de identidad siguen aplicándose en sus propias rutas.

| Método y sufijo | Resultado |
|---|---|
| `GET ?from=YYYY-MM&to=YYYY-MM` | 200 con `budgets` ordenados por mes. Ambos extremos son obligatorios e inclusivos, con un máximo de 24 meses. |
| `POST` | 201 con los metadatos del presupuesto y su `Location`. Requiere una única `Idempotency-Key`. |
| `GET /{budgetId}` | 200 con metadatos, asignaciones, gasto `unbudgeted` y `totals` calculados en el mismo snapshot. |
| `PATCH /{budgetId}` | 204. Requiere `totalLimit`, con `null` para quitarlo. |
| `PUT /{budgetId}/allocations/{categoryId}` | 204. Crea o reemplaza el importe de la única asignación de esa categoría. |
| `DELETE /{budgetId}/allocations/{categoryId}` | 204 si existía la asignación y 404 si falta. |
| `DELETE /{budgetId}` | 204. Elimina el presupuesto y sus asignaciones. Los movimientos y la auditoría se conservan. |

El cuerpo de creación contiene `period` y opcionalmente `totalLimit` y `copyFromPrevious`. Se aceptan meses desde 60 meses antes hasta 12 meses después del mes civil actual del perfil, ambos inclusive. Un periodo duplicado devuelve 409 `BUDGET_PERIOD_EXISTS`. La misma clave con un comando normalizado equivalente devuelve 201 y los metadatos vigentes del mismo presupuesto. Una clave reutilizada con otros datos devuelve 409. Si se eliminó el presupuesto original, repetir su clave devuelve 404 mientras la reserva siga vigente.

Copiar toma el tope y las asignaciones activas del último presupuesto anterior. Sin antecedente se crea sin asignaciones. Si el cuerpo incluye un tope, este prevalece. Las categorías de ingreso y las categorías archivadas sin asignación existente devuelven 400 `VALIDATION_FAILED` al intentar asignarlas. Una asignación que ya existe puede permanecer, editarse o eliminarse después del archivo.

Los importes de entrada son cadenas decimales positivas de hasta 10¹⁴ unidades menores. Todas las salidas monetarias son cadenas de escala fija con `currency` común al presupuesto. `allocations` devuelve por categoría `allocated`, `spent`, `available` y `overspent`. `totals.spent` incluye `unbudgeted.spent`. El gasto del mes, con o sin asignación, puede ser negativo por devoluciones compartidas. El disponible total es `totalLimit - totals.spent`, o `null` si falta el tope. `totals.allocationsExceedTotal` señala que la suma asignada supera el tope.

### Presupuestos del hogar (AMUNI-155, ADR-064)

`/api/v1/spaces/{spaceId}/household-budgets` ofrece los mismos métodos y sufijos de la tabla anterior a ADMIN y MEMBER activos del hogar. La creación usa `Idempotency-Key` y admite copia. El detalle añade `version`, el catálogo `categories` con gasto y aportes por categoría, los aportes totales `contributions`, los pagos sin clasificar por integrante en `uncategorized` y la lista de pagos compartidos `expenses`. Un aporte lleva `paid` decimal y `former`. Para integrantes activos se incluye una clave estable `memberKey` específica del hogar y, si existe, `displayName`. El grupo de exintegrantes omite ambos campos.

Todas las mutaciones de un presupuesto existente exigen una única cabecera `Budget-Version` con la versión leída. En 409 `BUDGET_VERSION_CONFLICT`, consultar de nuevo antes de editar. `PUT /{budgetId}/expenses/{expenseId}` recibe `{"categoryId":"<uuid>"}` o `{"categoryId":null}` y devuelve 204. Solo acepta gastos vigentes del mes del presupuesto y categorías de ese hogar. Los recursos ajenos y las membresías inactivas devuelven 404.

Con una versión vigente, repetir el mismo tope, importe de asignación o clasificación devuelve 204 sin cambiar la versión ni la fecha de actualización y sin registrar otro evento de auditoría. El presupuesto personal también devuelve 204 sin auditar una edición sin cambios. En ambos ámbitos, `DELETE /{budgetId}/allocations/{categoryId}` devuelve 404 cuando la asignación ya no existe.

## Obligaciones recurrentes (AMU-037/038/039)

Las rutas cuelgan de `/api/v1/spaces/{spaceId}`. Requieren sesión y titularidad activa del espacio personal. Las escrituras exigen mismo origen. Un espacio del hogar o recurso ajeno devuelve 404. Las mutaciones comparten un límite de 60 solicitudes por minuto por usuario autenticado (ADR-038) y devuelven 429 `RATE_LIMITED` con `Retry-After` al superarlo.

| Método y sufijo | Resultado |
|---|---|
| `GET /obligations?cursor=…` | 200 con `obligations` y `nextCursor`. Incluye los tres estados. |
| `POST /obligations` | 201 con el objeto creado y `Location`. Requiere `Idempotency-Key`. |
| `GET /obligations/{obligationId}` | 200 con metadatos de la obligación. |
| `PATCH /obligations/{obligationId}` | 204. Actualiza campos enviados. Si llega `recurrence`, reemplaza la regla completa. En una obligación archivada, devuelve 204 si todos los campos conservan su valor (incluido `null` donde ya era `null`) y 409 ante cualquier cambio efectivo. |
| `DELETE /obligations/{obligationId}` | 204. Archiva de forma idempotente. |
| `GET /obligation-occurrences?from=…&to=…&status=…&cursor=…` | 200 con `occurrences` y `nextCursor`. |
| `GET /obligation-occurrences/summary?monthFrom=…&monthTo=…&overdueFrom=…&overdueTo=…` | 200 con `month` y `overdueCount` sin paginación. |
| `PATCH /obligation-occurrences/{occurrenceId}` | 204. Ajusta `expectedAmount` de un pendiente. |
| `POST /obligation-occurrences/{occurrenceId}/link` | 204. Vincula `transactionId` mediante `Idempotency-Key`. |
| `DELETE /obligation-occurrences/{occurrenceId}/link` | 204. Desvincula un vencimiento pagado y lo devuelve a pendiente. |
| `POST /obligation-occurrences/{occurrenceId}/pay` | 204. Crea y vincula un gasto con `accountId`, `categoryId` opcional, `amount`, `effectiveDate` y `description` opcional. Requiere `Idempotency-Key`. |
| `POST /obligation-occurrences/{occurrenceId}/card-payment` | 204. Crea y vincula un `CARD_PAYMENT` hacia la tarjeta de la obligación con `accountId`, `amount`, `effectiveDate` y `description` opcionales. Requiere `Idempotency-Key`; la cuenta origen debe ser activa `ASSET` y la tarjeta estar activa. Errores de acceso cruzado devuelven 404 y los conflictos transitorios 503 `TRANSIENT_CONFLICT`. |
| `POST /obligation-occurrences/{occurrenceId}/skip` | 204. Omite un vencimiento pendiente. |
| `DELETE /obligation-occurrences/{occurrenceId}/skip` | 204. Devuelve un vencimiento omitido a pendiente. |

Al crear se exigen `name`, `expectedAmount`, `recurrence` y `startDate`. La regla admite `WEEKLY` con `dayOfWeek` ISO (lunes = 1), `MONTHLY` con `dayOfMonth` y `YEARLY` con `monthOfYear` y `dayOfMonth`. Las frecuencias usan `interval` de 1 a 12. El estado inicial por defecto es `ACTIVE`. `cardAccountId` es opcional y excluyente con `loanAccountId`; solo admite una tarjeta `CREDIT_CARD` activa del mismo espacio. En PATCH, `null` borra `categoryId`, `suggestedAccountId`, `loanAccountId`, `cardAccountId`, `endDate` o `reminderDays`. Se requiere antelación de 0 a 30 días cuando `reminderEnabled` es verdadero.

El listado de vencimientos exige `from` y `to` inclusivos, con un máximo de 366 días, y acepta un estado opcional. Las páginas de hasta 100 elementos se ordenan por fecha y UUID. Usar el `nextCursor` con los mismos filtros. Para las obligaciones activas se completa la proyección desde la fecha de inicio o el día siguiente a la cobertura ya materializada, con un máximo de 366 días hacia atrás. Termina 90 días después de hoy o en la fecha de fin si llega antes, en la zona del perfil. Las consultas de rangos pasados también activan la recuperación si intersectan esa ventana. Si en la ventana todas las obligaciones activas ya están cubiertas, la lectura no bloquea obligaciones ni inserta vencimientos. Las obligaciones pausadas o archivadas no recuperan fechas. Un pendiente anterior a hoy se muestra como atrasado. Los pagados y omitidos se conservan, al igual que todos los vencimientos ya materializados fuera de la ventana. Cada vencimiento incluye `cardAccountId` y `loanAccountId` de su obligación en el mismo espacio personal. Como máximo uno tiene valor. La web resuelve la miniatura entre las cuentas ya visibles en cada vista, incluso si la obligación está en otra página. Los diálogos de pago y vínculo siguen consultando la obligación vigente por ID. Cada vencimiento indica `expectedAmount`, `paidAmount`, `paidAt`, `transactionId` y `cardInstallmentsDue`; los campos de pago quedan en `null` cuando falta pago. `cardInstallmentsDue` es la suma de cuotas no revertidas de la tarjeta ligada a la obligación que vencen en el mismo mes civil que `dueDate`, o `null` si no hay tarjeta ligada o cuotas ese mes; es informativa y no modifica libro ni presupuesto. El pago de un vencimiento con tarjeta requiere `cardAccountId` y contabiliza un `CARD_PAYMENT` que, al revertirse, reabre el vencimiento.

El resumen requiere cuatro fechas civiles `YYYY-MM-DD` desde 1900. Cada par admite de 1 a 366 días inclusivos. Los límites ausentes, inválidos, invertidos o repetidos y los parámetros adicionales devuelven 400 `VALIDATION_FAILED`. Basta con que un rango intersecte la ventana para ejecutar la misma recuperación del listado. Los intervalos pueden solaparse. La web pide el mes civil y los 275 días anteriores a hoy en la zona del perfil.

```json
{"month":[{"currency":"USD","pendingMinor":"97550","pendingCount":3}],"overdueCount":1}
```

`month` contiene una fila por moneda con pendientes en el primer rango, ordenada por código. `pendingMinor` es la suma de importes esperados expresada como cadena de unidades menores y `pendingCount` es el número de vencimientos. `overdueCount` cuenta todos los pendientes del segundo rango. Ambos incluyen los pendientes conservados al pausar o archivar. Sin resultados se devuelve `{"month":[],"overdueCount":0}`. Un desbordamiento de `int64` devuelve 500 `INTERNAL_ERROR` sin totales parciales. Un conflicto transitorio devuelve 503 `TRANSIENT_CONFLICT` con `Retry-After: 1`.

La misma clave y comando devuelven la respuesta de éxito correspondiente durante la ventana de idempotencia existente. La creación devuelve los metadatos vigentes de la obligación. El replay de pago o vínculo devuelve 204 incluso si luego se desvinculó. Un hash distinto devuelve 409 `IDEMPOTENCY_KEY_REUSED`. Un estado incompatible o un movimiento ya vinculado devuelve 409 `OBLIGATION_STATE_CONFLICT`. Un movimiento revertido devuelve 409 `ALREADY_REVERSED` y un pago con efectivo insuficiente devuelve 422. Los importes son cadenas decimales con tope de 10¹⁴ unidades menores.

El pago directo admite `description` opcional con la validación de la descripción de movimientos: caracteres gráficos, NFC, extremos recortados y de 1 a 500 caracteres; si falta, el gasto usa el nombre de la obligación. La descripción normalizada forma parte del hash de idempotencia: la misma clave con otra descripción devuelve 409 `IDEMPOTENCY_KEY_REUSED`. La descripción nunca se escribe en logs. Al pagar o vincular, el movimiento expone `obligationPayment` en el listado y el detalle de actividad; al desvincular o revertir, el campo vuelve a `null`. El vínculo y el objeto solo son visibles para el titular del espacio al que pertenecen.

El vínculo exige `EXPENSE` en obligaciones ordinarias (también compras con tarjeta), `CARD_PAYMENT` con `counterAccountId` igual a `cardAccountId` en tarjetas y `LOAN_PAYMENT` con `counterAccountId` igual a `loanAccountId` en préstamos y deudas informales. Otro tipo o destino devuelve 422 `OBLIGATION_PAYMENT_TYPE_MISMATCH`. Un movimiento ajeno devuelve 404. Se puede vincular un movimiento vigente aunque su cuenta esté archivada. El vínculo conserva intacto el libro mayor. Para revertir el movimiento hay que reactivar sus cuentas archivadas según ADR-030. Una reversión rechazada conserva el vínculo.

## Recordatorios de obligaciones (AMU-041)

Las rutas cuelgan de `/api/v1/spaces/{spaceId}`. Requieren sesión y titularidad activa del espacio personal; un hogar, espacio ajeno, vencimiento ajeno o UUID malformado devuelven 404. Las escrituras exigen mismo origen y no requieren `Idempotency-Key`.

| Método y sufijo | Resultado |
|---|---|
| `GET /reminders?pageSize=…&cursor=…` | 200 con `reminders`, `count` y `nextCursor`. Página keyset de hasta `pageSize` (20 por defecto, máximo 100) vencimientos `PENDING` de obligaciones `ACTIVE` con recordatorio habilitado cuando hoy (zona IANA del perfil) es igual o posterior a `dueDate - reminderDays`. Ordena atrasados primero, luego `dueDate` y `occurrenceId`. `nextCursor` es opaco y está ligado al espacio y al día civil del perfil; un cursor manipulado, de otro espacio o de otro día devuelve 400 `VALIDATION_FAILED` en `cursor`. `count` es el total real del filtro. Cada elemento contiene `occurrenceId`, `obligationId`, `obligationName`, `dueDate`, `expectedAmount`, `currency`, `overdue`, `daysUntilDue` y `cardInstallmentsDue`. Si `remindersEnabled` está desactivado devuelve la lista vacía, `count: 0` y `nextCursor: null`. |
| `POST /reminders/{occurrenceId}/dismiss` | 204. Marca el recordatorio como descartado de forma idempotente mientras la ocurrencia siga pendiente; una reversión que la reabre lo reinicia. Solo acepta una ocurrencia pendiente de obligación activa con recordatorio habilitado y preferencia global activa; si no, 404 `NOT_FOUND`. Límite: 30 solicitudes por minuto por usuario (429 `RATE_LIMITED` con `Retry-After`). |
| `POST /reminders/{occurrenceId}/snooze` | 204 con `{"days":1..7}`. Pospone hasta hoy más días en la zona del perfil; la fecha objetivo no puede superar `dueDate` (400 `VALIDATION_FAILED` en `days`). Repetir con los mismos días deja el mismo estado. Posponer un descartado no lo revive. Solo acepta una ocurrencia pendiente de obligación activa con recordatorio habilitado y preferencia global activa; si no, 404 `NOT_FOUND` antes de validar los días. Límite: 30 solicitudes por minuto por usuario (429 `RATE_LIMITED` con `Retry-After`). |

Un vencimiento produce como máximo un recordatorio. La lectura materializa perezosamente los vencimientos activos (piso de 366 días, horizonte de 30 días) y no escribe en el libro mayor. Pagar u omitir el vencimiento lo saca de la lista; deshacer la omisión lo devuelve si sigue en ventana. Editar la regla que regenera el vencimiento elimina el estado de recordatorio anterior. Descartar y posponer sobre una ocurrencia que no cumple las condiciones de elegibilidad devuelven 404 `NOT_FOUND` sin auditoría. Una reversión que reabre el vencimiento limpia el descarte y el posponer, por lo que el recordatorio vuelve a aparecer.

## Metas financieras (AMU-042/043, AMUNI-149, AMUNI-150)

Las rutas cuelgan de `/api/v1/spaces/{spaceId}/goals` y requieren sesión y titularidad activa del espacio PERSONAL. Espacios, metas, cuentas y aportes inexistentes o ajenos devuelven 404 uniforme. Las escrituras exigen mismo origen y usan el grupo `general` (60 por minuto por usuario). Los campos JSON desconocidos o duplicados devuelven 400 `VALIDATION_FAILED`.

| Método y ruta relativa | Resultado |
| --- | --- |
| `GET /` | Lista `goals`, con filtro `status=ACTIVE` (por defecto) o `ARCHIVED`. |
| `POST /` | Crea una meta con `name`, `target`, `targetDate?` y `note?`. Devuelve 201 y `Location`. |
| `GET /{goalId}` | Devuelve el detalle, con progreso real, porcentaje, `achieved` y `featured`. |
| `PATCH /{goalId}` | Edita campos, cambia `status` o fija y suelta con `featured: true` o `featured: false`. Acepta `null` para limpiar fecha y nota. Devuelve 200. |
| `GET /{goalId}/contributions` | Historial con anulados y `nextCursor`. Admite `cursor` y `pageSize` de 1 a 100 (20 por defecto). Orden descendente por fecha e identificador. |
| `POST /{goalId}/contributions` | Registra `kind` (`CONTRIBUTION` o `WITHDRAWAL`), `accountId`, `amount`, `contributionDate` y `note?`. Devuelve 201. |
| `POST /{goalId}/uses` | Registra un gasto personal y libera dinero apartado. Devuelve 201 con `{movement, goal}` y `Location` al detalle del movimiento. |
| `POST /{goalId}/contributions/{contributionId}/void` | Anula un aporte o retiro. Admite cuerpo vacío o `{}`. Devuelve 204 también si ya se anuló y la meta sigue activa. |

Lista y detalle exponen `featured`. Fijar una meta activa suelta la anterior en la misma transacción. Archivar también la suelta. Fijar una meta archivada devuelve 409 `GOAL_STATE_CONFLICT`. Si el índice detecta un choque concurrente, el PATCH devuelve 409 `GOAL_FEATURE_CONFLICT`.

Las altas exigen `Idempotency-Key`. Repetir el alta de meta, aporte o retiro devuelve 201 con el mismo identificador y los datos vigentes. El replay de un uso devuelve el 201 original, con el mismo cuerpo y `Location` durante la ventana de idempotencia. Otra carga para la misma operación y clave devuelve 409 `IDEMPOTENCY_KEY_REUSED`. Una meta archivada rechaza altas nuevas y anulaciones de registros con cuenta con 409 `GOAL_STATE_CONFLICT`. Los registros anteriores tienen `accountId: null` y se pueden anular en una meta archivada. El progreso fuera de rango devuelve 422 `GOAL_PROGRESS_NEGATIVE` o `GOAL_PROGRESS_OVERFLOW`. Los conflictos transitorios devuelven 503 `TRANSIENT_CONFLICT` y `Retry-After: 1`.

Los importes de entrada son strings decimales positivos hasta 10¹⁴ unidades menores de USD. Las fechas son civiles `YYYY-MM-DD`. El porcentaje es un string redondeado a dos decimales con tope `100.00`. El progreso incluye los apartados vigentes, el dinero usado y el neto de los registros anteriores sin cuenta, y se conserva íntegro aunque supere el objetivo. La `targetDate` debe ser igual o posterior al día civil actual del perfil en su zona horaria al crear la meta o al cambiarla por una fecha distinta de la guardada (400 `VALIDATION_FAILED` en `targetDate`); quitarla con `null`, conservarla o editar otros campos de una meta vencida se permite. La `contributionDate` debe ser igual o anterior al día civil actual del perfil en su zona horaria al registrar un aporte o retiro nuevo (400 `VALIDATION_FAILED` en `contributionDate`); las fechas pasadas se permiten. La validación de fecha se aplica solo al reservar una clave nueva. El hash del comando de aporte incluye actor, espacio, meta y cuenta.


Los aportes aceptan BANK, CASH u OTHER_ASSET activas. Un saldo disponible insuficiente devuelve 422 `INSUFFICIENT_AVAILABLE`. Un retiro o anulación que dejaría el apartado de esa cuenta y meta por debajo de cero devuelve 422 `INSUFFICIENT_EARMARK`. Los GET de metas incluyen `earmarks` con `accountId`, `accountName`, `amount` y `overdrawn`. Los objetos de cuenta incluyen `balance`, `earmarked`, `available` y `earmarksOverdrawn`. Los indicadores de déficit comparan el saldo con la suma de apartados de todas las metas de esa cuenta. Archivar con apartados vigentes devuelve 409 `GOAL_HAS_EARMARKS` o `ACCOUNT_HAS_EARMARKS`.

`earmarked` y `available` son nulos para tipos de cuenta que no admiten apartados. Anular un retiro de una cuenta archivada devuelve 409 `ACCOUNT_ARCHIVED` y requiere reactivarla primero.

Aportar desde una cuenta archivada devuelve 409 `ACCOUNT_ARCHIVED`. Anular un aporte de una cuenta archivada devuelve 422 `INSUFFICIENT_EARMARK`. En el resumen, las cuentas por cobrar suman al total de activos y quedan fuera de los totales de apartado y disponible.


### Usar dinero de una meta (ADR-057)

El cuerpo de `POST /{goalId}/uses` incluye `accountId`, `amount`, `effectiveDate`, `categoryId` de gasto activa y `description` opcional con las mismas reglas de movimientos. Para una solicitud nueva, la fecha debe ser igual o anterior al día civil del perfil. La clave se reserva por actor y operación. Su huella incluye el espacio, la meta y el cuerpo normalizado.

El gasto libera el menor importe entre el gasto y lo apartado para esa meta en la cuenta. El excedente requiere disponible libre. Una cuenta propia sin apartado devuelve 422 `NO_EARMARK`. Si el excedente supera el disponible o se incumple el piso de efectivo, devuelve 422 `INSUFFICIENT_AVAILABLE` o `INSUFFICIENT_CASH`. Una cuenta archivada devuelve 409 `ACCOUNT_ARCHIVED` y una meta archivada devuelve 409 `GOAL_STATE_CONFLICT`.

El gasto aparece en Actividad y consume presupuesto por su importe total. El historial de la meta muestra `kind: USE`, `amount` con el importe liberado y `movementId` con el UUID del gasto. Los aportes y retiros devuelven `movementId: null`. La meta expone `used` como suma de los usos vigentes, además de `earmarks` y `progress`. Alcanzar el objetivo sigue activando el valor calculado `achieved`.

La ruta de anulación del historial devuelve 409 `GOAL_USE_REVERSAL_REQUIRED` para estos registros. La reversión auditada en `POST /api/v1/spaces/{spaceId}/transactions/{transactionId}/reversal` confirma el contraasiento y el reapartado juntos. Marca el uso con `voidedAt` y conserva su vínculo con el gasto. El detalle del gasto vigente devuelve `goalUse` con el importe que se volverá a apartar, los nombres de meta y cuenta y sus estados de archivo. Si la cuenta o meta está archivada, se debe reactivar primero. Si el saldo después del contraasiento no cubre todos los apartados, devuelve 422 `INSUFFICIENT_AVAILABLE`.

### Saldos compartidos por contraparte (EP-09)

`GET /api/v1/spaces/{spaceId}/shared-expenses/balances` requiere una membresía activa y devuelve únicamente los pares del solicitante con saldo distinto de cero o pagos abiertos. Cada fila contiene `counterpartyId` y `netMinor` en centavos de USD como string decimal. Un saldo positivo es por cobrar y uno negativo es por pagar. Las partes aceptadas de gastos `CONFIRMED` se compensan entre sí. El resumen de aportaciones sigue disponible en `/shared-expenses/contributions` y conserva su definición de pagado, asignado y neto del reparto.

`GET /api/v1/spaces/{spaceId}/reimbursements` devuelve hasta 100 pagos pendientes o disputados del solicitante y hasta 50 confirmados o cancelados recientes. El undécimo pago abierto de una pareja devuelve `409 OPEN_REIMBURSEMENT_LIMIT`. `POST` en la misma ruta recibe `counterpartyId`, `accountId`, `effectiveDate` y `amountMinor`. En `POST /api/v1/spaces/{spaceId}/reimbursements/{reimbursementId}/commands`, el acreedor usa `CONFIRM` con `accountId` o `DISPUTE`, y el deudor usa `CANCEL`. Los comandos requieren `counterpartyId` e `Idempotency-Key`. Para un actor ajeno al recurso se devuelve 404.

`DELETE /api/v1/spaces/{spaceId}/membership` permite salir del hogar y devuelve 204. El último administrador recibe `409 LAST_ADMIN` si quedan integrantes. El único integrante puede salir y archiva el hogar. `GET /api/v1/me/household-balances` devuelve saldos y pagos propios de hogares actuales y anteriores. Los comandos personales usan `POST /api/v1/me/household-balances/{householdId}/reimbursements` y `POST /api/v1/me/household-balances/{householdId}/reimbursements/{reimbursementId}/commands` con el mismo contrato de los comandos del hogar.

Al registrar un gasto financiado por el solicitante, cada integrante puede indicar `settlementPolicy: NO_REIMBURSEMENT` en su parte no propia. El pagador puede marcar la parte después en `POST /api/v1/spaces/{spaceId}/shared-expenses/{expenseId}/gift`, con `participantId` y una `categoryId` de gasto cuando la parte es positiva. La bandeja personal devuelve la acción `GIFT_CONFIRMATION` para el participante que había aceptado la parte. Ese titular confirma en `POST /api/v1/me/shared-expense-inbox/{householdId}/{expenseId}/confirm-gift`. Ambos comandos requieren `Idempotency-Key` y devuelven 204.

El comando `ADMIN_CLOSE` del gasto compartido cierra un snapshot bloqueado por una salida. Devuelve 403 a un MEMBER y 409 si el estado y las membresías todavía permiten el flujo ordinario. Cada titular con una reversión pendiente recibe `ADMIN_VOID_CONFIRMATION` en su bandeja. Confirma con `POST /api/v1/me/shared-expense-inbox/{householdId}/{expenseId}/confirm-void`, con `Idempotency-Key` y sin cuerpo. Devuelve 204 y funciona tras la salida. El comando del hogar `CONFIRM_ADMIN_VOID` sigue disponible para integrantes activos.

`POST /api/v1/spaces/{spaceId}/shared-expenses/{expenseId}/adjustments` registra un ajuste vinculado. Recibe `deltaMinor` con signo, `accountId`, `description`, `expenseDate`, `categoryId` cuando corresponde y un reparto opcional. El detalle devuelve `adjustmentOf` y `deltaMinor`. Los participantes aceptan o rechazan sobre el identificador del nuevo registro por la ruta de comandos existente.

`DISPUTE` exige `reason` con uno de `NOT_RECEIVED`, `WRONG_AMOUNT` u `OTHER`. Las otras acciones no aceptan ese campo. Ambas partes pueden leer `disputeReason`, que queda disponible tras cancelar. La vista personal de saldos y pagos, y la bandeja, devuelven `displayName` de la contraparte o `null`. En el detalle del gasto, `allowedSettlementActions` informa si el solicitante puede intentar `VOID` o `ADJUST` en el estado actual. Los comandos vuelven a validar bajo bloqueo.

El detalle y la bandeja presentan el ajuste con `adjustmentOf` y `deltaMinor` firmado. Cada parte tiene `allocationDeltaMinor` firmado. Los campos `totalMinor`, `amountMinor` y `allocationMinor` conservan la magnitud absoluta donde corresponden. Un ítem `ADMIN_VOID_CONFIRMATION` presenta la descripción y la fecha original en `occurredOn`. Solo devuelve la parte del titular y, para un ajuste, su delta firmado y el vínculo al original. Omite el total y el delta global.

Cada asignación devuelve `allowedSettlementActions`. En el detalle incluye `FORGIVE` cuando el solicitante puede perdonar esa parte. En la lista devuelve `[]`. Las acciones `VOID` y `ADJUST` siguen en el campo del gasto. La acción `FORGIVE` exige el pagador, una parte elegible de un gasto reembolsable y la ausencia de aplicaciones vigentes sobre esa parte. El comando vuelve a comprobar la elegibilidad bajo bloqueo y valida la categoría cuando el importe es positivo.

Los integrantes activos pueden leer el total, las asignaciones y los deltas de ajustes de los gastos de su hogar, incluidos los anteriores a su ingreso y aquellos en los que no participan. La cuenta, la categoría, los identificadores de asientos y los saldos privados solo se exponen en el espacio personal del titular. Quien salió conserva acceso a sus liquidaciones y a sus tareas habilitadas en la bandeja personal, que omite el total del gasto y el delta global en esas tareas. Un extraño recibe el mismo 404 que para un hogar inexistente en las rutas de hogar y en los comandos personales que requieren un vínculo con ese hogar.

El reparto automático de una devolución usa la capacidad vigente por participante activo. Incluye los incrementos completados que la vista de capacidad reconoce, incluso si la parte original de ese participante sigue pendiente.

Las dos vistas de saldos por pareja devuelven `maxPayableMinor` en centavos como string, `openReimbursementCount` y `canRegisterReimbursement`. El máximo usa las mismas obligaciones y reservas que valida el registro y tiene el tope por operación. El conteo incluye todos los pagos pendientes o disputados en ambas direcciones. La autorización combina un máximo positivo, el vínculo actual o histórico de ambos integrantes y el límite de diez pagos abiertos. La cuenta y la fecha se validan al registrar.

## Eliminación en autoservicio (ADR-067)

`GET /api/v1/me/deletion` revalida exclusivamente al titular y devuelve estado ACTIVE y la lista de impedimentos vigente. `POST /api/v1/me/deletion` requiere mismo origen, sesión USER, Idempotency-Key y cuerpo estricto con currentPassword, confirmation igual a DELETE y code cuando hay factor confirmado. Comparte las cuotas y la huella HMAC en memoria de ADR-061 y ADR-063. Ambas rutas usan Cache-Control no-store.

Antes de confirmar, la web permite abrir el diálogo de exportación. La descarga y el cierre requieren reautenticaciones independientes. El 202 elimina cookies de sesión y desafío. La web avisa a otras pestañas, navega a `/account-deletion` y limpia las cachés. La pantalla pública es informativa y no consulta ni acepta identificadores. Tras el commit cualquier reintento con la sesión revocada devuelve 401, sin duplicar efectos. El estado posterior se comunica por correo para no introducir una consulta pública enumerable. Una credencial incorrecta devuelve 400 INVALID_CREDENTIALS.

Un 409 informa el primer bloqueo en error.code y todos en error.details.blockers. DELETION_LAST_ADMIN exige designar administrador, DELETION_BALANCE liquidar saldos, DELETION_PAYMENT resolver pagos pendientes o disputados y DELETION_TASK resolver tareas o confirmaciones. No hay importes, nombres ni identificadores de terceros. El POST revalida bajo bloqueo aunque una consulta previa estuviera limpia. Un rechazo del hogar revierte también el consumo de MFA y la revocación de sesiones. El historial diferencia una identidad eliminada de otra sin nombre con accountDeleted, payerDeleted y registeredByDeleted.

## Exportación personal (AMU-092, ADR-068)

La ruta requiere la migración `00070_data_export.sql` y el worker con soporte para `identity.data_exported`. `POST /api/v1/me/export` exige cookie USER y mismo origen. El objeto JSON contiene `currentPassword` y, con 2FA, `code` (TOTP o recuperación). No admite campos adicionales ni repetidos. No requiere clave de idempotencia. Cada envío vuelve a autenticar y consume el código válido. Tras el cierre, la sesión revocada obtiene 401 sin cabeceras de descarga.

La respuesta 200 es `application/zip` con `Content-Disposition: attachment; filename="amuniva-YYYY-MM-DD.zip"` (fecha UTC), `X-Content-Type-Options: nosniff` y `Cache-Control: no-store`. El límite es de 64 MiB sin comprimir y 25 s de generación. Una interrupción durante el streaming exige descartar el archivo parcial. Antes de la entrega se usa el error habitual, incluidos 400 `INVALID_CREDENTIALS` o `VALIDATION_FAILED`, 401 sin sesión, 403 por origen, 413 por cuerpo excesivo y 429 `RATE_LIMITED` con `Retry-After` en segundos.

`README.txt` documenta el esquema en ES/EN. `data.json` contiene `export_version` (entero 1), `generated_at` (UTC), `time_zone` (zona IANA del perfil) y un array por CSV con el nombre sin extensión. Cada objeto usa los nombres de las columnas. Los arrays vacíos tienen un CSV con cabecera. CSV usa UTF-8 con BOM y comas. JSON distingue null de texto vacío y conserva el texto sin el apóstrofo de protección CSV. Los valores monetarios son strings decimales USD, incluidos negativos. Las fechas civiles son YYYY-MM-DD. Los campos `*_member` distinguen `self` y alias locales. Los UUID públicos y `ledger_ref` relacionan los archivos. Los campos nuevos compatibles pueden agregarse en v1. Un cambio de significado o tipo exige otra versión.

## Consola (ADR-070)

Rutas bajo `/console/api/v1` en el host administrativo. El tag Consola de OpenAPI usa `consoleCookie` para las rutas protegidas. Todas las escrituras exigen Origin exacto. Todas las respuestas de API se sirven con `no-store`.

| Método y ruta | Entrada y resultado |
|---|---|
| POST /login | `email` y `password`. 200 con cookie de desafío y objeto vacío, o `secret` para alta. |
| POST /verify | `code` y cookie de desafío. 200 con la sesión y un objeto vacío o `codes` tras confirmar alta. Con recuperación devuelve `secret` y otro desafío sin sesión. |
| GET /me | UUID, rol y permisos efectivos. |
| POST /logout | Revoca sesión y borra cookies con 204. |
| GET /roles | Owner obtiene el directorio de asignaciones con UUID, correo y rol. |
| PUT /roles | Owner indica `email` verificado y `role`. 204 sin efectos si ya coincide. |
| DELETE /roles/{userId} | Owner retira la asignación de otra persona. 204 o 404 si falta. |
| GET /audit | Owner y Admin obtienen hasta 100 eventos en orden descendente. |
| POST /users/search | `query` con correo exacto o UUID. 200 con ficha operativa y hogares. |
| POST /households/search | `query` con UUID de hogar. 200 con ficha y membresías. Falta `userId` tras la purga. |
| POST /users/{userId}/suspend | `reason` obligatorio. 204 tras suspender y revocar sesiones. |
| POST /users/{userId}/reactivate | `reason` obligatorio. 204 tras reactivar. |
| POST /users/{userId}/revoke-sessions | 204 tras cerrar las sesiones USER. |
| POST /users/{userId}/resend-verification | 204 tras encolar la verificación. |

En ambas búsquedas, `query` admite hasta 254 caracteres antes de recortar espacios. La ficha solo incluye `consoleOwner: true` cuando el objetivo es Owner y el actor tiene `users.moderate`. La consola oculta la suspensión en ese caso y el servidor vuelve a comprobar la protección al ejecutar la acción.

Las consultas requieren `directory.read`, los cambios de estado `users.moderate` y las dos últimas operaciones `users.support`. Sin sesión administrativa se devuelve 401. Sin permiso se devuelve 403. El formato inválido devuelve 400 y un objetivo no disponible, 404. Una cuenta con borrado programado o una transición que no actualiza la fila genera un 404 auditado sin revocar sesiones. Un cambio de estado incompatible con el hogar devuelve 409 `HOUSEHOLD_STATE_CONFLICT`. Los límites de búsqueda y correo devuelven 429 con `Retry-After`.

El cierre personal puede devolver `DELETION_LAST_OWNER` en la consulta de bloqueos o como 409 al confirmar. Hay que asignar otro Owner primero.

### Soporte y operación (AMU-091 y AMU-093)

Rutas de consola bajo `/console/api/v1`. Los tipos completos, límites y respuestas están en OpenAPI. Todas requieren cookie CONSOLE y devuelven `no-store`. Los POST exigen el Origin de consola.

| Método y ruta | Permiso | Contrato |
|---|---|---|
| GET /operations | operations.read | Contadores, última entrega agotada opcional y ocho semanas UTC según ADR-070. Los agregados pueden tener hasta 30 segundos de antigüedad. |
| GET /ticket-staff | tickets.manage | Lista de responsables elegibles con `userId`, `email`, `role` y alias de sesión `filter`. |
| GET /tickets | tickets.read | Filtros opcionales status y assignee (UUID o unassigned). Hasta 50 tickets, más recientes primero. |
| GET /tickets/{ticketId} | tickets.read | Cabecera, enlaces opcionales e historial de hasta 50 entradas por página. |
| POST /tickets | tickets.manage | subject obligatorio. priority, userId y householdId opcionales. Devuelve 200 con id. |
| POST /tickets/{ticketId}/note | tickets.read | note de uso interno. |
| POST /tickets/{ticketId}/status | tickets.manage | status según las transiciones de ADR-070. |
| POST /tickets/{ticketId}/assignee | tickets.manage | assignee con UUID de personal o cadena vacía para desasignar. Repetir el estado de asignación vigente devuelve 204 sin duplicar historial ni auditoría. |

Las respuestas de tickets añaden `assigneeEmail` opcional y las entradas de historial admiten también `actorEmail`. La ausencia de correo con UUID conserva la atribución sin identificar a personal que ya no tiene acceso. El panel añade `unassigned`, `expiring`, `expired` y `beta` con `sent`, `registered`, `verified` y `active`. Todos estos campos son opcionales durante la convivencia de versiones. Véanse las definiciones en ADR-070.

Listados e historial devuelven `next` cuando hay otra página. Enviar su valor como `cursor` conservando filtros. Las actualizaciones devuelven 204. En asignaciones se comprueba primero la existencia del ticket (404) y que permanezca sin cerrar (409). Si se propone un responsable, debe conservar un rol habilitado (404) incluso al repetir su UUID. Sin sesión administrativa se devuelve 401, sin permiso 403, por formato 400, por ticket o referencia no disponible 404 y por estado incompatible 409 `TICKET_STATE_CONFLICT`. Ante 429 esperar `Retry-After`. No enviar asunto, notas o correo en una URL. No hay reintento automático de escrituras.

## AMU-076, AMU-077 y AMU-082

`GET /api/v1/spaces/{spaceId}/plan` requiere una membresía activa y devuelve nombre, versión, indicador de aplicación de límites y uso por recurso del espacio. Un límite nulo representa capacidad ilimitada. El uso personal incluye `eventBudgets` (eventos activos) y omite movimientos. El uso del hogar cuenta metas activas propias, eventos activos (`eventBudgets`) e integrantes activos. El cupo Free de cuatro metas se aplica por espacio, solo al crear o reactivar con los límites habilitados. Para ADMIN suma también las invitaciones pendientes vigentes, incluso si los límites están desactivados. La validación de nuevas invitaciones siempre usa el recuento completo. En `GET /api/v1/spaces`, cada hogar con límites activos incluye `planLimitsEnforced: true` para ocultar el indicador de seis cupos durante la consulta del plan o si esta falla. El campo se omite en la beta y en espacios personales. Con el indicador desactivado la web oculta el plan y conserva el indicador estructural del hogar. Las altas y reactivaciones de recursos pueden devolver 409 `PLAN_LIMIT_REACHED` con `details.resource` y `details.limit`. Al aceptar con límites activos, el tope comercial y el estructural devuelven el mismo 409 `INVITATION_UNAVAILABLE` con detalles vacíos. Con límites desactivados se conserva `HOUSEHOLD_FULL`. La reactivación de un usuario por consola solo comprueba las reglas estructurales del hogar.

En consola, las fichas incluyen `plan`, sin datos de uso personal. Las rutas POST bajo `/console/api/v1/users/{userId}` y `/console/api/v1/households/{householdId}` admiten `grant-plus` con motivo y vencimiento opcional hasta diez años en el futuro y `revoke-plus` con motivo y UUID de concesión. Responden 204 en éxito y 409 `PLAN_GRANT_CONFLICT` ante una concesión incompatible. Un vencimiento rechazado por Go o por la restricción de fecha de PostgreSQL devuelve 400 `VALIDATION_FAILED` con el campo `expiresAt` y deja el rechazo auditado. Véase ADR-071.

## Registro durante la beta privada (ADR-073)

`GET /api/v1/auth/registration` devuelve `invitationRequired` y `supportEmail` sin sesión y con `no-store`. No admite parámetros de consulta. `POST /api/v1/auth/register` admite el campo de texto opcional `invitationToken` junto a las credenciales y la aceptación legal. Solo se envía en el cuerpo. Para una solicitud bien formada, la ausencia de prueba, el correo distinto y los enlaces inexistentes, usados, cancelados o vencidos producen el mismo 202 vacío sin cookie que un duplicado o un alta correcta. No hay endpoint público de validación de invitaciones.

Bajo `/console/api/v1/beta-invitations` se exige `beta.manage`. Las escrituras requieren Origin exacto.

| Método y sufijo | Resultado |
|---|---|
| GET, opcionales `cursor` (UUID) y `status` | Filtra PENDING, ACCEPTED, EXPIRED o CANCELLED antes de paginar. Devuelve hasta 25 filas por UUIDv7 descendente y `next` si hay más. Solo ACCEPTED admite `userId` para la búsqueda exacta. Un estado o cursor inválido devuelve 400. |
| POST | Recibe `email` y `locale` (es o en). 204 también para una cuenta existente o una invitación vigente. |
| POST `/{invitationId}/resend` | 204. Sustituye un envío pendiente o vencido. |
| POST `/{invitationId}/cancel` | 204. Invalida el enlace indicado. |

Un UUID ya cancelado no vuelve a generar efectos. ACCEPTED indica que se creó la cuenta durante la vigencia de la invitación, incluso por registro abierto o enlace de hogar. Una invitación inexistente o aceptada rechaza los cambios con 404. Se aplican 401 por sesión inválida, 403 por origen o permiso y 429 con `Retry-After` por cuota. El ZIP añade `beta_invitations` con las fechas propias aún conservadas.

## Metas del hogar (AMUNI-161)

Bajo `/api/v1/spaces/{spaceId}`, sesión activa y 404 uniforme para ámbito, recurso u origen ajenos. Las escrituras exigen mismo origen. Los POST exigen Idempotency-Key y devuelven 201 con id de la meta, salvo el pago que devuelve id del gasto. Importes USD en strings decimales salvo los campos Minor en centavos enteros como strings.

| Operación | Contrato |
| --- | --- |
| GET /household-goals | Integrantes activos. Lista con progreso, apartado, importe utilizable (spendable), compromiso, uso y totales por integrante en contributions. deposits cuenta aportes históricos. La suspensión no cambia el nombre. Una cuenta cerrada devuelve displayName vacío y accountDeleted verdadero. |
| POST /household-goals | name, target y targetDate opcional. Omitir la fecha si no existe. Inicialmente activa. |
| PUT /household-goals/{goalId} | Creador o ADMIN. Sustituye nombre, objetivo, fecha y status ACTIVE o ARCHIVED. Devuelve 200. |
| GET /household-goals/{goalId}/contributions | Integrantes activos. contributions incluye hasta 50 aportes en orden descendente de fecha y UUID. nextCursor nulo indica el final. Enviar cursor en la siguiente consulta. Un cursor inválido o de otra meta devuelve 400. Un recurso ajeno devuelve 404. |
| POST /household-goals/{goalId}/contributions | accountId propio, kind CONTRIBUTION o WITHDRAWAL, amount y contributionDate. |
| POST /household-goals/{goalId}/uses | accountId y categoryId propios, description, expenseDate y totalMinor. El actor paga. Grupo ledger, las demás escrituras usan general. |
| GET /household-earmarks | Solo espacio PERSONAL. Devuelve meta, cuenta propia, importes y aviso privado de uso revertido hasta el siguiente aporte propio a esa meta. |

Se reutilizan GOAL_HAS_EARMARKS, GOAL_STATE_CONFLICT, INSUFFICIENT_AVAILABLE, INSUFFICIENT_EARMARK y SHARED_EXPENSE_STATE_CONFLICT. El gasto informa goalName y, al participante con reserva, goalHeldMinor. Aceptación, rechazo, anulación, reemplazo, ajustes y liquidación usan las operaciones existentes.

## Eventos y proyectos (AMUNI-167 y AMUNI-168)

Rutas bajo `/api/v1/spaces/{spaceId}/event-budgets`, con sesión del titular personal o de un ADMIN o MEMBER activo del hogar. Importes como cadenas decimales en moneda del espacio.

| Operación | Contrato |
|---|---|
| GET | `status=ACTIVE` por defecto o `ARCHIVED`. Devuelve `budgets` por inicio e identificador. |
| POST | `Idempotency-Key`, `name` de 1 a 60 caracteres, fechas civiles `startDate` y `endDate` y `target` positivo. Devuelve 201, Location y el detalle. Repetir el alta con la misma clave y datos devuelve el evento vigente o 404 si se eliminó. |
| GET /{budgetId} | Incluye `id`, `version`, `currency`, `status`, `spent` y `available`. |
| PUT /{budgetId} | Sustituye los cuatro campos del alta más `status`. Requiere `Budget-Version`. |
| DELETE /{budgetId} | Requiere `Budget-Version`. Conserva los movimientos y elimina los vínculos. |
| GET /{budgetId}/movements | Fecha efectiva descendente, desempate por ID interno. `limit` de 1 a 100, predeterminado 30. Pasar `nextCursor` como `cursor` hasta recibir null. Cada gasto incluye `contribution` y `reversed`. |
| PUT o DELETE /{budgetId}/movements/{transactionId} | Sin cuerpo. Asigna o mueve atómicamente, o quita ese vínculo concreto. Repetir la operación no duplica vínculos ni auditoría. |

PUT y DELETE devuelven 204. Los conflictos 409 incluyen `BUDGET_VERSION_CONFLICT`, `EVENT_BUDGET_ARCHIVED`, `EVENT_EXPENSE_INELIGIBLE`, `EVENT_EXPENSE_SHARED` y `PLAN_LIMIT_REACHED` para el cupo de creación o reactivación. En PERSONAL, el historial y detalle de movimientos exponen `eventBudgetId` cuando hay vínculo. El alta de EXPENSE y la compra a cuotas admiten ese UUID opcional dentro de la transacción y de la huella idempotente. Omitirlo conserva la huella previa.

En HOUSEHOLD, `transactionId` y el cursor son UUID públicos de gasto compartido. El listado incluye `type=EXPENSE`, `sharedStatus`, `payer` y, si existe, `eventBudgetId`. El pagador lleva `former` y, solo si sigue activo, `memberKey` y el nombre visible disponible. `contribution` vale cero fuera de CONFIRMED y DISPUTED. `reversed` indica VOIDING o VOIDED. El parámetro opcional `candidates=true` del listado de gastos devuelve pendientes del pagador, confirmados o en disputa que no estén ya en este evento. En PERSONAL se rechaza ese parámetro.

`POST /api/v1/spaces/{spaceId}/shared-expenses` admite `eventBudgetId` opcional en la misma transacción. El UUID integra la huella solo si se envía. La repetición devuelve el ID guardado sin reasignar el gasto. La sustitución no admite ese campo y traslada el vínculo. El ajuste lo hereda al registrarse. La lectura cruzada y la escritura sobre un identificador ajeno devuelven 404.

## Plus prepago (ADR-078)

El perfil expone `billingEnabled: true` solo al habilitar la compra. Con la función apagada las rutas de cobro devuelven 404 tras los controles aplicables. Las respuestas personales usan `Cache-Control: no-store`. Contrato en [OpenAPI](../api/openapi.yaml).

| Método y ruta | Entrada y resultado |
|---|---|
| `GET /api/v1/me/plus` | Sesión personal. Plan, precios USD como cadenas decimales, regalo, fin pagado, gracia, aviso y compras propias con estado `PAID`, `REVIEW` o `REFUNDED`. Fechas RFC 3339. |
| `POST /api/v1/me/plus/checkout` | Sesión, origen, `Idempotency-Key` y solo `term` (`MONTH` o `YEAR`). Devuelve `order` y `url`. Seis intentos por minuto y doce órdenes nuevas en 24 horas por usuario. El límite diario devuelve 409 `CHECKOUT_DAILY_LIMIT`. |
| `POST /api/v1/me/plus/return` | Sesión y origen. Quince intentos por minuto por usuario. Recibe `order`, `transaction`, `link`, `amount`, `hash` como texto. Devuelve `CONFIRMED`, `PENDING` o `INCOMPLETE`. Una firma inválida o un pago ajeno tienen la misma respuesta incompleta. |
| `POST /api/v1/billing/wompi/webhook` | Cuerpo original y cabecera `wompi_hash`. Diez intentos firmados por minuto por ID. Devuelve 202 una vez encolado o deduplicado, 400 por firma o ID inválido y 413 por exceso de tamaño. |

El checkout responde 409 ante clave reutilizada con otro período u orden no disponible. Conservar la clave ante 429 o fallo transitorio y respetar `Retry-After`. Un retorno pendiente admite nueva consulta. Ni un 202 ni volver del sitio de pago prueban el cobro. El contrato del hogar sigue sin exponer comprador, fechas de pago o importes.
