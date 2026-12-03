# Amuniva — Modelo relacional normalizado (3FN lógica)

**Versión:** 1.0 — 16 de noviembre de 2026  
**Motor:** PostgreSQL 18  
**Alcance:** MVP personal y compartido, finanzas, planificación, suscripciones y operaciones mínimas.  
**Implementación:** `001_initial_schema.sql` (borrador técnico avanzado; todavía no certificado para producción).

## Decisiones adoptadas

- Recursos públicos: `UUIDv7`; registros internos voluminosos: `BIGINT GENERATED ALWAYS AS IDENTITY`.
- El libro mayor utiliza `journal_entries` (cabecera) y `journal_postings` (dos o más partidas); débitos y créditos se equilibran.
- `financial_transactions` modela la intención del usuario; no sustituye los asientos.
- Las cuentas bancarias privadas pertenecen a un espacio personal, nunca se convierten en cuentas del hogar por pagar un gasto compartido.
- `shared_expenses` representa la vista colaborativa; `shared_expense_payments` representa quién pagó y desde dónde; `shared_expense_allocations` representa a quién corresponde cada porción; `settlements` registra el acuerdo de reembolso.
- Una sola moneda por espacio en MVP; sin conversiones automáticas. Valores monetarios `BIGINT` en unidades menores.
- Los saldos, porcentajes, gastos acumulados y posiciones netas son **datos derivados**, no atributos independientes de la fuente de verdad.
- Se conserva el historial de membresías y operaciones; se usa desactivación/reversión en lugar de eliminaciones destructivas.

## Diagrama entidad-relación resumido

```mermaid
erDiagram
    USERS ||--o{ SPACES : owns_personal
    USERS ||--o{ SPACE_MEMBERSHIPS : participates
    SPACES ||--o{ SPACE_MEMBERSHIPS : grants_access
    SPACES ||--o| HOUSEHOLDS : extends
    SPACES ||--o{ LEDGER_ACCOUNTS : owns
    LEDGER_ACCOUNTS ||--o| FINANCIAL_ACCOUNTS : visible_as
    SPACES ||--o{ JOURNAL_ENTRIES : owns
    JOURNAL_ENTRIES ||--|{ JOURNAL_POSTINGS : contains
    LEDGER_ACCOUNTS ||--o{ JOURNAL_POSTINGS : receives
    JOURNAL_ENTRIES ||--o| FINANCIAL_TRANSACTIONS : described_by
    SPACE_MEMBERSHIPS ||--o{ SHARED_EXPENSE_ALLOCATIONS : apportioned_to
    HOUSEHOLDS ||--o{ SHARED_EXPENSES : contains
    SHARED_EXPENSES ||--o{ SHARED_EXPENSE_ALLOCATIONS : allocations
    SHARED_EXPENSES ||--o{ SHARED_EXPENSE_PAYMENTS : payers
    HOUSEHOLDS ||--o{ SETTLEMENTS : contains
    SETTLEMENTS ||--o{ SETTLEMENT_PAYMENTS : payments
    SPACES ||--o{ BUDGETS : plans
    BUDGETS ||--o{ BUDGET_ALLOCATIONS : divides
    SPACES ||--o{ RECURRING_OBLIGATIONS : tracks
    RECURRING_OBLIGATIONS ||--o{ OBLIGATION_OCCURRENCES : schedules
    SPACES ||--o{ FINANCIAL_GOALS : contains
    FINANCIAL_GOALS ||--o{ GOAL_CONTRIBUTIONS : increments
    PLANS ||--o{ PLAN_ENTITLEMENTS : provides
    SPACES ||--o{ SUBSCRIPTIONS : benefits
    BILLING_CUSTOMERS ||--o{ SUBSCRIPTIONS : pays
```

## Inventario de relaciones

| Dominio | Relaciones y cardinalidad |
|---|---|
| Identidad | `users 1:N spaces` (titularidad personal); `users N:M spaces` por `space_memberships`; `spaces 1:0..1 households` |
| Contabilidad | `spaces 1:N ledger_accounts`; `spaces 1:N journal_entries`; `journal_entries 1:N journal_postings`; `ledger_accounts 1:N journal_postings`; `ledger_accounts 1:0..1 financial_accounts` |
| Operación visible | `journal_entries 1:0..1 financial_transactions`; `transaction_categories 1:N financial_transactions` |
| Hogar | `households 1:N shared_expenses`; `shared_expenses 1:N shared_expense_allocations` y `1:N shared_expense_payments`; `households 1:N settlements` |
| Planificación | `budgets 1:N budget_allocations`; `recurring_obligations 1:N obligation_occurrences`; `financial_goals 1:N goal_contributions` |
| Comercial | `plans 1:N plan_entitlements`; `billing_customers 1:N subscriptions`; `spaces 1:N subscriptions` históricas |

## Normalización

### Primera forma normal (1FN)

