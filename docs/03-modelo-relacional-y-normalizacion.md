# Modelo relacional, 3FN y plan de migración

## Fuente anterior y estado

Referencia legible: `docs/reference/modelo_relacional_prev_v1.md`. SQL histórico: `docs/reference/001_initial_schema_REFERENCE_ONLY.sql` (**no ejecutarlo automáticamente**). Contiene 33 tablas; constituye un **punto de partida para revisión**, no un esquema validado. La revisión del 2026-12-02 (sección «Convenciones del esquema» y defectos 16–24) es obligatoria para DB-03..DB-06.

## Identificadores

- Entidades con identidad pública estable (`users`, `spaces`, `financial_accounts`, `household_invitations`): PK UUIDv7.
- Alto volumen, relaciones internas (`ledger_accounts`, `journal_entries`, `journal_postings`, allocations, events): PK BIGINT IDENTITY.
- Operaciones consultables externamente (`journal_entries` cuando sea necesario, `financial_transactions`, `transaction_categories`, `shared_expenses`, `settlements`): PK interna BIGINT + `public_id UUID NOT NULL UNIQUE DEFAULT uuidv7()`; no devolver ID interno a clientes.
- No duplicar innecesariamente `public_id` en cada tabla de unión o posting.

## Normalización

1. **1FN:** no listas de participantes/importes/categorías en columnas; una fila por participación o pago.
2. **2FN:** atributos funcionalmente dependientes de clave completa; `budget_allocations(budget_id,category_id)` y `plan_entitlements(plan_id,capability)`.
3. **3FN lógica:** identidad y datos del usuario separados de membresías y de credenciales; cuenta visible separada de naturaleza contable; detalles de hogar separados de espacio; plan y beneficios separados de suscripción; las operaciones financieras separadas de asientos y partidas; los importes de reparto separados de fondos pagados.
4. **Redundancia controlada:** `space_id`/`currency_code` copiados en `journal_postings`, y columnas discriminadoras (`space_kind`, `ledger_class`, `account_kind`) copiadas para FKs compuestas. Son inmutables (ver convenciones) y existen solo para que la base de datos garantice la regla de forma declarativa.

## Catálogo del núcleo / claves relevantes

| Tabla | PK | Claves y restricciones críticas |
|---|---|---|
| `currencies` | `code CHAR(3)` | minor_units 0..4; el seed carga USD (producto solo USD, ADR-018) más GTQ/MXN/HNL como reserva regional (decisión DB-04); filas usadas no se modifican (política; ver H-08 del informe DB-10) |
| `users` | uuidv7 | `email` guardado normalizado (`CHECK (email = lower(btrim(email)))`) y único; `display_name` nullable, con CHECK de 1–60 caracteres, hasta 240 bytes y `btrim(display_name) = display_name`; `preferred_locale IN ('es','en')`; `time_zone` IANA (default `America/El_Salvador`); `avatar_icon` y `avatar_color` nullable y restringidos a nombres; `week_start` lunes o domingo (default `MONDAY`); `hide_amounts_by_default` booleano (default `false`); `email_verified_at`; estado ACTIVE/SUSPENDED/CLOSED |
| `user_credentials` | user_id | hash Argon2id en formato PHC (incluye parámetros); tabla aparte para que ninguna consulta de `users` arrastre el hash |
| `user_sessions` | bigint | `token_hash bytea UNIQUE` (`octet_length = 32`), `kind` USER/CONSOLE, `absolute_expires_at`, `idle_expires_at`, `revoked_at`, `mfa_verified_at` (consola); índice `(user_id) WHERE revoked_at IS NULL` |
| `user_tokens` | bigint | `purpose` (EMAIL_VERIFY, PASSWORD_RESET), `token_hash bytea UNIQUE`, `expires_at`, `consumed_at`; consumo atómico con `UPDATE … WHERE consumed_at IS NULL AND expires_at > now() RETURNING` |
| `mfa_totp_factors` | bigint | un activo por `(user_id, purpose)` para USER y CONSOLE en 00073, secreto **cifrado** en aplicación (AES-GCM, `key_id` para rotación), `last_used_step` contra reutilización; códigos de recuperación en tabla aparte, hasheados y de un solo uso |
| `console_roles` | user_id | un rol administrativo por usuario, sin acceso a espacios |
| `console_challenges` | user_id | FK al rol con borrado en cascada, hash único, alta cifrada opcional y cinco intentos en cinco minutos |
| `console_events` | bigint | historial administrativo de 365 días, UUID de actor y objetivo, acción, fecha, rol y resultado |
| `mfa_recovery_codes` | bigint | `purpose` inmutable USER o CONSOLE, `code_hash bytea UNIQUE` de 32 bytes, `used_at` para registrar el consumo |
| `auth_events` | bigint | append-only: login, fallo, cambio de contraseña, revocación, MFA; sin contraseñas ni tokens |
| `audit_events` | bigint | append-only: actor, acción tipada, recurso, `request_id` y `space_id` opcional. La corrección de apertura incluye dos importes en unidades menores |
| `spaces` | uuidv7 | `kind` PERSONAL/HOUSEHOLD, `currency_code` FK; `UNIQUE (id, kind, currency_code)` para FKs con discriminador; `kind` y `currency_code` inmutables |
| `households` | space_id | `space_kind = 'HOUSEHOLD'` + FK `(space_id, space_kind) → spaces(id, kind)` (sin trigger) |
| `space_memberships` | bigint | `UNIQUE(space_id,user_id)`; estados ACTIVE/LEFT/REMOVED (sin INVITED: eso vive en invitaciones); CHECK de coherencia entre estado y `left_at`; al volver a un hogar se reactiva la fila y el historial queda en `space_membership_events` |
| `space_membership_events` | bigint | append-only: alta, salida, expulsión, cambio de rol, con actor y fecha |
| `household_invitations` | uuidv7 | `token_hash` único, vencimiento, estado; email normalizado; índice único parcial: una invitación PENDING por `(hogar, email)` |
| `ledger_accounts` | bigint | `UNIQUE(id,space_id,currency_code)`; `space_kind = 'PERSONAL'` + FK `(space_id, space_kind, currency_code)` → el hogar no puede tener ledger (ADR-021); `class`; `system_key` opcional (`OPENING_EQUITY`, `BALANCE_ADJUSTMENT`, `INCOME`, `EXPENSE`, `HOUSEHOLD_RECEIVABLE`, `HOUSEHOLD_PAYABLE`) con `counterparty_space_id` para las cuentas por hogar; índice único parcial `(space_id, system_key, counterparty_space_id) NULLS NOT DISTINCT WHERE system_key IS NOT NULL` (una cuenta de sistema por clave; las `HOUSEHOLD_*`, una por hogar contraparte) |
| `ledger_account_balances` | ledger_account_id | saldo materializado inicializado en cero al crear la cuenta; se actualiza en la misma transacción al contabilizar o revertir (ADR-024) |
| `financial_accounts` | uuidv7 | `UNIQUE(ledger_account_id)`; FK `(ledger_account_id, space_id, currency_code, ledger_class) → ledger_accounts(id, space_id, currency_code, class)`; CHECK `kind`↔`ledger_class` (CASH/BANK/OTHER_ASSET/RECEIVABLE → ASSET; CREDIT_CARD/OTHER_LIABILITY/LOAN/INFORMAL_DEBT → LIABILITY); `UNIQUE (id, kind)` y `UNIQUE (id, space_id)` |
| `credit_card_details` | financial_account_id | `account_kind = 'CREDIT_CARD'` + FK `(financial_account_id, account_kind) → financial_accounts(id, kind)`; CHECK de `statement_day` y `due_day` entre 1 y 31; `card_color` obligatorio, con CHECK de la paleta del avatar y valor inicial `green`; si el mes tiene menos días, la fecha calculada usa el último día del mes |
| `loan_details` | financial_account_id | 1:1 con `financial_accounts`, FK compuestas por `(id, kind)` y `(id, space_id)`; `account_kind` LOAN/INFORMAL_DEBT; `creditor` 1–120 y `original_minor` 1..10^14 obligatorios; `LOAN` exige `annual_rate_e4` 0..9 999 999, `term_months` 1..600, `payment_day` 1..31 y `start_date`; `INFORMAL_DEBT` admite sus opcionales en NULL |
| `loan_payment_details` | transaction_id | append-only e inmutable; FK `(transaction_id, space_id) → financial_transactions(id, space_id)` y `(category_id, space_id, category_kind) → transaction_categories(id, space_id, kind)` con `category_kind = 'EXPENSE'`; `principal_minor`, `interest_minor`, `fees_minor` no negativos con suma 1..10^14; `app_runtime` solo tiene SELECT |
| `receivable_details` | financial_account_id | 1:1 con `financial_accounts`, FK compuestas por `(id, kind)` y `(id, space_id)`; `account_kind = RECEIVABLE`; `debtor` 1–120 y `original_minor` 1..10^14 obligatorios; `expected_date` 1900–9999 y `note` ≤500 opcionales; columnas clave inmutables |
| `receivable_collection_details` | transaction_id | append-only e inmutable; FK `(transaction_id, space_id) → financial_transactions(id, space_id)` y `(category_id, space_id, category_kind) → transaction_categories(id, space_id, kind)` con `category_kind = 'INCOME'`; `principal_minor` e `interest_minor` no negativos con suma 1..10^14; `app_runtime` solo tiene SELECT |
| `card_installment_plans` | transaction_id | 1:1 inmutable con una compra `EXPENSE` de cuenta `CREDIT_CARD` del mismo espacio (trigger); `installment_count` 2..60, `installment_minor` 1..10^14, `first_installment_date` civil, `annual_rate_e4` opcional 0..9 999 999; `app_runtime` solo tiene SELECT y escribe la fachada `create_card_installment_plan` |
| `goals` | bigint | UUIDv7 público; FK al espacio PERSONAL en USD; objetivo 1..10^14; estado ACTIVE/ARCHIVED y fecha de archivo coherentes. |
| `goal_contributions` | bigint | UUIDv7 público; FK `(goal_id, space_id)`; aporte o retiro de 1..10^14; historial inmutable con una única anulación por actor. |
| `transaction_categories` | bigint | `public_id`; `UNIQUE(id,space_id)`; único `(space_id, kind, lower(name))`; parent del mismo espacio y mismo `kind`; dimensión de clasificación, no cuenta contable (ADR-023) |
| `journal_entries` | bigint | `public_id` UUIDv7 único; FK `(space_id, space_kind, currency_code)` para espacios personales y reversión única del mismo espacio y moneda |
| `journal_postings` | bigint | FK entrada/ledger mismo espacio y moneda, lado de movimiento válido, importe con tope |
| `financial_transactions` | bigint | public_id único, entrada única, misma cuenta/espacio, clase de operación, `category_id` del mismo espacio |
| `shared_expenses` | bigint | public_id único, hogar válido, estado |
| `shared_expense_replacements` | original_id bigint | 00068 enlaza dos gastos del mismo hogar, con destino único e ID creciente. Solo la fachada escribe el vínculo inmutable (ADR-065). |
| `shared_expense_allocations` | bigint | miembro/importe, suma al confirmar |
| `shared_expense_payments` | bigint | pagador/fuente autorizados, suma al confirmar |
| `settlements` | bigint | participantes del hogar, origen/beneficiario distintos |
| `settlement_expenses` | composite | misma pertenencia al hogar, no sobreasignar |
| `settlement_payments` | bigint | transiciones y suma <= liquidación |
| `idempotency_records` | bigint | `UNIQUE(actor_user_id, operation, idempotency_key)`, `request_hash bytea` (SHA-256), referencia al recurso creado; sin estados IN_PROGRESS/FAILED (doc 04); `expires_at` + purga |
| `outbox_events` | bigint | `event_id uuid` único para deduplicar en consumidores; `available_at`, `attempts`, `last_error` saneado, `processed_at`; payload solo con IDs |

