# Libro mayor y reglas de integridad monetaria

## Hechos vs vistas

- `journal_entries` + `journal_postings` = única fuente de verdad de balances contables registrados.
- `financial_transactions` = presentación/intención de usuario asociada a un asiento.
- `balance_snapshots`/reportes = **derivados**, reconstruibles, nunca fuente secundaria independiente.
- `shared_expenses` = obligación colectiva; no es asiento bancario duplicado del pagador.
- `shared_expense_payments` = financiación efectiva; `shared_expense_allocations` = responsabilidad; `settlements`/`settlement_payments` = reembolso acordado/confirmado.

## Unidad monetaria

`BIGINT` en unidades menores, escala por `currencies.minor_units`, no floats; `int64` en Go con sumas y multiplicaciones que detectan desbordamiento (ADR-020), y string decimal en JSON (`{"minor":"4550","currency":"USD"}`). Los repartos y redondeos viven en `internal/financialrules`, sin I/O, con tests de propiedades. Todas las operaciones contables equilibradas **por moneda**. MVP no FX automático; saldo y moneda de cuenta compatibles con espacio.

## Partidas canónicas (USD)

La categoría (Alimentación, Transporte…) es un atributo de `financial_transactions`. Cada espacio personal tiene tres cuentas de sistema: `OPENING_EQUITY` (clase `EQUITY`), `INCOME` y `EXPENSE`. La enmienda del ADR-023 del 2026-12-08 añadió `OPENING_EQUITY` a las dos cuentas aprobadas el 2026-12-03. Los reportes por categoría unen postings con movimientos.

| Operación | Débito | Crédito | Nuevo gasto de consumo |
|---|---|---|---|
| Ingreso $1500 | Banco 150000 | Ingresos 150000 | No |
| Egreso $80 (cat. Alimentación) | Gastos 8000 | Banco 8000 | Sí, $80 |
| Transferencia $200 | Efectivo 20000 | Banco 20000 | No |
| Compra TC $150 (cat. Alimentación) | Gastos 15000 | Pasivo TC 15000 | Sí, $150 |
| Pago TC $150 | Pasivo TC 15000 | Banco 15000 | No |
| Apertura activo $300 | Activo 30000 | Patrimonio apertura 30000 | No |
| Reversión | Contraasiento exacto | Contraasiento exacto | Revierte efecto original |

## Invariantes obligatorias

1. Cada `journal_entry` POSTED tiene al menos dos postings, todos con una sola dirección monetaria (`debit>0 XOR credit>0`).
2. `SUM(debit_minor)=SUM(credit_minor)` por moneda; ninguna fila de la operación apunta a espacio/moneda distintos.
3. Entrada y partidas POSTED son inmutables; corregir = reversión + reemplazo, con referencias únicas y auditoría.
4. La operación financiera, su llave de idempotencia y evento outbox se confirman **en una misma transacción DB**.
5. Retrying por misma clave+payload canónico devuelve resultado original; misma clave+otro payload => conflicto. Concurrencia no puede crear dos asientos.
6. Para saldos que prohíban negativos, validar bajo bloqueo adecuado de cuenta/serialización; política explícita por tipo, no global.
7. Un gasto compartido confirmado: `SUM(allocations)=total_minor=SUM(payments)`; redondeo exacto determinista.
8. Un asiento privado nunca se duplica en el ledger del hogar para representar un gasto. El hogar ve solo datos compartidos autorizados.
9. Pago de TC, transferencia y reembolso no crean nuevos gastos de consumo.
10. Los pagos de reembolso no pueden exceder importe pendiente ni alterar cuentas ajenas sin autorización/confirmación.
11. Al dejar un hogar, se revocan accesos; no se borran operaciones históricas por defecto.
12. La lectura del saldo inmediatamente después de un commit refleja ese commit, sin esperar a proyección asíncrona.

## Flujo de contabilización recomendado

```mermaid
flowchart TD
  A[Comando validado] --> B[Autorización recurso + espacio]
  B --> C[BEGIN / reservar idempotencia]
  C --> D[Bloquear recursos donde aplique]
  D --> E[Crear entry + postings]
  E --> F[Validaciones DB y balance]
  F --> G[Outbox + respuesta persistida]
  G --> H[COMMIT]
  H --> I[Respuesta HTTP / consulta balance]
```

### Garantía SQL: ruta única de contabilización (ADR-024)