Cada atributo de negocio guarda un valor indivisible: la moneda se almacena por código, los importes se representan como enteros, una asignación tiene un importe y un participante, y un pago se representa en su propia fila. No se guardan listas de participantes, conceptos o importes separados por comas dentro de una columna.

### Segunda forma normal (2FN)

Las tablas con clave compuesta, como `budget_allocations`, `settlement_expenses` y `plan_entitlements`, tienen atributos no clave dependientes de la **clave completa**. Por ejemplo, `planned_minor` depende del par `(budget_id, category_id)` y no solo del presupuesto ni solo de la categoría.

### Tercera forma normal (3FN)

- Datos del usuario (`email`, `display_name`) solo en `users`; las membresías referencian su ID.
- `spaces` conserva configuración común; los detalles de hogar están en `households`.
- `ledger_accounts` contiene la naturaleza contable; `financial_accounts` contiene la representación visible. No replicamos la naturaleza contable en cada partida.
- `transaction_categories` define categorías; los movimientos guardan una referencia a ellas, no el nombre repetido.
- Las condiciones comerciales se encuentran en `plans` y `plan_entitlements`, no se copian a cada suscripción.
- Pagos y asignaciones de un gasto compartido son relaciones diferentes, porque responden a hechos distintos.
- Los saldos **no se almacenan en las cuentas como una segunda fuente de verdad**; se derivan de las partidas.

### Redundancia física justificada

`space_id` y `currency_code` aparecen también en `journal_postings`, aunque puedan derivarse del asiento o de la cuenta. Es una **desnormalización deliberada** del esquema físico para imponer claves foráneas compuestas que previenen cruces entre espacios y monedas. La fuente semántica de estos valores sigue siendo `spaces`, y su igualdad se valida en BD. Por eso se describe el modelo como **3FN lógica con redundancia técnica controlada**, no como 3FN estricta en todas las tablas físicas.

De igual forma `household_space_id` en asignaciones y pagos compartidos protege el aislamiento referencial; no debe modificarse independientemente del gasto padre.

`public_id` en algunas entidades es una clave candidata alternativa de exposición externa y no un dato dependiente transitivamente.

## Índices e integridad

- Índices únicos parciales: un espacio `PERSONAL` por usuario; una reversión por asiento.
- Claves compuestas: se obliga a que asiento, partidas y cuentas estén en el mismo espacio y moneda.
- `CHECK`: importe positivo, tipo de cuenta, estados válidos, débito XOR crédito.
- Disparadores diferidos: asiento con al menos dos partidas y débitos = créditos al confirmar una transacción.
- Disparadores de inmutabilidad: impiden `UPDATE` y `DELETE` en asientos/partidas contabilizados.
- Índices por espacio/fecha para historial; por cuenta para partidas.

## Reglas que aún exigen implementación o prueba

1. Verificar al confirmar un gasto compartido que **suma de asignaciones = suma de pagos = total**, bloquear la fila padre durante la operación y evitar cambios posteriores no autorizados.
2. Validar que `households.space_id` sea realmente `spaces.kind='HOUSEHOLD'`.
3. Validar que el `ledger_account` asociado con `financial_accounts.kind` tenga la clase correcta (`ASSET`/`LIABILITY`).
4. Validar que el `journal_entries.kind` y el `financial_transactions.kind` sean compatibles y que sus cuentas contables correspondan a los recursos visibles.
5. Verificar que fuentes de pagos compartidos correspondan al pagador y a una transacción habilitada, sin exponer cuentas privadas.
6. Validar que `settlement_expenses` vincule registros del mismo hogar; controlar abonos, saldos de liquidación y confirmaciones.
7. Verificar el espacio al vincular una ocurrencia con la transacción que la paga.
8. Controlar cierre/reversión contable, idempotencia y consistencia en concurrencia mediante servicios y transacciones.
9. Agregar la implementación escogida de autenticación (tablas de sesiones, credenciales, factores, tokens), privacidad y gestión de borrado de datos.
10. Aterrizar UTC, políticas de retención, RLS/roles restringidos, autorización de la consola y recursos operativos adicionales.
11. Completar snapshots/cachés de saldos reconstruibles y su reconciliación (no se incluyen como fuente de verdad).
12. Probar las migraciones en PostgreSQL 18 real antes de declararlas aptas para producción.

## Orden de migraciones recomendado

1. `001_identity_and_spaces`: monedas, usuarios, espacios, membresías.
2. `002_ledger`: cuentas, asientos, partidas, disparadores e inmutabilidad.
3. `003_financial_transactions`: operaciones visibles y categorías.
4. `004_shared_finances`: gastos compartidos, pagos, asignaciones, liquidaciones.
5. `005_planning`: presupuestos, obligaciones, metas.
6. `006_commercial_platform`: planes, suscripciones, administración.
7. `007_operations`: idempotencia, outbox, auditoría y controles transversales.

El SQL adjunto es un **esquema consolidado** para lectura y revisión. Antes de adoptar migraciones Drizzle lo dividiría en archivos incrementales como se indica arriba.