La migración 00040 preserva una instantánea histórica del reparto de cada gasto. Verifica al confirmar la transacción la suma de las asignaciones y la financiación única por el total. El runtime solo puede leer hechos compartidos. La migración 00041 incorpora la fachada de comandos y guarda las referencias contables en `shared_expense_postings`, sin permisos de lectura para el runtime. Los eventos de comandos registran identificadores y quedan fuera de la proyección del hogar. La migración 00042 guarda los pesos de prellenado aparte de las asignaciones, y la 00043 habilita los tipos de auditoría central de los comandos y de la regla por defecto. El `Down` bloquea las tablas y aborta si encuentra historia. En entornos con datos, corregir hacia adelante.

## ER núcleo simplificado

```mermaid
erDiagram
  USERS ||--o{ SPACE_MEMBERSHIPS : belongs_to
  USERS ||--o| USER_CREDENTIALS : authenticates_with
  USERS ||--o{ USER_SESSIONS : opens
  SPACES ||--o{ SPACE_MEMBERSHIPS : has
  SPACES ||--o{ LEDGER_ACCOUNTS : owns
  SPACES ||--o{ JOURNAL_ENTRIES : contains
  LEDGER_ACCOUNTS ||--o{ JOURNAL_POSTINGS : receives
  LEDGER_ACCOUNTS ||--|| LEDGER_ACCOUNT_BALANCES : summarized_by
  JOURNAL_ENTRIES ||--|{ JOURNAL_POSTINGS : composed_of
  JOURNAL_ENTRIES ||--o| FINANCIAL_TRANSACTIONS : describes
  SPACES ||--o| HOUSEHOLDS : extends
  HOUSEHOLDS ||--o{ SHARED_EXPENSES : contains
  SHARED_EXPENSES ||--|{ SHARED_EXPENSE_PAYMENTS : financed_by
  SHARED_EXPENSES ||--|{ SHARED_EXPENSE_ALLOCATIONS : allocated_to
  HOUSEHOLDS ||--o{ SETTLEMENTS : holds
```

## Defectos / huecos detectados en el SQL histórico: resolver ANTES de baseline

1. Trigger diferido de balance puede presentar carreras con inserciones simultáneas sobre un mismo asiento; diseñar **ruta única de publicación**/bloqueo, privilegios insert restringidos y tests concurrentes. No declarar garantía sin probar. Diseño recomendado en doc 04.
2. Las partidas no deben permitirse en una entrada publicada fuera de su operación atómica; rechazo de inserciones tardías por DB/protocolo. La inmutabilidad de `UPDATE/DELETE` no basta.
3. El histórico no garantiza todos los estados de membresía **ACTIVE**, solo existencia de membresía; autorización en servicios y constraints/transiciones donde posible.
4. Falta garantizar que `households` solo apunte a espacios HOUSEHOLD y que un `financial_account` de tarjeta apunte a un ledger `LIABILITY`. Se resuelve de forma declarativa con columnas discriminadoras y FKs compuestas (catálogo), sin triggers.
5. Un `shared_expense` en estado CONFIRMED puede tener sumas incorrectas si no hay validación transaccional y bloqueo sobre fila padre.
6. `shared_expense_payments` enlaza al `source_transaction_id` pero la FK sola no prueba titularidad, tipo EXPENSE, o autorización del pagador; verificarlo.
7. `settlement_expenses` puede conectar hogares distintos: agregar vínculo compuesto o garantía equivalente.
8. `obligation_occurrences.payment_transaction_id` puede apuntar a otro espacio: proteger con vínculo compuesto o comprobación segura.
9. Revisión del catálogo moneda: el esquema anuncia una moneda por espacio; definir si `financial_account` puede diferir (MVP: no), y proteger igualdad en todas las rutas. El seed histórico (USD, EUR, JPY) no corresponde al mercado de lanzamiento; MVP: solo USD (ADR-018); el seed inicial carga únicamente USD.
10. Falta modelo completo del ciclo de vida de sesión/MFA/roles. Con auth propia (ADR-008) se agregan en `0001` las tablas `user_credentials`, `user_sessions`, `user_tokens`, `mfa_totp_factors` y `auth_events` (catálogo).
11. `journal_entries` no tiene estado DRAFT/POSTED; si solo contiene POSTED, impedir que otros caminos inserten cabeceras sin partidas y establecer control de publicación.
12. No conceder a rol de runtime privilegios DDL ni `TRUNCATE`; usar rol migración separado y revocar `UPDATE/DELETE` contables.
13. El orden y alcance de los triggers deben probarse con aislamientos `READ COMMITTED` y `SERIALIZABLE` y con transacciones concurrentes.
14. `ON DELETE` y retención: nunca hacer cascada destructiva sobre entradas financieras confirmadas.
15. El esquema anterior es **una sola transacción** con todas las tablas; dividir en migraciones incrementales versionadas y repetibles en BD vacía.
16. **Funciones ejecutables por `PUBLIC`.** PostgreSQL concede `EXECUTE` a `PUBLIC` por defecto en cada función nueva. Toda función (en especial las `SECURITY DEFINER`) requiere `REVOKE EXECUTE … FROM PUBLIC`, `SET search_path = amuniva, pg_temp` y `GRANT` explícito solo al rol que la usa.
17. **Contradicción categoría/cuenta contable.** La versión original del doc 04 contabilizaba «Alimentación» como cuenta del ledger, y el SQL tiene además `transaction_categories`. Hay que elegir uno. Recomendación: categorías como dimensión de `financial_transactions` y una sola cuenta EXPENSE/INCOME por espacio (ADR-023, aprobado 2026-12-03). Así renombrar, fusionar o recategorizar no toca el libro inmutable.
18. **Importes sin tope.** `bigint` admite hasta ~9,2·10¹⁸; un valor basura rompe sumas en Go (`int64`). Agregar `CHECK (amount BETWEEN 1 AND 100000000000000)` (10¹⁴ unidades menores, mil millones de USD) en postings y demás importes, y validar el mismo tope en la API.
19. **`INVITED` duplicado.** `space_memberships.status = 'INVITED'` repite el estado de `household_invitations`; quitarlo (una sola fuente de verdad).
20. **Reingreso al hogar imposible.** `UNIQUE(space_id,user_id)` impide una segunda membresía tras salir. Se reactiva la misma fila y el historial va a `space_membership_events`; la unicidad se conserva porque respalda las FKs de asignaciones y pagos.
21. **Columnas clave mutables.** Nada impide cambiar `spaces.kind`, `spaces.currency_code` o `ledger_accounts.class` en filas aún no referenciadas. Conceder `UPDATE` por columna solo sobre campos editables (`name`, `status`…) y añadir trigger de inmutabilidad como defensa.
22. **Sin zona horaria del usuario.** Presupuestos, vencimientos y cortes de mes necesitan la zona del usuario; agregar `users.time_zone` (IANA). `effective_date` es fecha local del usuario; `created_at` es `timestamptz`.
23. **Nombres sin normalizar.** Unicidad de categorías y emails sensible a mayúsculas/espacios; normalizar en Go (trim, NFC, minúsculas en email) y reforzar con CHECK/índices sobre `lower()`.
24. **FKs sin índice.** PostgreSQL no indexa el lado que referencia; cada FK necesita índice de soporte salvo justificación (lo comprueba DB-10).

