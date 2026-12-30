# Riesgos, pendientes y política de decisión

## Alcance posterior al alta de cuentas

AMU-020 y AMU-021 cubren el alta y la consulta, con los cruces de espacio de AMU-016 probados en estas rutas. AMU-109 conserva como pendiente la edición y el archivo de cuentas. AMU-112 aplica ADR-016 al contabilizar. AMU-108 provisiona categorías en el registro y completa los catálogos vacíos en espacios personales existentes. La consulta de categorías está disponible para el titular del espacio.

## Decisiones de dominio que bloquean épicas

Cada una debe cerrarse con un ADR **antes** de empezar la épica que bloquea. Las abiertas tienen historia propia en el backlog.

| Decisión | ADR | Historia | Bloquea | Estado |
|---|---|---|---|---|
| Asientos personales de un gasto compartido y de su reembolso | 021 | — | EP-08, EP-09 | **Resuelto 2026-12-02:** parte propia + Por cobrar/Por pagar (doc 04) |
| Qué contiene el espacio HOUSEHOLD | 021 | — | EP-07, EP-08 | **Resuelto 2026-12-02:** sin libro mayor en el MVP (doc 04) |
| Catálogo de monedas al lanzar | 018 | — | — | **Resuelto 2026-12-02:** MVP solo USD |
| Saldos negativos y sobregiro por tipo de cuenta | 016 | AMU-112 | EP-04 | **Resuelto:** saldo final no negativo para CASH; sobregiros de otros activos y sobrepagos de pasivos permitidos |
| Edición auditada de campos no monetarios | nuevo | AMU-113 | EP-04 | Aprobado 2026-12-18 (ADR-032) |
| Textos legales y aceptación versionada | ADR-069 propuesto | AMU-101 | Beta individual | [Dictamen jurídico pendiente](legal/preguntas-abogado.md) y revisión independiente de seguridad |
| Retención, anonimización y borrado de cuenta | ADR-067 propuesto | AMU-115 y AMU-094 | Beta individual | Revisión legal y operativa pendiente |
| Corrección de gasto compartido liquidado | 017 | AMU-114 | EP-08 | Abierto (S7) |
| Moneda del hogar vs. moneda personal de cada miembro | 022 | — | Expansión regional | No aplica en MVP (todo USD) |
| Categorías como dimensión, no cuentas del ledger | 023 | — | DB-04 | **Resuelto 2026-12-03:** categoría en el movimiento; enmienda del 2026-12-08: OPENING_EQUITY, INCOME y EXPENSE por espacio personal (doc 04) |
| Ruta única de contabilización y saldos materializados | 024 | — | DB-05 | **Resuelto 2026-12-03:** función `post_journal_entry` + `ledger_account_balances` (doc 04); DB-05 lo valida con pruebas concurrentes |
| Sin RLS en el MVP | 025 | — | — | **Resuelto 2026-12-03:** FKs compuestas + autorización en servicio (doc 03) |
| Checkpoint de RLS en tablas personales sensibles (`financial_accounts`, `journal_entries`, `journal_postings`) | 028 | — | Beta pública | Pendiente: reevaluar como defensa en profundidad antes de la beta; incremental porque ya existe `space_id` (doc 02) |

## Catálogo técnico de monedas

Pendiente de alinear con ADR-018. El MVP se lanza solo en USD y el registro crea espacios en USD. La migración 00002 también siembra GTQ, MXN y HNL. La provisión histórica de cuentas de sistema conserva la moneda de cada espacio existente.

## Obligaciones que DB-04 deja a DB-05 y a los servicios

Surgen de la revisión de seguridad de DB-04 (2026-12-08):