El trigger diferido del SQL histórico (`assert_journal_balanced` por cada fila) no basta: dos transacciones que insertan partidas en el mismo asiento no ven las filas de la otra, y nada impide añadir partidas a un asiento ya confirmado. Diseño recomendado, a validar en DB-05:

1. **Una sola función de escritura**, `amuniva.post_journal_entry(...)`, `SECURITY DEFINER`, dueña `amuniva_owner`, `SET search_path = amuniva, pg_temp`, `EXECUTE` revocado a `PUBLIC` y concedido solo a `app_runtime`. Recibe la cabecera y **todas** las partidas en una llamada (arrays tipados) e inserta todo en un solo paso.
2. **Validación inmediata dentro de la función:** al menos dos partidas, una dirección por partida, `SUM(debit) = SUM(credit)`, mismo espacio y moneda, cuentas activas y del espacio indicado. Error con `ERRCODE` propio que Go mapea a `UNBALANCED_JOURNAL`, `CURRENCY_MISMATCH`, etc.
3. **Sin escritura directa:** `app_runtime` solo tiene `SELECT` sobre `journal_entries`, `journal_postings` y `ledger_account_balances`. Como la función inserta las partidas del asiento que acaba de crear, las escrituras tardías son imposibles por privilegios (FIN-019 lo prueba conectándose como `app_runtime`).
4. **Defensa en profundidad:** se conserva un constraint trigger diferido de balance (una comprobación por asiento, no por fila) y los triggers de inmutabilidad ante `UPDATE/DELETE`, por si un rol con más privilegios escribe a mano.
5. **Saldos materializados síncronos:** la misma función actualiza `ledger_account_balances` dentro de la transacción. Antes de escribir, bloquea las filas de saldo con `SELECT … FOR UPDATE` **en orden ascendente de `ledger_account_id`** (orden fijo para evitar deadlocks). Ese bloqueo es también el punto donde se aplica la política de saldos negativos (ADR-016, AMU-112) sin carreras.
6. **Lectura inmediata:** el saldo se lee de `ledger_account_balances` tras el commit (invariante 12), en O(1). Una prueba y una verificación periódica del worker comparan contra `SUM` de postings (FIN-015); una discrepancia es un incidente, no se corrige en silencio.
7. **Topes:** cada importe entre 1 y 10¹⁴ unidades menores (doc 03, defecto 18); las sumas en la función usan `numeric` y las de Go detectan desbordamiento.

La reversión usa la misma función, construyendo las partidas invertidas en el servidor a partir del asiento original (nunca desde el cliente).

### Idempotencia en la misma transacción

- La fila de `idempotency_records` se inserta **dentro de la transacción de la operación**, antes del asiento: `INSERT … ON CONFLICT (actor_user_id, operation, idempotency_key) DO NOTHING RETURNING id`.
- Si dos solicitudes llegan a la vez, la segunda espera el lock del índice único; cuando la primera confirma, no inserta nada y lee el registro existente: mismo `request_hash` devuelve el resultado original (FIN-008); hash distinto devuelve 409 (FIN-009). Si la primera falla y hace rollback, no queda registro y el cliente puede reintentar.
- Por eso no hacen falta estados `IN_PROGRESS`/`FAILED` ni limpieza de registros colgados.
- Se guarda la referencia al recurso creado (`public_id`, código HTTP), no el cuerpo completo de la respuesta: en el replay se vuelve a leer el recurso con la autorización vigente. Así la tabla no acumula datos financieros.
- `request_hash` = SHA-256 del payload canónico (campos ordenados, importes como string). Retención: `expires_at` de 7 días y purga diaria por lotes desde el worker.

### Outbox

- El evento se inserta en la misma transacción que el cambio (invariante 4). El payload lleva solo IDs y tipo de evento; el consumidor lee el estado actual con su propia autorización. Nunca importes, descripciones ni emails en el payload.
- El worker reclama lotes con `SELECT … WHERE processed_at IS NULL AND available_at <= now() ORDER BY id LIMIT n FOR UPDATE SKIP LOCKED`, lo que permite más de un worker sin duplicar trabajo.
- Reintentos con backoff exponencial (`available_at`), `attempts` y `last_error` saneado; tras N intentos el evento queda marcado para revisión y genera alerta.
- Entrega al menos una vez: cada consumidor deduplica por `event_id`.
- Purga de eventos procesados tras 30 días, por lotes, para evitar crecimiento y bloat. `LISTEN/NOTIFY` es opcional para bajar la latencia; el sondeo sigue siendo la garantía.