## Convenciones del esquema (revisión 2026-12-02)

**Tipos y nombres**

- Tablas en plural `snake_case`; constraints con nombre explícito (`<tabla>_<columnas>_<tipo>`: `_pkey`, `_key`, `_fkey`, `_check`, `_idx`) para que los errores se mapeen a códigos estables en Go.
- Enumeraciones como `text` + `CHECK (x IN (…))`, no `ENUM` de PostgreSQL: agregar o retirar valores es una migración simple. En Go se modelan como tipos con constantes (overrides de `sqlc`).
- Texto como `text` + `CHECK (char_length(x) BETWEEN 1 AND n)` y `CHECK (btrim(x) <> '')` en nombres obligatorios.
- Dinero: `bigint` en unidades menores con tope (defecto 18). Nunca `numeric` para importes almacenados ni `money`.
- Tiempo: `timestamptz` para instantes; `date` para fechas efectivas locales. `updated_at` lo fija la aplicación en el mismo `UPDATE`.
- Hashes y tokens: `bytea` con `CHECK (octet_length(x) = 32)`.

**Integridad declarativa antes que triggers**

- Reglas entre tablas con FKs compuestas y columnas discriminadoras (`space_kind`, `ledger_class`, `account_kind`) en lugar de triggers, cuando sea posible: son más baratas, no tienen carreras y PostgreSQL las garantiza bajo concurrencia.
- Triggers solo para lo que no se expresa con constraints: balance del asiento, inmutabilidad y escrituras tardías.
- `ON DELETE RESTRICT` (o el default `NO ACTION`) en todo dato financiero o de membresía. `CASCADE` solo en datos efímeros de auth (sesiones, tokens) del propio usuario.
- Cada FK con índice de soporte; paginación con índices `(scope, effective_date DESC, id DESC)`.

**Acceso desde Go (sqlc + pgx)**

- `sqlc` lee el esquema directamente de `db/migrations` (entiende las anotaciones de goose) y genera con `sql_package: pgx/v5`.
- Los structs generados por `sqlc` no salen de la capa de repositorio: la API usa DTOs propios. Así nunca se serializa un ID interno BIGINT ni una columna sensible por accidente (sin `emit_json_tags`).
- Consultas con columnas explícitas (no `SELECT *` en código de dominio) y siempre acotadas por espacio autorizado.
- `sqlc vet` en CI con reglas mínimas (por ejemplo, prohibir `DELETE`/`UPDATE` sin `WHERE`).
- Transacciones en la capa de aplicación con `pgx.BeginTxFunc`; reintento acotado ante `40001`/`40P01` solo en operaciones idempotentes.

## Roles y privilegios

| Rol | Login | Uso |
|---|---|---|
| `amuniva_owner` | No | Dueño del schema `amuniva` y de todos los objetos. Nadie se conecta como él |
| `app_migrator` | Sí | Ejecuta goose; hace `SET ROLE amuniva_owner`. Solo en el job de migración; EXECUTE de `verify_ledger_balances`/`rebuild_ledger_balances` y SELECT de `ledger_balance_repairs` |
| `app_runtime` | Sí | API. Solo DML concedido tabla por tabla; nunca dueño de objetos |
| `app_readonly` | Sí | Diagnóstico y respaldos lógicos si hacen falta; sin acceso a tablas de auth ni auditoría |
| `app_worker` | Sí | Ejecuta las funciones de reclamo, confirmación, reintento, purgas y EXECUTE de `verify_ledger_balances`, `claim_obligation_schedules` y `materialize_obligation_occurrences`. Carece de acceso directo a tablas y secuencias |

- `REVOKE ALL ON SCHEMA public FROM PUBLIC`; `REVOKE ALL ON DATABASE … FROM PUBLIC`; `app_runtime` solo `USAGE` sobre `amuniva`.
- Grants **explícitos en cada migración**, sin `ALTER DEFAULT PRIVILEGES` amplios (evita conceder por accidente `UPDATE/DELETE` sobre tablas contables).
- Tablas contables (`journal_entries`, `journal_postings`, `ledger_account_balances`): `app_runtime` solo `SELECT`; la escritura pasa por la función de contabilización (doc 04).
- Tablas append-only (`auth_events`, `space_membership_events`, auditoría): `INSERT, SELECT`, sin `UPDATE/DELETE`.
- Los grants de `UPDATE` por columna limitan qué columnas puede escribir cada rol. Los triggers `AM001` y `AM003` validan los cambios de valor. El runtime carece de `TRUNCATE`, `REFERENCES` y `TRIGGER`.
- El `search_path` del migrador sitúa `goose_db_version` en el schema `amuniva`. Su dueño es `amuniva_owner`. Los roles de aplicación carecen de privilegios sobre esa tabla.
- Límites por rol (valores por defecto de sesión; no impiden que una sesión comprometida los cambie): `ALTER ROLE app_runtime SET statement_timeout = '5s'`, `lock_timeout = '2s'`, `idle_in_transaction_session_timeout = '15s'`, `search_path = amuniva`. `app_worker` usa los mismos valores iniciales.
- Una prueba de integración compara la matriz real de privilegios (`information_schema.role_table_grants`, `routine_privileges`) con la esperada; un grant nuevo sin actualizar la prueba la rompe.
- **Sin RLS en el MVP** (ADR-025): el aislamiento se garantiza con FKs compuestas por espacio, autorización en el servicio y pruebas negativas. Se reevalúa si aparece acceso a la BD fuera de la API.

## Política de migraciones

- Archivos goose numerados secuencialmente (`00001_…sql`), uno por cambio lógico, con `-- +goose Up` y `-- +goose Down`; funciones entre `-- +goose StatementBegin/End`.
- **Producción: solo hacia adelante.** El `Down` existe para desarrollo y pruebas (CI ejecuta `up → down a 0 → up` desde base vacía); en producción un error se corrige con una migración nueva. Nunca se editan migraciones ya aplicadas en un entorno compartido.
- Cada migración fija `SET lock_timeout = '5s'` para no bloquear la app esperando un lock.
- Índices sobre tablas con datos: `CREATE INDEX CONCURRENTLY` en una migración marcada `-- +goose NO TRANSACTION`.
- Cambios incompatibles en dos pasos (expandir → desplegar código → contraer). Agregar `NOT NULL` o constraints a tablas grandes con `NOT VALID` y `VALIDATE CONSTRAINT` aparte.
- Datos de referencia (USD, cuentas de sistema) en migraciones; datos de prueba en scripts separados que nunca corren en producción.

## Decisiones DB-03 (propuestas 2026-12-07; aprobadas por el titular 2026-12-07)