- `post_journal_entry` debe rechazar la reversión de una reversión salvo especificación explícita (doc 04); DB-05 la rechaza en `reverse_journal_entry` y reserva esa función para todas las reversiones.
- `post_journal_entry` valida que las cuentas estén `ACTIVE` y mantiene ese estado bajo bloqueo compartido durante la contabilización.
- Toda columna nueva de `journal_entries` o `journal_postings` debe añadirse al trigger AM001.
- `app_runtime` puede escribir cuentas en cualquier espacio personal existente (ADR-025, sin RLS). Cada consulta debe recibir un `space_id` ya autorizado por el servicio, con pruebas negativas de acceso cruzado (doc 05).
- PostgreSQL no tiene `INSERT` por columna: `app_runtime` puede fijar `created_at`/`updated_at` al insertar. Los servicios usan los valores por defecto.
- Los tipos `Row` de dbgen con columnas BIGINT internas (p. ej. `journal_entry_id`, `category_id`, `reversal_of_transaction_id` en `GetFinancialTransactionByPublicID`) son solo internos: la capa HTTP los traduce a IDs públicos y nunca los serializa.
- La capa de servicios limita `page_size` del historial paginado (p. ej. 1–100). La API indica el fin con `nextCursor: null`. Un cursor inválido o ajeno devuelve 400.

## Pagos con Wompi El Salvador (ADR-009 y ADR-078)

**Comprobaciones del comercio en modo de prueba, 2026-12-29**. Estos resultados proceden de la prueba de integración facilitada por el equipo. Las pruebas automatizadas del repositorio usan un simulador.