### Reversiones

- Solo una reversión completa por entrada (índice único parcial).
- Validar que reversión pertenezca a mismo espacio/moneda y se construya intercambiando débitos/créditos del original.
- No permitir reversión de reversión sin especificación explícita.
- Corregir un gasto compartido con liquidaciones dependientes requiere flujo de ajuste y confirmaciones, nunca `UPDATE` silencioso.

### Política contable de gastos compartidos

Ejemplo $120 financiados por Ana: Ana paga 120, se asignan Ana 72 y Luis 48. Posición: `paid - allocated`; Ana +48, Luis -48. No derivar deuda exigible automáticamente cuando `settlement_policy = NO_REIMBURSEMENT`. Evitar mostrar el `source_account_id` de Ana en la API del hogar.

### ADR-021 (aprobado 2026-12-02): parte propia + cuenta por cobrar/pagar

Cada persona registra en su espacio personal solo su consumo real; lo que se adelanta por otros es una cuenta por cobrar y lo que se debe es una cuenta por pagar.

| Momento | Espacio personal de Ana (pagó 120, le tocan 72) | Espacio personal de Luis (le tocan 48) |
|---|---|---|
| Ana confirma el gasto pagado | Gasto 72 + Por cobrar (hogar) 48 / Banco 120 | — |
| Luis acepta su parte | — | Gasto 48 / Por pagar (hogar) 48 |
| Luis reembolsa y Ana confirma | Banco 48 / Por cobrar (hogar) 48 | Por pagar (hogar) 48 / Banco 48 |

Reglas:

1. **Nunca se escriben asientos en el espacio de otra persona.** Los asientos de Luis se crean solo cuando Luis acepta su parte; hasta entonces, solo existe la cuenta por cobrar de Ana y la obligación compartida en el hogar.
2. Con `settlement_policy = NO_REIMBURSEMENT`, quien paga registra el total como gasto propio (Gasto 120 / Banco 120), sin cuenta por cobrar.
3. Una deuda perdonada se registra con un asiento trazable que pasa la cuenta por cobrar a gasto (Gasto / Por cobrar), y simétricamente en quien debía si ya había aceptado su parte.
4. Las cuentas **Por cobrar (hogar)** (ASSET) y **Por pagar (hogar)** (LIABILITY) se provisionan automáticamente en el espacio personal, una por hogar, al confirmar el primer gasto que las necesite. DB-04 modela las claves `HOUSEHOLD_RECEIVABLE` y `HOUSEHOLD_PAYABLE` y valida que `counterparty_space_id` apunte a un hogar. El índice único incluye la contraparte, de modo que admite una cuenta de cada clave por hogar. La creación concurrente se resolverá con `INSERT … ON CONFLICT DO NOTHING` y lectura posterior.
5. Reembolsos y pagos de liquidación nunca crean ingreso ni gasto de consumo (regla 9, FIN-012): solo mueven Banco contra Por cobrar/Por pagar.
6. La API del hogar muestra participaciones y saldos entre miembros, nunca los asientos personales ni la cuenta bancaria de origen.

### El espacio HOUSEHOLD no tiene libro mayor en el MVP (aprobado 2026-12-02)

El hogar guarda solo `shared_expenses`, asignaciones, pagos y liquidaciones. Su actividad, resumen y saldos entre miembros se derivan de esas tablas. No se crean `ledger_accounts` ni `journal_entries` con `space_id` de un hogar; un constraint o trigger lo impide. Si más adelante se necesita (por ejemplo, un fondo común con cuenta propia), se decide con un ADR nuevo.

## Pendientes que requieren ADR

- Sobregiros/saldos negativos por tipo de cuenta (ADR-016, AMU-112).
- Moneda del hogar distinta de la moneda personal de un miembro: exigir igualdad o permitir solo pago externo (ADR-022; no aplica en MVP, todo USD).
- Semántica de gasto compartido pagado parcialmente sin vinculación bancaria.
- Cambios de reglas tras reembolsos o salida de miembros.
- Reembolsos parcialmente confirmados / disputados y resolución del historial.
- Correcciones: si cambiar categoría o descripción de un movimiento confirmado es edición libre o exige reversión (AMU-113; con ADR-023 la categoría no toca el ledger, así que puede ser edición auditada sin reversión); qué pasa al revertir un movimiento vinculado a un gasto compartido o a una obligación pagada (AMU-113, AMU-114).