- `00001_core_identity_spaces.sql` contiene las 13 tablas de identidad y espacios, el seed de USD (2 unidades decimales), índices, triggers y grants. Los IDs públicos de usuarios, espacios e invitaciones usan `uuidv7()`. Las sesiones, tokens, factores y códigos MFA, eventos y membresías usan `BIGINT GENERATED ALWAYS AS IDENTITY`. El `Down` elimina los objetos y sus datos en orden de dependencias en desarrollo y CI. En producción se corrige con una nueva migración hacia adelante y se ensaya cualquier restauración en un entorno aislado.
- Los emails de usuarios e invitaciones se guardan en minúsculas, sin espacios al inicio o al final, con un máximo de 254 caracteres y al menos una arroba. La aplicación valida el formato y la zona horaria IANA. Los estados usan `text` con `CHECK`; los instantes usan `timestamptz`. Sesiones, tokens, códigos de recuperación e invitaciones guardan hashes de 32 bytes. Las credenciales guardan un PHC de Argon2id, y los factores TOTP guardan el secreto cifrado y su `key_id`. Solo sesiones y tokens admiten borrado en cascada desde un usuario. Los eventos de auth registran tipo, instante y usuario opcional.
- Un usuario tiene como máximo un espacio personal y cada espacio personal admite como máximo una membresía. Una columna generada y una FK compuesta exigen que esa membresía sea del titular. El alta de usuario debe provisionar el espacio personal y su membresía `OWNER` en la misma transacción de aplicación. `households` y las membresías comprueban el tipo por FK compuesta. El reingreso a un hogar reactiva la fila existente y registra un evento. La FK compuesta de eventos comprueba que el espacio y el usuario correspondan a la membresía.
- Solo puede existir una invitación `PENDING` por hogar y email. `PENDING` y `EXPIRED` requieren `responded_at IS NULL`. `ACCEPTED`, `DECLINED` y `REVOKED` requieren el instante de respuesta o revocación. La búsqueda pendiente excluye las invitaciones vencidas aunque su estado aún sea `PENDING`. Para volver a invitar, la aplicación marca la invitación vencida como `EXPIRED` e inserta otra con un hash y un vencimiento nuevos. `token_hash` y `expires_at` quedan fuera del grant de `UPDATE` y el trigger de inmutabilidad los protege con `AM001`.
- `user_tokens.consumed_at`, `mfa_recovery_codes.used_at` y `user_sessions.revoked_at` se pueden establecer desde `NULL` una sola vez. El trigger rechaza cualquier cambio posterior con `AM003`, incluso volver a `NULL`.
- Los roles reciben grants explícitos. `app_runtime` solo actualiza las columnas concedidas. Los triggers protegen las columnas inmutables (`AM001`), los eventos append-only (`AM002`) y las marcas definitivas (`AM003`). Sus funciones son `SECURITY INVOKER` con `search_path` fijo. Los roles de aplicación y `PUBLIC` carecen de `EXECUTE`. `app_readonly` tiene `SELECT` únicamente en monedas, espacios, hogares, membresías y eventos de membresía; tampoco lee `auth_events` ni `audit_events`. El runtime inserta valores de identidad por defecto sin grants sobre las secuencias.
- Las consultas sqlc proyectan columnas explícitas, aíslan el hash de contraseña en la consulta de credenciales, distinguen la clase de sesión, consumen tokens en un solo `UPDATE … RETURNING` y listan espacios mediante membresías `ACTIVE`. Los permisos por actor y operación corresponden a los servicios (ADR-025).

### Hogares (ADR-048)

- La migración 00037 aplica la unicidad parcial por `user_id` para `space_kind = 'HOUSEHOLD' AND status = 'ACTIVE'`. Conserva las filas de membresías inactivas y sus eventos. Si existen membresías activas duplicadas, la migración falla completa.
- `app_runtime` bloquea una fila mediante `amuniva.lock_household(uuid)` sin ampliar sus grants de escritura sobre `households`. El servicio conserva el último ADMIN y registra los cambios efectivos en `space_membership_events` y `audit_events` dentro de la transacción. Para ampliar el límite de hogares se elimina el índice en una migración futura que conserve la auditoría.

## Decisiones DB-04 (aprobadas por el titular 2026-12-08)

- `00002_ledger_accounts.sql` crea las seis tablas de cuentas, saldos y asientos. Las cuentas financieras usan UUIDv7. El ledger, los asientos y las partidas usan `BIGINT GENERATED ALWAYS AS IDENTITY`. Los asientos también tienen un `public_id` UUIDv7. En desarrollo y CI, el `Down` elimina las tablas, el trigger con su función y exactamente las monedas añadidas por DB-04. En producción se corrige con otra migración hacia adelante y se ensaya la restauración en un entorno aislado.
- En la transacción de alta de usuario, espacio personal y membresía `OWNER`, la aplicación llama a `ProvisionSystemLedgerAccounts` para crear `OPENING_EQUITY` (clase `EQUITY`), `INCOME` y `EXPENSE` con la moneda del espacio. El índice único parcial `(space_id, system_key, counterparty_space_id) NULLS NOT DISTINCT` y `ON CONFLICT DO NOTHING` permiten reintentar el aprovisionamiento. La consulta solo opera sobre espacios personales.
- El catálogo añade GTQ (Quetzal), MXN (Mexican Peso) y HNL (Lempira), todas con dos unidades decimales. El producto continúa ofreciendo solo USD (ADR-018).
- Las FKs compuestas restringen las cuentas contables y los asientos a espacios personales. Las cuentas financieras comparten espacio, moneda y clase con su cuenta contable. Los detalles de tarjeta requieren una cuenta financiera `CREDIT_CARD`. Las partidas comparten espacio y moneda con la cuenta y el asiento. Todas las FKs usan `ON DELETE RESTRICT` y cuentan con índices de soporte. Las claves `HOUSEHOLD_RECEIVABLE` (ASSET) y `HOUSEHOLD_PAYABLE` (LIABILITY) requieren una contraparte de tipo `HOUSEHOLD` y su provisión queda para una fase posterior; el índice ya admite una de cada clave por hogar contraparte.
- Las cuentas de sistema no se pueden archivar (`CHECK (system_key IS NULL OR status = 'ACTIVE')`).
- `journal_entries.created_by_user_id` debe ser el titular del espacio personal (FK compuesta a `spaces(id, personal_owner_user_id)`). Cuando la acción de otra persona origine un asiento en un espacio ajeno (p. ej. una deuda perdonada, doc 04), el asiento se atribuye al titular y el actor queda registrado en la operación del hogar.
- AM001 protege todas las columnas de `journal_entries` y `journal_postings`, incluidos los importes. Cualquier columna que DB-05 añada debe sumarse a la lista del trigger.
- Un trigger `AFTER INSERT` crea el saldo cero de cada cuenta. Su función pertenece a `amuniva_owner`, usa `SECURITY DEFINER` con `search_path = pg_catalog, pg_temp` y revoca `EXECUTE` a `PUBLIC`. Los triggers estructurales reutilizan `AM001`.
- El runtime tiene `SELECT` en las seis tablas. Puede insertar cuentas contables, cuentas financieras y detalles de tarjeta, y actualizar únicamente las columnas de configuración concedidas. Asientos, partidas y saldos tienen acceso de solo lectura. `app_readonly` carece de grants sobre las seis tablas. Las lecturas sqlc filtran por espacio y la autorización del actor corresponde al servicio.
- Cada partida tiene un único lado positivo entre 1 y 10¹⁴ unidades menores. El límite de crédito admite `NULL` o un importe de 0 a 10¹⁴. Los totales acumulados se almacenan como `BIGINT` y su aritmética se valida en DB-05. La cabecera se crea sin columna de estado. DB-05 define la publicación, la validación del balance y la ruta de escritura.

## Decisiones DB-06 (aprobadas 2026-12-08)

- Las categorías son planas y pertenecen a un espacio personal mediante FK con discriminador. Cada nombre es único por espacio y tipo sin distinguir mayúsculas. Se pueden archivar y el movimiento histórico conserva la referencia. El alta del espacio crea las cuentas de sistema de DB-04 y provisiona 14 categorías según el idioma preferido del titular en la misma transacción.
- Cada movimiento visible enlaza un único asiento del mismo espacio, moneda, tipo y fecha. Las FKs de cuentas y categoría aíslan el espacio. Una reversión es otro movimiento, vinculado al original por FK e índice único parcial. Las fachadas construyen los asientos y son las únicas rutas de escritura para el runtime.
- El runtime lee movimientos, crea y mantiene categorías, reserva idempotencia y completa sus columnas de referencia. En el outbox solo puede insertar tipo, agregado y payload. El worker recibe exclusivamente permisos de ejecución sobre sus funciones acotadas por fila y lote. `app_readonly` carece de acceso a las cuatro tablas nuevas.
- El `Down` de DB-06 elimina las cuatro tablas y sus datos, conserva el libro mayor y restablece los permisos de DB-05. Usarlo solo en desarrollo y CI. En producción se corrige hacia adelante y se ensaya una restauración en un entorno aislado si hay que recuperar el vínculo entre movimientos y asientos.

## Endurecimiento posterior a DB-10 (00005)

La auditoría DB-10 no encontró hallazgos críticos ni altos. `00005_audit_hardening.sql` aplica en una sola migración aditiva el endurecimiento de los hallazgos H-03..H-06 (H-01 y H-02 son cambios de consultas sqlc, sin esquema):