- OAuth por POST a `https://id.wompi.sv/connect/token`, formulario `client_credentials`, identificador, secreto y audiencia `wompi_api`. Vigencia observada de 3600 segundos. API en `https://api.wompi.sv`. Evitar `GET /Aplicativo` porque devuelve también el secreto.
- [Enlace de pago alojado](https://docs.wompi.sv/metodos-api/enlace-de-pago.md) mediante `POST /EnlacePago`. Se envían referencia de comercio, monto numérico en dólares, producto, pago con tarjeta, destinos de retorno y webhook, cantidad fija, precio no editable, vigencia, límites y `datosAdicionales.orden`. Respuesta 200 con ID entero, URL corta en `s.wompi.sv`, larga en `pagos.wompi.sv` y `estaProductivo`. Acepta referencias duplicadas. La creación tardó entre 5,5 y 5,8 segundos. Se deshabilita Nequi y se solicita comprobante de la pasarela. La búsqueda por `GET /EnlacePago?Nombre=` devuelve una página con `resultado[]` y referencia en `nombreEnlace`. El detalle también usa ese campo y puede incluir `transacciones` y `transaccionCompra`. `PUT /EnlacePago/{id}/desactivar` dejó el enlace sin uso.
- Retorno firmado con HMAC-SHA256 hexadecimal y el API Secret sobre la concatenación sin separadores de `identificadorEnlaceComercio`, `idTransaccion`, `idEnlace` y `monto`, conservando el texto recibido.
- `GET /TransaccionCompra/{id}` devuelve `ExitosaAprobada`, `esAprobada`, `esReal` falso en prueba, monto, `PagoNormal`, código de autorización e `idExterno` nulo. No incluye el ID de enlace. La referencia propia viene en `datosAdicionales.orden` junto con datos personales que se descartan. ID inexistente devuelve 404.
- En prueba los contadores y transacciones del enlace y el listado general no reflejaron pagos. El límite de un éxito permitió volver a abrir el enlace. Se confirma por ID aunque el enlace haya caducado. Se revisan cobros adicionales y se evita cualquier renovación automática.

**Contrato documentado pendiente de verificar**. El webhook POST notificaría solo éxitos, con `wompi_hash` HMAC-SHA256 hexadecimal del cuerpo original y campos de transacción, monto, resultado, ambiente, enlace y cliente. Solo se extrae `IdTransaccion`. No se conoce la política de reintentos. No esperar un aviso de rechazo.

**Antes de vender**. Validar firma y entrega tras el proxy, forma y paginación de las consultas de enlaces productivos, visibilidad y demora de transacciones, requisitos de habilitación, tarjetas admitidas, liquidación, comisiones y soporte de devoluciones. Ensayar con el comercio el procedimiento del documento 07 y definir la atención de pagos sin avisos. Revisar tratamiento contable, retención, propuesta legal y capacidad operativa para reembolsar duplicados. La consola registra el reembolso manual y recalcula el acceso desde 00082. Falta confirmar la correlación del número de autorización del comprobante con el ID de transacción. Confirmar también si se dispone de la fecha de autorización del proveedor. La advertencia de siete días usa la fecha local de registro de la aprobación y puede retrasarse ante una conciliación tardía. Validar con asesoría la retención de las notas hasta disociar la compra y la del UUID del operador hasta la limpieza del evento de auditoría a los 365 días. Los avisos procesados antes de 00082 no distinguen envío y descarte, por lo que no se reactivan al devolver una renovación.

## Deben cerrarse antes de producción

- **Auth propia:** diseño detallado (doc 05), revisión de seguridad independiente y pruebas de enumeración, fijación de sesión y revocación.
- **Balance concurrencia:** no basta un trigger diferido intuitivo; exigir pruebas concurrentes y bloqueo/privilegios adecuados.
- **Moneda:** decidir catálogo habilitado al lanzar, minor_units y misma moneda por espacio; el sistema no hace cambio FX.
- **Compartidos:** confirmar todos los montos y pagadores bajo aislamiento y locking; evitar cross-space, referencias ajenas y ediciones post-liquidación.
- **Pagos:** confirmar con Wompi los puntos abiertos de arriba; tratamiento contable/fiscal local.
- **Operación:** backup externo, recuperación real, observabilidad, seguridad de VPS único.
- **Performance:** benchmark ids BIGINT/UUIDv7 con índices representativos, no asumir que ID determina rendimiento de consultas.
- **Privacidad:** el listado de integrantes expone `users.id`, cuyo UUIDv7 revela la fecha de alta. Usar en el futuro un identificador público de membresía.
- **Frontend:** accesibilidad, ES/EN, UX móvil; Figma es referencia visual no fuente automática de reglas de negocio.
- **Landing pública y SEO:** una SPA no indexa bien. La página comercial se publica aparte como HTML estático (o prerenderizado) servido por el proxy; la app autenticada no necesita SEO.

## Capacidad: una sola persona desarrolladora

- 12 sprints de dos semanas (~6 meses) para 115 historias es muy ajustado para una persona. Recalibrar tras el milestone A (S4) con la velocidad real. Los cycles 1–3 en Orbit duran 22 días (14 dic 2026 – 17 feb 2027) para absorber las fiestas.
- Candidatos a recortar o posponer si hace falta: consola como app separada (usar herramientas internas mínimas o la misma web con rol admin al principio), herramienta de soporte (AMU-091), dashboard operativo (AMU-093).
- No trabajar historias en paralelo; terminar y verificar antes de abrir la siguiente.

## Re-secuenciación (aprobada 2026-12-02)

Estas historias estaban programadas después de la beta individual (S6), pero se necesitan antes de tener datos financieros reales. Ya están movidas en el backlog:

| Historia | Sprint original | Ahora |
|---|---|---|
| AMU-098 Respaldos y recuperación | 12 | S6, P0 |
| AMU-101 Textos legales y privacidad | 12 | S6, P0 |
| AMU-094 Solicitudes de privacidad y eliminación | 11 | S6, P0, como proceso manual documentado |
| AMU-103 Monitoreo y alertas | 12 | S6, P0 |
| AMU-100 Traducciones ES/EN | 12 | **Decidido 2026-12-02:** bilingüe desde el inicio. i18n en AMU-002 y cada historia entrega ES+EN; AMU-100 queda como revisión final de cobertura |
| Trámite con Wompi (cuenta de comercio, puntos abiertos) | EP-10 | S1 como AMU-111 |

Historias agregadas al backlog el 2026-12-02: AMU-105 correo transaccional (Resend y plantillas ES/EN en el worker, ADR-029; AMU-011 conecta el outbox), AMU-106 worker con outbox, AMU-107 contrato OpenAPI y cliente TS, AMU-108 categorías por defecto, AMU-109 editar/archivar cuentas y tarjetas, AMU-110 proxy TLS, dominio, DNS y decisión de staging, AMU-111 alta en Wompi, AMU-112..AMU-115 decisiones de dominio pendientes.

- **IP detrás del proxy (AMU-110).** Registro, inicio de sesión y las rutas de AMU-011 limitan usando la IP de la conexión directa salvo cuando el peer está en `API_TRUSTED_PROXY_CIDRS`. En local Compose confía únicamente en la /32 estática del proxy (`172.30.110.10/32` en `amuniva`). `compose.coolify.yaml` exige los CIDR explícitos (ADR-046). La topología de producción se validó en Coolify real el 2026-12-24 y usa la subred dedicada `proxy_api` (solo Caddy y API) más la(s) CIDR de Traefik/Coolify; la API recorre `X-Forwarded-For` de derecha a izquierda descartando proxies confiables. La variable rechaza `/0` y prefijos más amplios que IPv4 `/8` o IPv6 `/32`. Los contadores por IP y sesión y la cuota global de recuperación viven en memoria y son independientes por instancia. Cloudflare está activo delante de Traefik y sus rangos IPv4 forman parte de los CIDR de confianza: revisarlos periódicamente (ADR-075). No se usa `CF-Connecting-IP`.

- **TLS interno a PostgreSQL (ADR-046).** Queda pendiente exigir `hostssl` con SCRAM-SHA-256 y configurar los clientes con `sslmode=verify-full`, una CA de confianza y un certificado para el nombre interno `postgres`. Antes de retirar la ruta sin cifrado, validar la identidad del servidor y los healthchecks en staging. [Reglas de autenticación de PostgreSQL](https://www.postgresql.org/docs/current/auth-pg-hba-conf.html) · [Verificación TLS del cliente](https://www.postgresql.org/docs/current/libpq-ssl.html)
- **Capacidad del limitador.** Una tabla llena rechaza nuevos orígenes hasta que venza la entrada más antigua, con una espera máxima de 15 minutos. Mantener este límite acota la memoria por instancia.
- **Lectura de cuerpos antes de autenticar (AMU-110).** El middleware general puede leer hasta `API_MAX_BODY_BYTES` antes del control de origen y del límite de autenticación. El proxy Caddy de AMU-110 aplica el mismo límite (1 MiB por defecto) y rechaza cuerpos mayores con 413 antes de la API; revisar por conexión si se aumenta `API_MAX_BODY_BYTES`.
- **DNS de envío pendiente.** El propietario debe verificar `mail.amuniva.com` en Resend, publicar DKIM, SPF/MX de rebotes y DMARC, y aprovisionar una clave limitada al envío antes de activar el proveedor (doc 07).
- **Bloqueo inducido de cuentas (riesgo aceptado).** Quien sepa un email puede provocar bloqueos temporales con cinco contraseñas incorrectas por lote. La recuperación de AMU-011 permite restablecer el acceso y reinicia el contador de intentos sin revelar la existencia de cuentas.
- **Publicación legal (ADR-069).** Validar contratos y ciclos efectivos de proveedores y copias, canal de derechos y permisos de correo. Coordinar las versiones de API y SPA. No anunciar pagos ni activar terceros nuevos sin actualizar el aviso. Atender por correo a quienes no acepten y tengan bloqueos de cierre del hogar.
- **Retención (ADR-067).** Validar con abogado plazos técnicos, evidencia comercial, copias externas, posibles reservas legales y la conservación de hechos compartidos. Vigilar el atraso con libros grandes y activar la alerta del doc 07 ante aplazamientos o errores de purga. El límite de 120 segundos solo rige durante cada transacción de purga de privacidad.
- **Privacidad (AMU-094).** Ensayar soporte y cancelación desde Coolify con doble revisión, correo operativo y registro restringido verificable. Antes de restaurar una copia hace falta conciliar las bajas posteriores. Sigue pendiente comprobar el procedimiento y la poda efectiva con infraestructura real.

- **Hogares (AMUNI-157).** Los listados, el tope y el mínimo de ADMIN excluyen SUSPENDED y CLOSED. Una futura reactivación de suspendidos deberá revalidar capacidad y archivo bajo bloqueo. La restauración de una cuenta cerrada no recupera el hogar.
- **Invitaciones de hogar (AMU-052/053).** Una invitación creada por la API aparece como PENDING antes de que el worker emita su hash; si el worker falla definitivamente, el enlace no es utilizable y solo se corrige reenviando o revocando. El enfriamiento y el límite de 5 envíos por hogar/hora cuentan invitaciones creadas, incluidas las ya respondidas o revocadas, y viven en PostgreSQL; el limitador HTTP por usuario sigue siendo en memoria por instancia. La página de aceptación guarda el token en `sessionStorage` solo cuando redirige a inicio de sesión y lo elimina al leerlo; el enlace usa fragmento y nunca viaja en la URL de la API. El Down de 00038 no se usa en entornos con invitaciones o auditoría nueva.
- **Cuota por destinatario (AMUNI-157, ADR-066).** Cinco invitaciones pendientes vigentes y diez altas por 24 horas entre todos los hogares. El límite se aplica al crear y reenviar. Puede retrasar una invitación legítima mientras se libera un cupo.
- **Gestión de sesiones.** El cierre revoca todas las sesiones en la misma transacción. Quedan pendientes la rotación periódica de tokens y la integración de la revocación transaccional en la suspensión futura (doc 05).
- **Purga de sesiones resuelta en AMU-106.** El worker conserva siete días de gracia desde la revocación o vencimiento y purga por lotes. ADR-067 retira `auth_login_throttles` tras 30 días de inactividad y bloqueo vencido.

## Reglas de cambio

1. Toda decisión irreversible de esquema o política requiere ADR con motivación, alternativas y consecuencias.
2. Evitar cambiar el stack aprobado (Go, React + Vite + TanStack, PG19, Docker), salvo argumento verificable y autorización.
3. Si un modelo histórico contradice una invariante, priorizar la invariante y documentar la corrección.
4. Si no hay conexión a Orbit, generar propuesta de tareas pero no afirmar que se crearon.

## Movimientos personales

AMU-113 permite editar categoría y descripción con auditoría. Los cambios contables se corrigen con reversión y un movimiento nuevo. Cuando las épicas de obligaciones y gastos compartidos introduzcan sus vínculos, el flujo deberá bloquear las reversiones de pagos de obligaciones o gastos compartidos hasta gestionar su corrección (EP-08 / AMU-114).

- **Idempotencia tras recargar:** los formularios de movimientos, metas y otras operaciones con claves solo en memoria pueden duplicar un registro si el servidor confirma la escritura, se pierde la respuesta y se reenvía el formulario tras recargar.
- **Gastos compartidos (AMUNI-157).** A → B → A conserva ambas claves pendientes en memoria. Tras recargar solo se recupera el último intento persistido por destino (ADR-066).

## Presupuestos mensuales (ADR-034)

- AMUNI-155 incorpora el presupuesto del hogar (ADR-064 propuesto). Las categorías compartidas requieren clasificación explícita. Evaluar el coste de listar todos los pagos del mes para clasificar y la contención del bloqueo con EP-08 en hogares con actividad alta.
- En PostgreSQL 19.0, el caso sintético de `db-explain.sql` con 51 000 movimientos leyó 239 gastos candidatos en el mes consultado. El plan usó `financial_transactions_history_kind_idx` (00017) y `financial_transactions_reversal_key`, con 250 bloques compartidos en caché y 0,282 ms de ejecución en esa corrida. El conjunto carecía de reversiones.
- El resumen consulta los movimientos del mes en cada lectura. Si los espacios con mucho historial elevan el coste, evaluar el plan con datos representativos antes de materializar resultados. Recategorizar o revertir cambia el resumen de forma inmediata, incluso para meses anteriores.
- Una suma que supera el rango de `int64` devuelve un error interno en lugar de truncar el importe. El gasto neto puede ser negativo por devoluciones de otro mes o categoría. El disponible puede quedar bajo cero o superar el tope.
- La migración 00019 impide deshacer el esquema con datos o auditoría presupuestaria. Si fuese necesario revertir la aplicación, conservar el esquema y aplicar una corrección hacia adelante.

## Ideas posteriores al MVP

- **Eventos y proyectos del hogar (AMUNI-168, ADR-059).** Medir el coste de las sumas y la paginación de candidatos con historiales largos y la contención con EP-08. Validar con usuarios si esperan que al mover un gasto se muevan también ajustes anteriores. Hoy cada ajuste hereda el vínculo solo al crearse.
- **Grupos y viajes compartidos (AMUNI-152).** Espacio compartido temporal para repartir gastos de un viaje y liquidar quién debe a quién, reutilizando el motor de gastos compartidos de EP-08/EP-09. Quedan abiertos los invitados sin cuenta, varias monedas, la simplificación de deudas, el cierre y el plan.

## Despliegue de proyecciones de EP-09

Aplicar 00060 y 00061 antes del backend actualizado. Desplegar también el cliente que distingue una devolución compartida de una conciliación de saldo. El Down de 00060 recupera las lecturas anteriores, que omiten devoluciones y pueden truncar páginas. El de 00061 restaura las dos fachadas de escritura previas y elimina la función usada por las consultas de cuentas nuevas. Revertir solo en desarrollo, con tráfico detenido y el backend anterior. En despliegues con actividad compartida se corrige hacia adelante para evitar reabrir la corrección de saldos iniciales. Ninguna de las dos migraciones reescribe asientos.

### Planes del historial y del presupuesto en PostgreSQL 19.0

El 2026-12-20 se midieron 90 000 movimientos ordinarios en 1 000 espacios sintéticos, más 4 012 gastos compartidos con una anulación cada cinco gastos. Para reproducir, usar la carga de ADR-050 en una base de pruebas aislada y migrada y pasar `backend/db/migrations/00047_shared_expense_consumption_projection.sql` como argumento a `task db:explain-shared`. La página solicita 50 resultados y el presupuesto abarca noviembre de 2026. Los tiempos son medianas de las ejecuciones 6 a 8 de `EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE` sobre las consultas generadas por sqlc, en milisegundos.

| Vínculos del titular | Modo | Historial compartido | GetBudgetBreakdown |
|---|---|---:|---:|
| 4 000 | auto | 17,899 | 17,983 |
| 4 000 | force_generic_plan | 18,114 | 17,970 |
| 12 | auto | 1,747 | 0,892 |
| 12 | force_generic_plan | 1,714 | 0,882 |

En `auto`, las dos consultas usaron cinco planes personalizados y tres genéricos en cada espacio. Las funciones internas conservan `force_custom_plan`. En el caso denso, la octava ejecución del historial devolvió 50 filas con 29 207 aciertos de búfer. El desglose usó `financial_transactions_history_kind_idx` para 311 gastos ordinarios y agregó 3 200 consumos compartidos con 32 810 aciertos en total.

El cuerpo SQL del historial denso pasó de 8,765 ms en 00047 a 15,855 ms en 00060 (mediana de tres ejecuciones calientes con plan personalizado). El coste adicional corresponde a leer las partidas antes de paginar. En el caso disperso se accedió a 12 vínculos por `shared_expense_postings_personal_idx`. En ambos casos se buscaron las partidas por `journal_postings_journal_entry_id_idx`, y los originales y contraasientos por sus índices. El coste crece con el historial propio. Estas mediciones locales excluyen la red y el procesamiento HTTP.

## Política y confirmaciones pendientes en hogares

ADR-055 define la política `NO_REIMBURSEMENT` de EP-09 y la confirmación del participante. La proyección de presupuesto e historial incluye el consumo contabilizado de EP-08. Desde 00048, toda financiación nueva usa una cuenta o tarjeta propia activa. El tratamiento de datos anteriores con pago externo se conserva por compatibilidad histórica. ADR-053 mantiene separados el consumo y los pagos de reembolso.

**Despliegue de 00048.** La revisión y las migraciones 00041–00046 solo se han ejecutado en bases locales. Aplicar la migración y desplegar el backend juntos, con el tráfico pausado. La migración retira la firma de 15 argumentos y el backend nuevo usa la de 14. Los reintentos que lleguen a la reserva con una clave anterior al cambio devuelven `409 IDEMPOTENCY_KEY_REUSED` porque cambió la huella al retirar `ExternalPayment`. Una confirmación histórica sin cuenta devuelve `400 VALIDATION_FAILED` en `accountId` antes de consultar la reserva.

### Confirmaciones de anulación pendientes tras un retiro

Una parte pendiente queda bloqueada mientras su integrante esté inactivo. El retiro del pagador puede dejar un gasto en `PENDING_PAYER`. El retiro de quien debe confirmar una anulación puede dejarlo en `VOIDING`. ADR-056 define el cierre administrativo auditado para ambos estados. Cualquier reversión en un libro personal requiere autorización de su titular y conserva la trazabilidad de los asientos.

## Fallo intermitente al consultar una tarjeta después de revertir una compra a cuotas

La revisión de AMUNI-150 observó un 500 en el GET de cuenta de `TestCardInstallmentPurchaseLifecycleBudgetsAndDerived`, después de recibir el 201 de la reversión. La causa sigue abierta. La prueba pasó 30 de 30 veces con detector de carreras en `4f86e48` y en la rama, con el resto de `cmd/api` corriendo en paralelo sobre PostgreSQL 19.

Si vuelve a ocurrir, la prueba registra el cuerpo HTTP y, ante fallos de PostgreSQL o del pool, la operación, el SQLSTATE disponible y el estado del contexto. El diagnóstico omite parámetros de consultas y credenciales.

El GET de cuenta usa una transacción `REPEATABLE READ` de solo lectura para que el saldo, las cuotas y la obligación activa correspondan al mismo instante. En integración se observó un interbloqueo de un GET de cuenta concurrente con la prueba de `TRUNCATE ... CASCADE`. Esa prueba ahora cede los bloqueos al agotar 50 ms y vuelve a intentar la comprobación de inmutabilidad. Sigue sin confirmarse la causa del 500 histórico.

## Despliegue del resumen de Pagos

Publicar la API con `GET /obligation-occurrences/summary` antes de la web que lo consume. Para retirar el endpoint, revertir primero la web. Sin esa ruta la lista sigue disponible, pero el resumen muestra un error. La consulta elimina el límite de páginas del cliente y conserva el coste de recuperar calendarios sin cobertura. Ante un total por moneda superior a `int64`, revisar el volumen agregado sin registrar importes privados.

## Despliegue de purga y vínculos por tipo

Se reutilizan la purga de 00004 y la cascada de 00059, sin migraciones nuevas. El primer ciclo puede encontrar muchas reservas vencidas. Vigilar los errores de purga y el retraso del outbox. Las respuestas privadas purgadas son irrecuperables por reversión de código. Si se revierte el worker, se interrumpe la purga hasta restablecerlo. En un rollback de la web se debe conservar la validación del servidor de ADR-036 para impedir vínculos incompatibles nuevos. Los vínculos históricos quedan intactos.

## Reversión de despliegue de AMUNI-150

La migración 00059 bloquea su Down en cuanto existe historial de usos. Mantén el esquema y aplica una corrección hacia adelante. Si hay que retroceder el backend, conserva el cálculo de progreso de ADR-057 en las lecturas de metas. La fachada SQL sigue reapartando en la reversión ordinaria, pero un backend anterior puede devolver códigos genéricos en los casos de rechazo.

## Orden de integración de AMUNI-149

Integra las migraciones 00047 y 00048 antes de la 00049. Goose se ejecuta sin `-allow-missing`.

## Reversión de esquema de EP-09

La migración 00050 añade una lectura derivada. Su Down conserva los snapshots y asientos.

ADR-053 conserva el agregado contable por hogar y atribuye las aplicaciones por pareja. La conciliación reconoce el adelanto todavía no exigible y el efectivo saliente en tránsito. La migración 00051 rechaza el Down si existen pagos, para preservar el historial que vincula los asientos.

El Down de 00052 se detiene si existe un hogar archivado o un evento de salida voluntaria. La reversión operativa conserva esos hechos mediante una migración posterior.

El Down de 00053 se detiene si hay perdones registrados.

El cierre administrativo conserva las tareas de reversión hasta que sus titulares confirmen desde su bandeja personal, incluso si salieron. El Down de 00054 se detiene cuando existe evidencia de un cierre.

El Down de 00055 se detiene si existe un ajuste vinculado. Las partes de ajustes con reversión pendiente mantienen su efecto exigible hasta la autorización de su titular. Se excluyen de nuevas aplicaciones durante la reversión.


La migración 00057 registra los cambios del ciclo en `audit_events` en la misma transacción, con identificadores del actor, hogar, recurso, contraparte y original cuando corresponde. Protege los asientos de reembolso y perdón contra la reversión ordinaria. Restaurar las restricciones anteriores falla de forma atómica si hay historial auditado de EP-09.


La migración 00058 conserva las disputas anteriores sin motivo registrado. Las nuevas exigen un motivo enumerado. El Down se detiene si existen motivos registrados para conservar ese historial.

La 00058 cambia la firma de la fachada de comandos de reembolso. La API que aporta `reason` y la migración se despliegan juntas.

### Entornos de desarrollo con migraciones EP-09 previas al PR

Las migraciones 00050–00058 de EP-09 se revisaron en la rama antes de integrarlas a main. Los entornos que aplicaron versiones previas son locales y desechables. Antes de arrancar el backend revisado, deben ejecutar goose `down-to 49` y luego `up`, o recrear la base local con el procedimiento de reset del entorno. Para `postgres_test`, el comando es `task db:reset-test`. Si el Down protegido detecta historial de EP-09, corresponde recrear esa base desechable.

### Planes de reembolso en PostgreSQL

La capacidad por pareja usa un plan personalizado para conservar la selectividad del hogar y de la contraparte al reutilizar conexiones. En un `postgres_test` aislado y migrado, prepara usuarios con `task db:synthetic` y ejecuta `bash infrastructure/scripts/db-explain-reimbursements.sh` con `DB_TEST_MIGRATE_URL` del entorno de pruebas. El script carga 1.400 gastos, ejecuta ocho lecturas consecutivas por consulta y compara `auto` con `force_custom_plan` en la misma conexión. Incluye saldo del hogar, saldo personal, capacidad para registrar, reparto de devoluciones y bandeja. La transacción revierte los datos del escenario y la configuración.

### AMU-092 · Límites y revisión de portabilidad

- Medir duración, contención del pool y rechazos por tamaño sin registrar el contenido. Si 25 s o 64 MiB sin comprimir dejan titulares sin acceso completo, evaluar el trabajo asíncrono privado descrito en ADR-068. La autorización consume cuota y puede consumir un código incluso si se corta la conexión.
- Antes de escalar horizontalmente, coordinar la exclusión simultánea entre procesos. Las ventanas de 3/h y 10/24 h dependen de conservar al menos 24 h de auditoría. Mantener el worker compatible mientras queden avisos por enviar.
- Revisar cada tabla nueva en `TestExportInventory` y cada columna sensible en las proyecciones v1. Aplicar 00070 antes de 00071. La acción `DATA_EXPORTED` sigue en la restricción de auditoría y su registro se elimina a los 365 días o al purgar la cuenta, lo que ocurra antes. El archivo ya entregado queda bajo control del titular. Un alias no impide deducir una identidad por el contexto de una operación.

## Beta privada (AMUNI-160, ADR-073)

Antes de publicar la app confirmar con producto el permiso `beta.manage` para Owner y Admin, las cuotas y la retención propuesta de 30 días. Revisar la política con asesoría jurídica y volver a desplegar la landing. La revisión independiente del alta pidió cambios sin hallazgos críticos ni altos. Confirmar las correcciones antes de publicar. Comprobar el cierre del acceso de arranque del primer Owner y la configuración uniforme en todas las instancias.

El buzón puede reenviar enlaces. Se mantiene la verificación independiente. Un administrador de hogar puede facilitar el registro de invitados sin pasar por consola, según la decisión de producto. Siguen vigentes las cuotas de hogar. Un mensaje en tránsito puede quedar obsoleto y una parada del worker retrasa entregas y purgas. La espera mínima reduce diferencias de latencia sin garantizar tiempos idénticos bajo carga.

### Despliegue de la consola (ADR-070)

Publicar primero las lecturas compatibles de API y después el proxy con la SPA y la ruta de detalle de tickets. Una instancia anterior puede ignorar el filtro de invitaciones o carecer de la lista de responsables. Para revertir, retirar primero esa versión de la SPA. No hay cambios de esquema. Un marcador con filtro de otra persona requiere volver a elegirla al cambiar de sesión.

Revisar el umbral de 15 minutos con latencias reales de entrega y el de 48 horas con el equipo de beta. La purga y las cancelaciones cambian los recuentos. No usarlos como prueba de entrega ni como tasas de conversión.

## AMUNI-161 · Antes de abrir la beta

- Confirmar ADR-074, en especial el reparto del excedente, el desbloqueo sin reapartado automático al revertir y el reemplazo como gasto ordinario. El cupo Free aprobado es de cuatro metas activas por espacio. No activar límites.
- Publicar juntos los textos ES/EN 2026-12-24, API, SPA y landing. Revisar la renovación de aceptación y el historial común anonimizado. No enviar correos nuevos.
- Medir el tiempo de agregación SQL en hogares con muchos años de aportes. El detalle está paginado de 50 en 50 y los totales incluyen toda la historia.