- **H-03 nombres explícitos.** Renombra con `ALTER TABLE … RENAME CONSTRAINT` las constraints que `00004` dejó con nombre automático: los cuatro CHECK multi-columna de `financial_transactions`, las tres de `outbox_events` y la de `idempotency_records`, además de las cuatro FK truncadas a 63 bytes de `financial_transactions`. El `Down` restaura los nombres originales. No se edita `00004`.
- **H-04 `joined_at`.** Reemplaza el trigger AM001 de `space_memberships` para añadir `joined_at` a la lista inmutable; el runtime no tiene grant de `UPDATE` sobre esa columna.
- **H-05 AM001 en identidad/MFA.** Añade AM001 a `user_credentials` (`user_id`, `created_at`), `mfa_totp_factors` (`id`, `user_id`, `secret_ciphertext`, `key_id`, `created_at`) y `mfa_recovery_codes` (`id`, `user_id`, `code_hash`, `created_at`). Quedan mutables exactamente las columnas concedidas al runtime en `00001`: rotar `password_hash`, confirmar/deshabilitar un factor TOTP y marcar `used_at`. AM003 de `mfa_recovery_codes` se conserva y sigue disparándose después de AM001 por orden alfabético del nombre del trigger.
  **Rotación de la clave de cifrado TOTP:** como `secret_ciphertext` y `key_id` son inmutables, la rotación no es un `UPDATE`. En una sola transacción se deshabilita el factor activo (`disabled_at`) y se inserta una copia del mismo secreto recifrada con la clave nueva, conservando `confirmed_at` y `last_used_step`. El índice único parcial de factores activos obliga a deshabilitar primero. La clave anterior se conserva mientras existan factores históricos cifrados con ella.
- **H-06 retención.** Índices btree para las purgas por lotes del worker: `auth_events(occurred_at)`, `user_sessions(idle_expires_at)` y `user_tokens(expires_at)`. Como `idle_expires_at <= absolute_expires_at` por CHECK, el índice de inactividad cubre también las sesiones vencidas por tiempo absoluto.

**Consultas.** `GetFinancialTransactionByPublicID` proyecta columnas explícitas sin el `id` BIGINT interno. `ListFinancialTransactionsBySpace` pagina por cursor opaco construido con `public_id`, que resuelve internamente `(effective_date, id)` dentro del mismo espacio y aplica `LIMIT`; el cursor nunca expone un BIGINT y el plan usa `financial_transactions_history_idx` sin ordenar.

## Migraciones incrementales propuestas

- `00001_core_identity_spaces`: monedas, usuarios, credenciales, sesiones, tokens, MFA, eventos de auth, espacios, membresías y sus eventos, invitaciones, roles y grants base.
- `00002_ledger_accounts`: cuentas contables y financieras, detalles de tarjeta, saldos, asientos y partidas.
- `00003_post_journal_entry` añade las funciones de contabilización y reversión, los triggers de protección y la marca local de transacción para el asiento abierto.
- `00004_financial_transactions` añade categorías, movimientos, idempotencia y outbox.
- `00005_audit_hardening` renombra constraints automáticas, completa AM001 (membresías, credenciales y MFA) y añade índices de retención (auditoría DB-10).
- `shared_finances`: gastos, pagos, asignaciones y liquidaciones.
- `planning`: presupuestos, ocurrencias y metas.
- `00039_personal_budget_space_kind.sql` exige `space_kind = PERSONAL` en `budgets`; su Down retira solo ese CHECK y conserva filas, FK y permisos.
- `00067_household_budgets.sql` mantiene el aislamiento de 00039. Añade presupuestos versionados por hogar y mes, categorías del hogar, asignaciones y clasificación de gastos compartidos con claves compuestas por espacio. La clasificación pertenece al gasto y sobrevive al borrado del plan (ADR-064).
- `00070_data_export.sql` amplía las acciones de auditoría con `DATA_EXPORTED` y añade funciones de lectura para la exportación personal y su aviso de seguridad. No crea tablas ni almacena el archivo (ADR-068).
- `commercial_platform`: planes, suscripciones, administración.
- `operations`: auditoría y extensiones operativas.

En `backend/db/migrations` escribir el esquema completo como migraciones SQL de goose (tablas, constraints, triggers, grants); el SQL es la fuente de verdad del esquema. En `backend/db/queries` escribir las consultas que `sqlc` convierte en código Go tipado sobre `pgx`. Preferir migraciones aditivas; migraciones destructivas siempre con plan de respaldo y validación.

**Alcance en Fase 6.2:** migraciones `00001` a `00005`. Las migraciones posteriores se diseñan dentro de sus épicas (ver `09-plan-fase-6-2.md`).

## AMU-010: registro y control de intentos

`00006_registration_login.sql` crea `auth_login_throttles` bajo `amuniva_owner`. Su PK sobre `user_id` también cubre la FK a `users`. La fila conserva fallos del lote actual, nivel de bloqueo y vencimiento. Los intentos toman un bloqueo de la fila del usuario antes de leer el contador, incluso si aún no existe una fila de control. El runtime lee y escribe las columnas necesarias mediante grants explícitos. Los roles de lectura y worker carecen de acceso.

El registro agrega `REGISTRATION_SUCCEEDED` en la misma transacción que el usuario, su credencial, el espacio personal y la membresía `OWNER`. El login confirma en conjunto la sesión, el evento y la actualización del control de intentos cuando corresponda.

El `Down` se usa en desarrollo y CI. Descarta los contadores y bloqueos temporales y restablece el CHECK de tipos anterior como `NOT VALID`, conservando los eventos históricos de registro sin modificar el historial append-only. Las nuevas filas vuelven a estar sujetas a la lista anterior. Reaplicar `Up` reconstruye el control vacío y valida todos los eventos con la lista ampliada. En entornos compartidos, usar una migración hacia adelante.

### AMU-013 · Preferencias de perfil

`00007_profile_preferences.sql` agrega `users.display_name`. El alta deja la columna en `NULL`. `app_runtime` recibe UPDATE sobre esa columna. El Down elimina los nombres guardados, por lo que se limita a entornos sin datos reales o a una reversión con exportación previa. En producción, la corrección se aplica con una migración hacia adelante.

`00025_user_profile.sql` agrega las preferencias y avatares genéricos con CHECK de lista cerrada. `app_runtime` usa grants de columna en `users`; el registro recibe los valores por defecto de las cuatro columnas nuevas y el perfil tiene permiso explícito de lectura y actualización. El Down bloquea `users` y `audit_events` y aborta de forma atómica si hay preferencias nuevas fuera de sus defaults o eventos `PROFILE_CHANGED`. El Down se reserva para desarrollo y CI. En un entorno desplegado se conserva el historial y se corrige hacia adelante.

### Mantenimiento del worker (AMU-106)

`00008_worker_maintenance.sql` añade dos funciones `SECURITY DEFINER` de
`amuniva_owner`, con `search_path` fijo y ejecución concedida a `app_worker`.
`outbox_stats()` devuelve tres agregados de la cola. Un índice parcial cubre
los eventos sin procesar. `purge_expired_sessions(integer)` borra por llamada
hasta 10 000 sesiones revocadas o vencidas hace más de siete
días y devuelve el total eliminado. La restricción `idle_expires_at <= absolute_expires_at`
permite usar el índice de vencimiento por inactividad para cubrir ambos plazos.
Un índice parcial sobre `revoked_at` cubre la rama de revocación. El
`Down` retira las dos funciones y ambos índices nuevos. Las filas ya purgadas solo se pueden
recuperar desde un respaldo.

### Auditoría de cambios sensibles (AMU-017)

`00009_audit_events.sql` crea `amuniva.audit_events`, append-only, con
`occurred_at` (`statement_timestamp()` por defecto), `actor_user_id` opcional
(`NULL` reservado a un actor de sistema), `action`, `resource_type`,
`resource_id`, `space_id` opcional y `request_id` opcional. No tiene columna de
metadatos ni de valores anteriores/nuevos. Los `CHECK` limitan `action` a
`PROFILE_DISPLAY_NAME_CHANGED`, `PROFILE_LOCALE_CHANGED` y
`PROFILE_TIME_ZONE_CHANGED`, `resource_type` a `USER`, y `request_id` a la misma
forma que valida el middleware HTTP (`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`).
`app_runtime` recibe solo `SELECT` e `INSERT` por columna (sin `id` ni
`occurred_at`, que fija el servidor); `app_readonly` y `app_worker` carecen de
acceso. El trigger `audit_events_prevent_mutation` reutiliza
`prevent_event_mutation` (`AM002`) y bloquea `UPDATE`/`DELETE` incluso para el
dueño. Los índices cubren la consulta por actor, por recurso y una futura purga
por antigüedad. El `Down` elimina la tabla y con ella todo el historial: es una
operación de desarrollo y CI, no una corrección de producción.

El paquete Go `internal/audit` expone acciones y tipos de recurso tipados; su
escritor privado usa sqlc y recibe la transacción del llamador, de modo que el
evento confirma o revierte junto con el cambio. El request ID viaja en el
contexto (`internal/infra/requestid`), nunca en un payload de auditoría. El
perfil (`PATCH /api/v1/me/profile`) registra un evento por campo cuyo valor
cambió realmente, comparando el valor anterior bajo bloqueo con el devuelto por
el `UPDATE`; un `PATCH` sin cambios reales no escribe eventos.


### Tokens de verificación y recuperación (AMU-011)

`00010_identity_email_tokens.sql` concede a `app_worker` ejecución de
`issue_user_token` y `purge_expired_user_tokens`. Ambas funciones son
`SECURITY DEFINER` con `search_path = pg_catalog, pg_temp`. El worker carece de
acceso directo a tablas. `PUBLIC`, `app_readonly` y `app_runtime` carecen de
ejecución. El permiso existente de `app_runtime` permite marcar
`users.email_verified_at` y consumir tokens de forma atómica.

El índice único parcial de `delivery_event_id` vincula la emisión con el evento
reclamado. `delivery_locale` fija el idioma del primer envío y
`delivery_email_hash` vincula el token con el correo de esa emisión. Los tokens
previos conservan valores nulos para esos metadatos. El bloqueo de la cuenta
serializa la emisión y el índice `(user_id, purpose, created_at)` cubre el
conteo acotado de tres emisiones recientes por propósito. La purga usa el
índice existente de vencimiento y el nuevo índice parcial de consumo. El lote
está acotado a 10 000 filas y conserva siete días desde el vencimiento o consumo.

Para revertir, detén los binarios que usan las funciones y aplica goose Down
de 00010. Se retiran las funciones y los índices nuevos. Se conservan los
tokens y sus metadatos para mantener la asociación con los eventos al
reaplicar la migración. La reversión no recupera tokens purgados.

`00020_email_verification_resend.sql` añade a `app_runtime`
solo `SELECT` sobre `(event_type, aggregate_type, aggregate_public_id,
created_at)` de `outbox_events` para aplicar el enfriamiento por cuenta antes
de encolar. El índice parcial `(aggregate_public_id, created_at)` donde
`event_type = 'identity.email_verification.requested'` acota esa consulta y no
expone `payload`. La misma migración reemplaza `issue_user_token` para marcar
como consumidos los tokens anteriores no usados del mismo propósito al emitir
uno nuevo y amplía el catálogo de `auth_events` con
`EMAIL_VERIFICATION_REQUESTED`. El `Down` restaura la función anterior, retira
el índice y los permisos y deja la constraint de `auth_events` como `NOT VALID`
para conservar los eventos ya registrados; los tokens ya invalidados siguen
consumidos porque `consumed_at` es definitivo (AM003).
La emisión omite eventos de más de siete días para impedir que un reintento
recree un token cuya fila ya se purgó.

## Migración 00011 — Provisión histórica de cuentas de sistema (AMU-019)

`00011_backfill_system_ledger_accounts.sql` inserta las cuentas faltantes de patrimonio de apertura, ingresos y gastos para cada espacio PERSONAL, con su moneda. Emplea el mismo catálogo y el mismo índice único que `ProvisionSystemLedgerAccounts`. El trigger de 00002 inicializa en cero únicamente los saldos de las cuentas nuevas.

El `Down` conserva cuentas y saldos porque pueden tener partidas o referencias. Reaplicar `Up` conserva los IDs y saldos existentes. En producción se corrige mediante una migración hacia adelante.

Durante el despliegue, detener y drenar el registro de la versión anterior antes de aplicar 00011. Reanudarlo con la versión que provisiona las cuentas en la transacción de alta. Así se cubren también los espacios creados justo antes del corte.

## Migración 00012 — Alta de cuentas financieras y apertura (AMU-020 y AMU-021)

`00012_financial_account_opening.sql` amplía los CHECK de `audit_events` con la acción `FINANCIAL_ACCOUNT_CREATED` y el recurso `FINANCIAL_ACCOUNT`. El evento conserva actor, espacio, recurso e ID de solicitud. La función `post_financial_account_opening` resuelve las dos cuentas y llama a la vía interna de contabilización. Solo `app_runtime` recibe permiso adicional para ejecutar esta función específica.

El `Down` retira la función y restaura los CHECK previos. Si hay eventos de alta de cuenta, los CHECK anteriores rechazan el rollback en una sola transacción. En ese caso se conserva la auditoría y se corrige con una migración hacia adelante.

## Migración 00013 — Saldo de efectivo (AMU-112)

`00013_cash_balance_policy.sql` reemplaza la función interna de contabilización y comprueba el saldo final de las cuentas CASH con la fila de saldo bloqueada. Conserva la firma, los permisos y el `search_path`. La migración deja intactos los saldos históricos. Si existe un CASH negativo anterior al despliegue, su próximo asiento debe llevar el saldo a cero o más. El `Down` restaura la política anterior sin modificar movimientos, asientos ni saldos. Usarlo solo en desarrollo y CI. En producción, corregir con una migración hacia adelante.

## Migración 00014 — Catálogo inicial de categorías (AMU-108)

`00014_backfill_default_categories.sql` usa una copia histórica del catálogo Go para completar los espacios PERSONALES sin categorías, según `users.preferred_locale`. Conserva los espacios con categorías, incluso si están archivadas. El `Down` conserva las categorías porque pueden haber cambiado o tener movimientos asociados. Reaplicar `Up` conserva los IDs existentes.

Detener y drenar el registro de la versión anterior antes de aplicar 00014. Reanudarlo con la versión que provisiona categorías al registrar.

## Migración 00015 — Auditoría de ingresos, gastos y reversiones (AMU-026)

`00015_transaction_audit.sql` amplía los CHECK de `audit_events` con las acciones
`FINANCIAL_TRANSACTION_RECORDED` y `FINANCIAL_TRANSACTION_REVERSED`, y el tipo
`FINANCIAL_TRANSACTION`. Se conservan los permisos y las fachadas de contabilización.
El `Down` restaura los CHECK previos y falla atómicamente si ya existen eventos nuevos.
Para una base con esos eventos, aplicar una migración correctiva hacia adelante.

## Migración 00021 — Corrección del saldo inicial (AMUNI-135)

`00021_opening_balance_correction.sql` añade la acción `FINANCIAL_ACCOUNT_OPENING_BALANCE_CORRECTED` a `audit_events` y dos columnas `bigint` para el importe anterior y el nuevo en unidades menores. El CHECK exige ambos importes distintos y dentro del rango para esa acción y exige `NULL` en las dos columnas para el resto. La fachada `correct_financial_account_opening` es `SECURITY DEFINER`, fija `search_path` y concede `EXECUTE` a `app_runtime`. El runtime escribe los importes auditados únicamente a través de la fachada.

En desarrollo y CI, el Down restaura el catálogo y elimina la función y las columnas. Si existen correcciones, el CHECK anterior falla y revierte el Down completo. En un entorno con correcciones se aplica una migración hacia adelante para preservar las partidas y su auditoría.

## Migración 00022 — Días de tarjeta de 1 a 31

`00022_credit_card_days.sql` amplía los CHECK `credit_card_details_statement_day_check` y `credit_card_details_due_day_check` de 1–28 a 1–31. No cambia grants ni funciones. Si un mes no tiene el día configurado, las fechas calculadas usan el último día del mes y conservan el número original.

`00026_credit_card_color.sql` añade el color como metadato con un valor por defecto constante, sin un backfill manual. El Down solo se usa en desarrollo o CI y bloquea la tabla antes de verificar que todas las tarjetas sean verdes. En entornos desplegados se corrige con una migración posterior.

El `Down` restaura 1–28 solo si no hay filas con días 29, 30 o 31; si existen, aborta atómicamente con un mensaje explícito para conservar los datos. En un entorno con esos días se corrige con una migración hacia adelante.

## Migración 00023 — Obligaciones y vencimientos (AMU-037/038/039)

`obligations` y `obligation_occurrences` usan una llave interna BIGINT IDENTITY y un `public_id` UUIDv7. La obligación referencia al espacio PERSONAL y a su moneda mediante una FK compuesta. Una segunda FK compuesta valida la cuenta sugerida y otra restringe la categoría a gastos del mismo espacio. El vencimiento lleva espacio y moneda para que sendas FK compuestas impidan unir una obligación con un movimiento ajeno. Su importe esperado es un BIGINT positivo con tope de 10¹⁴ unidades menores. El importe abonado se deriva del movimiento vinculado. El marcador interno `materialized_through` identifica el último día ya evaluado, incluidas las fechas sin vencimiento.

`UNIQUE (obligation_id, due_date)` impide duplicar la proyección. `UNIQUE (financial_transaction_id)` permite como máximo un vencimiento por movimiento. El CHECK de estado exige vínculo y fecha de pago en un vencimiento `PAID`. Los índices `(space_id, public_id)` y `(space_id, due_date, public_id)` sirven al recorrido por cursor. El índice único por movimiento sirve también para reabrir el vencimiento durante la reversión.

La auditoría guarda acción, actor, espacio, recurso y solicitud. Las acciones de pago, vínculo y desvínculo incluyen también el UUID público del movimiento. La migración concede al rol runtime permisos por columna y DELETE para regenerar vencimientos pendientes. El Down bloquea las tablas, rechaza obligaciones existentes y restaura los CHECK previos de auditoría. Un evento de obligación también impide el Down en la misma transacción.

En PostgreSQL 19.0, `EXPLAIN (ANALYZE, BUFFERS)` sobre las consultas generadas con el rol runtime usó 960 obligaciones sintéticas en 8 espacios y 240 000 vencimientos. El listado de obligaciones por espacio recuperó 120 filas con un bitmap sobre `obligations_space_public_idx` y ordenó la página de 101 filas en 0,285 ms totales. El listado de pendientes con rango y cursor obtuvo las primeras 101 filas con un recorrido ordenado de `obligation_occurrences_space_due_idx` en 0,243 ms totales. La comprobación midió el SELECT en la base de pruebas, con datos insertados en una transacción revertida. La materialización perezosa se ejecuta antes del SELECT cuando corresponde.

Para el vínculo visible de movimientos (`obligationPayment`), `ListFinancialTransactionsBySpace` amplía la proyección con dos LEFT JOIN acotados por espacio: `obligation_occurrences` por `financial_transaction_id` y `obligations` por `(obligation_id, space_id)`. En PostgreSQL 19.0, `EXPLAIN (ANALYZE, BUFFERS)` con 15 100 movimientos sintéticos (100 de ellos vinculados) mostró que la primera página sin filtros mantiene el `Index Scan` sobre `financial_transactions_history_idx` (51 filas, 0,349 ms de ejecución, 212 buffers compartidos en caché) y resuelve cada vínculo con 51 búsquedas por `obligation_occurrences_financial_transaction_id_key` (53 buffers compartidos), sin consultas N+1 ni ordenación adicional. Los filtros `type`, `categoryId`, `accountId` y rango mantuvieron sus índices de historial. El índice único de vencimiento por movimiento ya existente en 00023 cubre el LEFT JOIN; no se requiere migración nueva. La consulta queda reflejada en `infrastructure/scripts/db-explain.sql` §1.

## Migración 00024 — Recordatorios de obligaciones (AMU-041)

`00024_reminders.sql` añade `users.reminders_enabled boolean NOT NULL DEFAULT true` y las columnas `obligation_occurrences.reminder_dismissed_at timestamptz` y `reminder_snoozed_until date`. El estado se guarda en el vencimiento porque cada vencimiento produce como máximo un recordatorio, comparte su ciclo de vida y su borrado al regenerar la proyección elimina cualquier estado asociado sin tablas adicionales.

El rol `app_runtime` recibe `UPDATE (reminders_enabled)` en `users` y `SELECT`/`UPDATE` únicamente de las dos columnas nuevas en `obligation_occurrences`, sin ampliar otros privilegios. La migración amplía el CHECK de acciones de `audit_events` con `PROFILE_REMINDERS_CHANGED`, `OCCURRENCE_REMINDER_DISMISSED` y `OCCURRENCE_REMINDER_SNOOZED`. El cálculo de recordatorios no añade índices: reutiliza `obligation_occurrences_space_due_idx` y el orden filtrado por espacio y fecha del vencimiento.

El `Down` bloquea `users` y `obligation_occurrences`, restaura los CHECK previos y falla atómicamente si hay vencimientos con estado de recordatorio, usuarios con `reminders_enabled` desactivado o eventos nuevos de auditoría; después revoca los grants y elimina las columnas. Solo es aplicable en desarrollo/CI sin ese estado. En un entorno con datos se conserva el esquema y se corrige hacia adelante.

## Migración 00027 — Ajuste de saldo (AMUNI-136)

La fachada provisiona `BALANCE_ADJUSTMENT` como cuenta interna `EQUITY` por espacio al contabilizar el primer ajuste. El índice parcial existente impide duplicados y el trigger inicializa su saldo. La migración admite `ADJUSTMENT` en movimientos visibles y añade la acción de auditoría `FINANCIAL_TRANSACTION_BALANCE_ADJUSTED`. Solo `app_runtime` recibe el nuevo permiso de ejecución entre los roles de aplicación. El Down aborta si existen ajustes, su contrapartida o sus eventos. En ese caso la corrección requiere otra migración hacia adelante.

## Migración 00030 — Compras a cuotas en tarjeta (AMUNI-143)

`00030_card_installment_plans.sql` crea `amuniva.card_installment_plans` con PK `transaction_id`, FK compuesta `(transaction_id, space_id) → financial_transactions(id, space_id)` y CHECK de rango para cuotas, importe, fecha civil y tasa. Un trigger de inserción exige que el movimiento sea `EXPENSE` con cuenta primaria `CREDIT_CARD` del mismo espacio; los triggers de inmutabilidad reutilizan `prevent_event_mutation` para update, delete y truncate. La fachada `SECURITY DEFINER` `amuniva.create_card_installment_plan` valida titularidad y compra, inserta el plan y tiene `EXECUTE` solo para `app_runtime`, que conserva únicamente `SELECT` sobre la tabla. No modifica CHECK compartidos ni acciones de auditoría. El Down bloquea la tabla y aborta atómicamente si existe algún plan; en entornos con datos se corrige hacia adelante.

## Migración 00033 — Materialización programada de vencimientos (AMUNI-146)

Las dos funciones de ADR-045 son `SECURITY DEFINER` con `search_path` fijo y `EXECUTE` para `app_worker`. La selección devuelve identificadores de espacio y datos del calendario. La escritura solo opera sobre una obligación activa del espacio indicado y copia su moneda e importe esperado. Los grants de tablas se conservan. El Down elimina las funciones y conserva los vencimientos y sus marcadores.

## Migración 00034 — Límite de recuperación por cuenta (AMUNI-147)

El 2026-12-19 se añade un índice parcial del outbox por cuenta y fecha para consultar las solicitudes de recuperación de la última hora. La consulta reutiliza los permisos de lectura por columna de la migración 00020. El Down elimina únicamente el índice y conserva los eventos.

## Migración 00035 — Metas financieras y progreso declarado (AMU-042/043)

- `amuniva.goals` usa identidad BIGINT y UUIDv7 público. Una FK compuesta restringe espacio, tipo PERSONAL y moneda USD. Conserva nombre, objetivo en unidades menores, fecha y nota opcionales, estado y marcas de tiempo.
- `amuniva.goal_contributions` usa identidad BIGINT y UUIDv7 público. Una FK compuesta vincula meta y espacio. Guarda aportes y retiros positivos con fecha civil y nota opcional. Un índice por meta, espacio, fecha y UUID permite paginar el historial. `app_runtime` solo puede actualizar las columnas de anulación. Un trigger permite una única anulación. El progreso y el estado logrado se derivan al leer.
- El Down exige tablas vacías y restaura las restricciones previas de auditoría. Si quedan eventos de metas, PostgreSQL rechaza el Down en la misma transacción. En un despliegue se revierte el código conservando el esquema. Los cambios de esquema posteriores se hacen hacia adelante. La recuperación de datos requiere un respaldo verificado en una instancia aislada.

La migración 00036 añade `goals.featured`. Un índice único parcial limita el destacado a uno por espacio y un CHECK lo restringe a metas activas. `app_runtime` puede leer y actualizar esa columna. Para revertir el despliegue, detén el tráfico a la API, ejecuta el Down de 00036 con goose y arranca la versión anterior. El Down elimina solo la selección destacada. Guarda un respaldo verificado si debes recuperar esa selección.

## Migración 00038 — Invitaciones de hogar (AMU-052/053)

`00038_household_invitations.sql` permite que `household_invitations.token_hash` sea nulo hasta que el worker emite la invitación, igual que los tokens de correo de identidad. El CHECK acepta nulo o exactamente 32 bytes; `app_runtime` conserva `SELECT` y el `UPDATE` por columnas y su `INSERT` queda limitado a `household_space_id`, `email`, `invited_by_user_id` y `expires_at`, sin `token_hash`. El trigger AM001 de la tabla deja de incluir `token_hash` y un trigger nuevo impide cambiarlo una vez emitido: solo el dueño puede pasar de nulo a valor, y únicamente a través de la función `SECURITY DEFINER` `amuniva.issue_household_invitation(uuid, uuid, bytea)`, con `EXECUTE` solo para `app_worker`. La función valida el evento reclamado, el estado `PENDING`, el vencimiento y la reutilización del mismo hash en reintentos, y devuelve destinatario, idioma, vencimiento, nombre de hogar e invitador sin exponerlos a la API.

La migración añade índices para el enfriamiento y el listado por correo y amplía los CHECK de `audit_events` con las acciones `HOUSEHOLD_INVITATION_*` y el tipo `HOUSEHOLD_INVITATION`. El `Down` restaura el trigger y CHECK anteriores y elimina la función, los índices y los catálogos nuevos; falla atómicamente si hay invitaciones sin hash emitido o eventos nuevos de auditoría. Solo se usa en desarrollo/CI; en un despliegue con datos se conserva el esquema y se corrige hacia adelante.

## Migración 00071 — Ciclo de vida del titular (ADR-067)

`users` distingue fecha de ejecución y purga consumada con marcas mutuamente excluyentes, solo en CLOSED y sin preferencias opcionales. El índice parcial ordena por la fecha efectiva más tardía entre vencimiento y próximo intento. Solo una cuenta pendiente puede tener `purge_attempts` positivo y `purge_next_attempt_at` posterior al vencimiento. La purga completada limpia ambos campos. `account_deletion_events` separa el actor operativo de las identidades financieras. `retention_scope` carece de grants de aplicación. Solo existe una autorización durante la transacción privilegiada y desaparece tanto al confirmar como al abortar.

Se mantienen las FK del libro y de los eventos. La referencia de origen de un reembolso usa una exclusión comprobada entre asiento y FK compuesta (deudor, instante de purga) a users, esta última solo para CONFIRMED o CANCELLED. Solo se borran las filas de `shared_expense_postings` de ese espacio personal. Los regalos conservan el hecho sin la pareja de referencias a asiento y categoría. El índice de audit_events por espacio cubre su borrado. Down se niega con historial o marcas de cierre. Solo un entorno vacío permite retroceder, en entornos con datos aplicar otra migración hacia delante.

## Migración 00076 — Planes por espacio

`plan_grants` registra cada concesión manual con UUIDv7, versión y fechas. La FK al espacio aplica la purga personal en cascada. Las FK de autoría apuntan a usuarios seudónimos. El runtime tiene permisos por columna para alta y cierre de la concesión y carece de DELETE. El índice parcial y el trigger protegen la única reserva vigente. La vista `space_plans` resuelve el plan incluso si no hubo regalos. El motivo se conserva 365 días en `console_events`, también para concesiones indefinidas. Si hay vencimiento se valida el intervalo de hasta diez años en UTC. Véanse ADR-071 y la reversión del documento 07.

## Migración 00077 — Invitaciones para la beta privada (ADR-073)

`beta_invitations` guarda una fila por envío con UUIDv7, correo normalizado, idioma es/en, fechas de creación y vencimiento separadas por 168 horas, huella única de 32 bytes tras la emisión y marcas terminales de cancelación o aceptación. La aceptación exige la FK del titular. Una aceptación directa exige además la huella del enlace. Solo una aceptación por otra vía puede tener `accepted_indirectly=true` y quedar sin huella cuando el registro se adelantó a la entrega. El índice único parcial reserva una fila abierta por correo hasta cancelación, aceptación o purga. La consulta calcula el vencimiento con el reloj de PostgreSQL. La siguiente emisión puede sustituir una fila vencida. Los índices por fecha, destinatario y titular acotan las consultas de retención, cuota y portabilidad.

`household_invitations.registered_at` solo se puede fijar una vez y no cambia la respuesta al hogar. El runtime carece de escritura de hashes y de borrado de invitaciones de beta. Solo el worker puede invocar `issue_beta_invitation` y `purge_beta_invitations`. El trigger de cierre y purga elimina los datos vinculados incluso si cambió el correo. Una dirección reasignada no permite borrar una aceptación ajena. El catálogo de auditoría añade cuatro acciones y `console_health()` incorpora el correo nuevo.

## 00078 — Metas comunes (ADR-074)

`goals` distingue PERSONAL sin creador adicional y HOUSEHOLD con creador vinculado a la membresía, sin nota ni destacado. La FK tipada mantiene `goal_contributions` exclusivamente personal. `household_goal_lots` enlaza meta, membresía y origen mediante claves compuestas que exigen cuenta del espacio personal del aportante. El CHECK acota retiro, compromiso y gasto al aporte original. `household_goal_uses` une porciones de lotes y asignaciones del mismo hogar y usuario. Los disparadores sincronizan estados al responder, perdonar, revertir, salir o cerrar. El índice por meta, fecha e identificador público permite paginar sin desplazamiento. `reversed_through_lot` registra el último lote del mismo integrante y meta al revertir un uso. La vista de invocador `goal_earmarks` suma ambas fuentes en cada cuenta personal. La purga permite SET NULL de cuenta y espacio privado únicamente en lotes liberados.

Aplicar con goose. Down se limita a desarrollo sin metas de hogar y bloquea la tabla antes de comprobarlo. Restaura la vista y las claves anteriores. Si ya hay historia, conservar 00078, revertir código y corregir hacia delante. No ejecutar una versión que ignore compromisos vigentes para escrituras compartidas.

## Eventos y proyectos personales (00079, ADR-059)

`event_budgets` usa UUIDv7 de recurso y versión. La FK compuesta de espacio, tipo y moneda y el CHECK PERSONAL impiden presupuestos de hogar. El índice por espacio, estado, inicio e identificador ordena el listado y acota el recuento. El gasto y el disponible se derivan al leer.

`event_budget_movements` usa el BIGINT interno del movimiento como PK. Ambas FK incluyen el espacio. El índice inverso por evento y espacio cubre el detalle y la eliminación. Las cascadas operan hacia los vínculos. Durante la purga 00071, eliminar los movimientos retira sus vínculos y eliminar el espacio retira los eventos. El orden no exige cambiar ninguna fachada contable.

`app_runtime` solo inserta los datos del plan y actualiza nombre, fechas, objetivo, estado y versión. En los vínculos solo puede cambiar el evento. Los SELECT se restringen a las columnas de lectura y el DELETE a las dos tablas nuevas. No se añaden permisos para lectura operativa, worker ni PUBLIC.

## Eventos y proyectos del hogar (00080, ADR-059)

`household_event_budgets` referencia al hogar y al espacio HOUSEHOLD con su moneda. Mantiene UUIDv7 de recurso y versión e índice por espacio, estado, inicio e ID. Las restricciones PERSONAL de 00079 siguen vigentes. La PK de `household_event_expenses` es el ID interno del gasto compartido. Dos FK compuestas con el espacio impiden cruzar hogares. El índice inverso empieza por evento y espacio. Las cascadas eliminan los vínculos al desaparecer su gasto o evento. Ninguna tabla referencia cuentas, asientos ni usuarios.

El gasto se calcula al leer con SUM de pagos bigint en numeric y conversión comprobada a bigint. Una devolución resta y puede dejar consumo negativo. Los permisos por columna de runtime siguen 00079. El trigger de archivo del hogar se ejecuta con los permisos del invocador y no concede ejecución pública. La reversión segura se describe en ADR-059.

## Órdenes y períodos de Plus (00081, ADR-078)

| Relación | Identidad y dependencia |
|---|---|
| `plus_orders` | UUIDv7, comprador, plazo, precio USD en centavos, modo, vigencia, estado y seguimiento del enlace. Índice único parcial de pendiente por comprador y enlace único por proveedor. |
| `plus_payments` | UUIDv7 interno, transacción externa única por proveedor, orden, importe observado, modo y fecha de confirmación. O bien contiene intervalo original o bien motivo de revisión. Índice único parcial de un período por orden. |
| `plus_verifications` | UUIDv7 interno del evento asociado a un identificador externo único por proveedor. No contiene el cuerpo del webhook. |
| `plus_review_counts` | Conteos por motivo sin identificadores, accesibles al lector y a la API. |
| `plus_refunds` | Una devolución total por UUID interno de pago, fecha y motivo. Reservada a la operación futura. |
| `plus_periods` | Vista de intervalos concedidos con comprador y sin devolución. |
| `space_plans` | Un plan efectivo por espacio. La rama pagada usa existencia de cobertura, sin multiplicar filas por integrantes o renovaciones. |

La orden fija las condiciones ofrecidas. El pago conserva lo efectivamente observado, incluso ante una discrepancia. El estado de revisión no concede tiempo. `plus_confirm` inserta el hecho y sus eventos de forma atómica. `plus_erase` elimina la relación con el usuario al purgarlo. Las claves de negocio comerciales no son asientos ni partidas de un espacio. El Down rechaza la pérdida de cualquier orden o evento Plus.
