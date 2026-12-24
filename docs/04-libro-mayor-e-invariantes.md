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

La categoría (Alimentación, Transporte…) es un atributo de `financial_transactions`. Cada espacio personal se provisiona con tres cuentas de sistema: `OPENING_EQUITY` (clase `EQUITY`), `INCOME` y `EXPENSE`. La enmienda del ADR-023 del 2026-12-08 añadió `OPENING_EQUITY` a las dos cuentas aprobadas el 2026-12-03. Los reportes por categoría unen postings con movimientos. El registro provisiona las tres cuentas con saldo cero y en la moneda del espacio personal, en la misma transacción que crea el usuario, el espacio y su membresía. Ante un email duplicado se provisionan en el espacio temporal y se revierte la transacción completa. La migración 00011 completa las cuentas faltantes en espacios personales preexistentes.

| Operación | Débito | Crédito | Nuevo gasto de consumo |
|---|---|---|---|
| Ingreso $1500 | Banco 150000 | Ingresos 150000 | No |
| Egreso $80 (cat. Alimentación) | Gastos 8000 | Banco 8000 | Sí, $80 |
| Transferencia $200 | Efectivo 20000 | Banco 20000 | No |
| Compra TC $150 (cat. Alimentación) | Gastos 15000 | Pasivo TC 15000 | Sí, $150 |
| Pago TC $150 | Pasivo TC 15000 | Banco 15000 | No |
| Apertura activo $300 | Activo 30000 | Patrimonio apertura 30000 | No |
| Apertura pasivo $300 | Patrimonio apertura 30000 | Pasivo 30000 | No |
| Reversión | Contraasiento exacto | Contraasiento exacto | Revierte efecto original |

## Invariantes obligatorias

1. Cada `journal_entry` POSTED tiene al menos dos postings, todos con una sola dirección monetaria (`debit>0 XOR credit>0`).
2. `SUM(debit_minor)=SUM(credit_minor)` por moneda; ninguna fila de la operación apunta a espacio/moneda distintos.
3. Entrada y partidas POSTED son inmutables; corregir = reversión + reemplazo, con referencias únicas y auditoría.
4. La operación financiera y su llave de idempotencia se confirman **en una misma transacción DB**, junto con el evento outbox cuando corresponda. Los movimientos personales y sus reversiones quedan exentos de emitir eventos hasta que exista un consumidor (ADR-058).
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
  F --> G[Respuesta persistida y evento si corresponde]
  G --> H[COMMIT]
  H --> I[Respuesta HTTP / consulta balance]
```

### Garantía SQL: ruta única de contabilización (ADR-024)

**Aclaración aprobada el 2026-12-08.** Tras DB-06, `app_runtime` contabiliza con `amuniva.record_financial_transaction` y revierte con `amuniva.reverse_financial_transaction`. Estas fachadas reciben identificadores públicos, derivan ambas partidas en SQL y devuelven los UUID públicos del movimiento y su asiento. Pertenecen a `amuniva_owner` y usan `SECURITY DEFINER` con `search_path = pg_catalog, pg_temp`. El dueño conserva las rutas internas `post_journal_entry`, `reverse_journal_entry` y `write_journal_entry`. El runtime conserva lectura de asientos, partidas y saldos.

| Movimiento | Débito | Crédito |
|---|---|---|
| Apertura de activo | Cuenta financiera | OPENING_EQUITY |
| Apertura de pasivo | OPENING_EQUITY | Cuenta financiera |
| Ingreso | Activo | INCOME |
| Gasto | EXPENSE | Cuenta financiera |
| Transferencia | Activo destino | Activo origen |
| Pago de tarjeta | Tarjeta destino | Activo origen |

La cuenta primaria es el origen cuando hay dos cuentas. Un ingreso a un pasivo se rechaza. La categoría es opcional en ingresos y gastos y debe estar activa, ser del mismo tipo y pertenecer al mismo espacio. Aperturas, transferencias, pagos de tarjeta y reversiones carecen de categoría. La reversión invierte las partidas del original y conserva su enlace; el original mantiene la categoría histórica incluso archivada.

Un pago de tarjeta (`CARD_PAYMENT`) debita la `CREDIT_CARD` y acredita la cuenta pagadora `ASSET` por el mismo importe. Ambas cuentas deben estar activas y compartir moneda y espacio personal. El pago reduce el activo y la deuda sin crear partidas de ingreso ni gasto, por lo que el consumo se contabiliza una sola vez al registrar la compra. Un sobrepago deja saldo negativo en la tarjeta como crédito a favor. Para `CASH`, la contabilización aplica el mínimo de cero bajo bloqueo de saldo. La reversión exige ambas cuentas activas e invierte las dos partidas.

La función interna de contabilización recibe la cabecera y tres arrays tipados paralelos de 2 a 100 elementos (`bigint[]`). Cada partida tiene un solo lado positivo entre 1 y 10¹⁴ unidades menores. Se permiten IDs de cuenta repetidos y se conserva cada partida para auditoría. Se validan el balance en `numeric`, la titularidad del espacio personal, la moneda y las cuentas activas antes de insertar. La función toma locks compartidos sobre las cuentas para que su estado siga vigente hasta el commit.

La función agrupa las partidas por cuenta y bloquea las filas de saldo mediante `SELECT … FOR UPDATE` en orden ascendente de `ledger_account_id`. Suma en `numeric`, comprueba que los totales quepan en `BIGINT` y actualiza los saldos dentro de la misma transacción. Bajo ese bloqueo, la política ADR-016 rechaza cualquier asiento que deje una cuenta CASH con débitos menos créditos por debajo de cero (AM117) o una cuenta RECEIVABLE por debajo de cero (AM122). BANK y OTHER_ASSET admiten sobregiros. CREDIT_CARD y OTHER_LIABILITY admiten saldos negativos por sobrepagos. Si revertir un ingreso en efectivo deja el saldo por debajo de cero, el usuario debe revertir primero los gastos posteriores que consumieron ese efectivo. El saldo refleja el asiento al confirmar. La consulta `ListLedgerBalanceMismatches` compara ambos totales con las sumas de las partidas en un espacio, e identifica también las filas de saldo faltantes. El worker podrá reportar discrepancias como incidentes (FIN-015).

Un constraint trigger diferido comprueba el mínimo de dos partidas y su balance una vez por asiento. Las transacciones de contabilización deben conservarlo diferido. Los triggers AM001 siguen protegiendo las columnas y AM002 impide actualizar, borrar o truncar cabeceras y partidas. Al insertar la cabecera, un trigger guarda su ID en la variable local de transacción `amuniva.open_journal_entry`. Para insertar una partida, la cabecera debe ser visible y su ID debe coincidir con esa marca. Se guarda un solo ID porque cada ruta escribe la cabecera seguida de todas sus partidas antes de abrir otro asiento. Las escrituras manuales del propietario siguen ese mismo orden. Un rollback a un savepoint restaura la marca anterior, y al terminar la transacción se descarta el valor local. La marca evita escrituras manuales accidentales. El propietario puede fijarla explícitamente. El control para `app_runtime` son los permisos que impiden insertar directamente en las tablas.

La reversión bloquea el asiento original, construye sus partidas invertidas en el servidor y aplica las mismas validaciones. El índice único sobre la referencia original asegura una sola reversión. La reversión restaura el saldo neto y los acumulados conservan ambos movimientos.

| SQLSTATE | Motivo |
|---|---|
| AM101 | Arrays nulos, dimensiones o longitudes incompatibles, o cantidad fuera de 2 a 100 |
| AM102 | Partida con lado nulo, importe fuera del límite o sin exactamente un lado positivo |
| AM103 | Débitos y créditos desbalanceados o menos de dos partidas al confirmar |
| AM104 | Cuenta inexistente o ajena al espacio |
| AM105 | Moneda de contabilización incompatible con el espacio o sus cuentas |
| AM106 | Cuenta archivada |
| AM107 | Actor distinto del titular o espacio personal inexistente |
| AM108 | Reversión por ruta incorrecta, de otra reversión, duplicada o sin original en el espacio |
| AM109 | Desbordamiento del total acumulado |
| AM110 | Falta la fila de saldo materializado |
| AM111 | Tipo de asiento inválido o fecha ausente, infinita o fuera del intervalo 1900-01-01 a 9999-12-31 |
| AM112 | Tipo de movimiento fuera del catálogo de la fachada |
| AM113 | Cuenta con rol incompatible, ausente como contrapartida requerida, repetida o superflua |
| AM114 | Categoría prohibida, ajena, inexistente, de otro tipo o archivada |
| AM115 | Descripción superior a 500 caracteres |
| AM116 | La cuenta financiera o contable se creó en otra transacción, o la cuenta contable ya tiene partidas |
| AM117 | El asiento dejaría una cuenta CASH con saldo negativo |
| AM118 | La cuenta tiene movimientos, está archivada, tiene más de una apertura vigente o el saldo inicial coincide con el solicitado |
| AM119 | La cuenta solo tiene historial de apertura o está sin uso y corresponde corregir su apertura |
| AM120 | El saldo real coincide con el saldo vigente |
| AM122 | El asiento o ajuste dejaría una cuenta RECEIVABLE con saldo pendiente negativo |
| AM002 | Mutación de una fila inmutable, truncado o inserción tardía |
| AM003 | Finalización parcial o modificación de una referencia idempotente ya completada |

El `Down` de 00003 conserva asientos, partidas y saldos, y retira las funciones y protecciones de DB-05. Se usa exclusivamente en desarrollo y CI. En producción se corrige con una migración hacia adelante y se ensaya la restauración en un entorno aislado.

### Alta de cuentas y saldo inicial (AMU-020 y AMU-021)

El titular declara el saldo al crear la cuenta. Un importe no negativo representa fondos para un activo y deuda para un pasivo. Cero crea la cuenta con el saldo materializado en cero. Un importe positivo contabiliza un asiento `OPENING` con dos partidas frente a `OPENING_EQUITY`. El runtime llama a `post_financial_account_opening`, que determina las partidas y delega su escritura a `post_journal_entry`. La apertura no crea un movimiento de consumo ni toca `INCOME` o `EXPENSE`.

Se bloquea la membresía de titular activa y se confirma en una sola transacción la reserva, las cuentas, el detalle opcional, la apertura y el hecho auditado. El alta no produce un evento de outbox. En un replay, la referencia se consulta en el espacio autorizado y se reconstruye el 201 con los valores de creación confirmados por el hash y la fecha de la cuenta.

Los triggers de inserción registran en ambas cuentas el identificador `xid8` de la transacción principal. La apertura exige que ambas marcas correspondan a la transacción actual. Los savepoints comparten esa marca y las ediciones posteriores la conservan. Las cuentas anteriores a la migración carecen de marca y quedan fuera de esta ruta de apertura.

Las tarjetas de crédito guardan el día de corte y el día de pago entre 1 y 31. Si el mes no tiene ese día, cualquier fecha calculada para el ciclo o vencimiento usa el último día del mes; el número guardado no se altera.

### Corrección del saldo inicial (AMUNI-135)

`correct_financial_account_opening` revalida la membresía de titular activa y toma `FOR NO KEY UPDATE` sobre la cuenta financiera bajo `READ COMMITTED`. Las fachadas de alta y reversión de movimientos toman `FOR SHARE` en esa misma fila antes de contabilizar. Tras obtener el bloqueo, la fachada consulta `can_correct_account_opening` en un nuevo snapshot. Desde 00061, el listado, el detalle y la conciliación usan el mismo criterio. Todo movimiento visible en cualquiera de los dos roles y toda partida ajena a la apertura y sus correcciones bloquean la corrección, incluso si quedaron revertidos. Esto incluye adelantos sin consumo propio, devoluciones, envíos y recepciones de reembolsos y usos de metas. Un apartado sin asiento carece de efecto contable. Rechaza con `AM118` las cuentas archivadas, con cualquier movimiento, con más de una apertura vigente o cuyo importe vigente coincide con el solicitado.

La apertura vigente es la partida de la cuenta en un asiento `OPENING` sin una reversión que lo referencie. Su contraasiento invierte débitos y créditos y mantiene la fecha efectiva de la apertura. La apertura de reemplazo mantiene esa fecha cuando hay una apertura vigente y usa la fecha actual de PostgreSQL cuando se parte de cero. Se aplican los controles existentes de saldo materializado y efectivo. Las correcciones de apertura no aparecen en el historial visible ni afectan al consumo.

### Ajuste de saldo (ADR-040)

Una conciliación toma `FOR NO KEY UPDATE` sobre la cuenta financiera y `FOR UPDATE` sobre su saldo materializado. El saldo de un activo es débitos menos créditos. El saldo de un pasivo es créditos menos débitos, con deuda positiva y crédito a favor negativo. La fachada calcula la diferencia bajo bloqueo, valida que su magnitud esté dentro del tope por partida antes de convertirla a `bigint` y contabiliza dos partidas frente a `BALANCE_ADJUSTMENT`. El efectivo conserva su piso de cero.

El ajuste de saldo (`ADJUSTMENT` sin `sharedExpense`) es visible en el historial y reversible por la ruta normal. El importe del movimiento es la magnitud de la diferencia. Los nuevos asientos conservan la doble partida y la inmutabilidad. Revertir invierte el efecto del ajuste, sujeto a las reglas de reversiones y al saldo resultante de efectivo. Los ajustes de saldo quedan fuera del gasto presupuestario y de los totales de ingresos y gastos.

### Préstamos y otras deudas (ADR-041)

Las cuentas `LOAN` e `INFORMAL_DEBT` son pasivos (`LIABILITY`) con saldo deudor positivo y saldo a favor negativo según ADR-016. Su detalle 1:1 `loan_details` exige `creditor` y `original_minor`; `LOAN` exige además tasa, plazo, día de pago y fecha de inicio, mientras `INFORMAL_DEBT` admite los opcionales en `NULL`. Un alta con `disbursementAccountId` no crea apertura y registra un `LOAN_DISBURSEMENT` en la misma transacción; sin esa cuenta, la apertura `OPENING` representa la deuda vigente.

| Movimiento | Débito | Crédito | Gasto de consumo |
|---|---|---|---|
| `LOAN_PAYMENT` con capital, interés y cargos | Pasivo préstamo por capital; cuenta `EXPENSE` por interés + cargos (se omite la pierna en cero) | Cuenta activa pagadora por el total | Solo interés + cargos, según la categoría de `loan_payment_details` |
| `LOAN_DISBURSEMENT` | Cuenta activa que recibe | Pasivo préstamo | No |

`record_loan_movement` es la única ruta de contabilización de estos movimientos: valida titularidad, cuentas activas del espacio (activo pagador/receptor y pasivo préstamo), categoría `EXPENSE` activa cuando corresponde y total en `1..10^14` calculado en `numeric`; bloquea las cuentas `FOR SHARE` en orden ascendente y delega en `write_journal_entry` con el orden de bloqueo de saldos existente. `loan_payment_details` es inmutable, solo `app_runtime` la lee y la escritura ocurre en la fachada. La reversión completa invierte todas las líneas, conserva el enlace y el desglose visible en `Movement.loanPayment`, y reabre el vencimiento vinculado si existía. Un pago puede dejar el préstamo con saldo a favor (no se rechaza capital mayor que la deuda vigente).

Solo el interés y los cargos de `LOAN_PAYMENT` no revertidos, con la categoría del detalle, cuentan en los presupuestos y agregaciones de gasto; el capital y los desembolsos no son gasto ni ingreso. El historial por categoría encuentra `LOAN_PAYMENT` por la categoría del detalle. Las sugerencias y la tabla de amortización (máximo 600 filas) se calculan con `math/big` (tasa, interés mensual con redondeo half-up, cuota francesa o configurada) y no escriben en el libro mayor. `obligations.loan_account_id` opcional limita el pago de vencimientos a préstamos del mismo espacio; `POST .../occurrence/{id}/loan-payment` contabiliza y marca pagado en la misma transacción e idempotencia, y la reversión reabre el vencimiento.

### Cuentas por cobrar personales (ADR-042)

Las cuentas `RECEIVABLE` son activos (`ASSET`) con piso cero: ningún asiento puede dejar un saldo pendiente negativo, de modo que cobrar, condonar, transferir o revertir por encima del pendiente se rechaza con `AM122` (HTTP 422 `RECEIVABLE_OVERPAYMENT`). El ajuste de saldo a negativo usa el mismo código `AM122`. Su detalle 1:1 `receivable_details` exige `debtor` y `original_minor`; `expected_date` y `note` son opcionales. Un alta sin `sourceAccountId` usa la apertura `OPENING` para lo que ya se debía (≤ `originalAmount`); con `sourceAccountId` registra un `TRANSFER` por `originalAmount` desde esa cuenta en la misma transacción. Los préstamos adicionales usan `TRANSFER` (primario = activo origen, contraparte = cuenta por cobrar) y no son ingreso ni gasto.

| Movimiento | Débito | Crédito | Ingreso / gasto |
|---|---|---|---|
| `RECEIVABLE_COLLECTION` con capital e interés | Activo receptor por el total | Cuenta por cobrar por el capital; `INCOME` por el interés (se omite la pierna en cero) | Solo el interés es ingreso, con la categoría `INCOME` de `receivable_collection_details` |
| Condonación (`EXPENSE` genérico) | `EXPENSE` | Cuenta por cobrar | Gasto del mes según su categoría; no es cobro |

`record_receivable_collection` valida titularidad, cuentas activas del espacio (activo receptor no `RECEIVABLE` y cuenta `RECEIVABLE`), categoría `INCOME` activa opcional y total en `1..10^14`; bloquea las cuentas `FOR SHARE` en orden ascendente y delega en `write_journal_entry`. `receivable_collection_details` es inmutable, solo `app_runtime` la lee y la escritura ocurre en la fachada; guarda capital, interés y categoría. El capital nunca es ingreso. El interés no revertido con su categoría se suma a las agregaciones de ingreso y el historial por categoría encuentra `RECEIVABLE_COLLECTION` por la categoría del detalle. `Movement` expone `receivableCollection: {principal, interest, categoryId}` en el original y en su `REVERSAL`. La reversión completa restaura saldos, presupuesto de condonaciones y resumen. `EXPENSE` genérico con la cuenta por cobrar como primaria se admite como condonación y cuenta en presupuestos; `INCOME` hacia `RECEIVABLE` se rechaza y las transferencias hacia/desde `RECEIVABLE` no crean ingreso ni gasto.

### Compras a cuotas en tarjeta de crédito (ADR-043)

Una compra a cuotas es un `EXPENSE` normal por el importe total sobre una cuenta `CREDIT_CARD` activa; el asiento, el gasto y el presupuesto se registran completos en la fecha de compra y no existe contabilización derivada por cuota. El plan `card_installment_plans` solo aporta seguimiento inmutable: cuotas vencidas, pendientes, importe pendiente, próxima cuota y cuota del mes se derivan con `math/big` desde el total, la cuota almacenada, la tasa anual opcional y `first_installment_date`, usando como hoy el día civil del perfil. Con tasa cero la cuota por defecto es `floor(total/n)` y la última absorbe el resto; con tasa positiva la sugerencia es la cuota francesa informativa y el interés real se registra como cargo o gasto normal de la tarjeta. Revertir la compra anula el plan a efectos de listados y resumen (sin borrar la fila) y restaura el presupuesto por la regla de reversión existente; el plan no se edita, se revierte y se vuelve a registrar.

### Ingresos y gastos personales (AMU-026, AMU-030)

El titular registra ingresos y gastos en cuentas activas. Los ingresos solo admiten activos CASH, BANK u OTHER_ASSET. Los gastos admiten además pasivos CREDIT_CARD y OTHER_LIABILITY: una compra con tarjeta debita EXPENSE y acredita la cuenta pasivo, por lo que la deuda aumenta como saldo positivo y el gasto se registra una sola vez. Un ingreso a un pasivo se rechaza con `VALIDATION_FAILED`. La API autoriza de nuevo la membresía dentro de la transacción, valida cuenta y categoría en el mismo espacio y delega las partidas a las dos fachadas SQL. Un ingreso debita el activo y acredita INCOME. Un gasto debita EXPENSE y acredita la cuenta financiera correspondiente (activo o pasivo). La categoría opcional solo clasifica el movimiento.

Para corregir se solicita una reversión completa. El original conserva su fecha, categoría y descripción. La reversión registra el día actual en la zona del perfil y apunta al original. Se admite una sola reversión por movimiento. ADR-032 permite editar metadatos de movimientos vigentes. Los cambios contables requieren reversión y un movimiento nuevo. La reversión requiere que la cuenta original siga activa y sea compatible con el tipo original: de clase ASSET para INCOME, y de clase ASSET o LIABILITY para EXPENSE (incluidas compras con tarjeta). ADR-030 exige reactivar las cuentas archivadas antes de revertir. Una reversión puede fallar por saldo insuficiente en CASH.

El asiento, el movimiento visible, la auditoría y la referencia idempotente confirman juntos. El replay reconstituye el 201 de creación con `reversedBy: null`. Las lecturas del historial y del detalle muestran la referencia actual de reversión.

### Idempotencia en la misma transacción

- La fila de `idempotency_records` se inserta **dentro de la transacción de la operación**, antes del asiento: `INSERT … ON CONFLICT (actor_user_id, operation, idempotency_key) DO NOTHING RETURNING id`.
- Si dos solicitudes llegan a la vez, la segunda espera el lock del índice único; cuando la primera confirma, no inserta nada y lee el registro existente: mismo `request_hash` devuelve el resultado original (FIN-008); hash distinto devuelve 409 (FIN-009). Si la primera falla y hace rollback, no queda registro y el cliente puede reintentar.
- El servicio completa las tres columnas de referencia antes de confirmar el mismo `pgx.Tx`. La reserva precede a la escritura y la fachada asigna el UUID del resultado, por lo que se necesita un `UPDATE` limitado a esas columnas. La base admite completar los tres valores una sola vez. Cualquier fallo revierte la reserva junto con el asiento, el movimiento y el evento.
- Se guarda la referencia al recurso creado (`public_id`, código HTTP), no el cuerpo completo de la respuesta: en el replay se vuelve a leer el recurso con la autorización vigente. Así la tabla no acumula datos financieros.
- `request_hash` = SHA-256 del payload canónico (campos ordenados, importes como string). Retención: `expires_at` de 7 días y purga de hasta 1000 reservas por lote al iniciar el worker y cada `WORKER_SESSION_PURGE_INTERVAL` (una hora por defecto). La FK de 00059 elimina en cascada la respuesta privada de `goal_use_responses`. El uso de meta, el movimiento y el asiento permanecen. Una clave vencida sigue ocupada hasta la purga. Si una purga elimina la fila entre la colisión y la lectura, el servicio debe repetir el protocolo en una transacción nueva.

En la web, cada intento monetario pendiente se identifica por usuario, espacio, operación, recurso y solicitud canónica. La pestaña conserva hasta 24 horas la clave, la huella HMAC y la fecha del intento en `sessionStorage`. Sin almacenamiento o Web Crypto solo hay continuidad en memoria. Se reutiliza la clave ante una respuesta perdida, un timeout, 408, 429 o 5xx. El éxito y los rechazos definitivos cierran el intento. Enviar una solicitud distinta para la misma operación y recurso reemplaza el intento. El cierre de sesión limpia las claves.

### Outbox

- Para operaciones con consumidor, el servicio Go inserta el evento con sqlc en el mismo `pgx.Tx` que el movimiento y la reserva (invariante 4). El tipo queda en su columna. El payload es un objeto plano de IDs con claves terminadas en `_id` y valores UUID. El consumidor lee el estado con su propia autorización. Importes, descripciones y emails quedan fuera del evento.
- El worker reclama filas disponibles, sin procesar, sin marca de agotamiento y sin arrendamiento vigente, en orden de ID con `FOR UPDATE SKIP LOCKED`. Cada fila recibe un token y un arrendamiento de cinco minutos. El worker confirma esa transacción corta antes de procesar el evento. Reclama hasta el menor valor entre el tamaño de lote y la concurrencia. Si completa el lote, reclama de inmediato el siguiente hasta un máximo de ocho lotes por ciclo.
- La confirmación y el reintento exigen el token vigente. El backoff duplica la espera desde un minuto con un máximo de una hora. El worker sanea `last_error` antes de enviarlo y SQL lo trunca a 500 caracteres. El décimo fallo marca `dead_at` y deja el evento para revisión.
- La entrega es al menos una vez y cada consumidor deduplica por `event_id`. Las funciones `SECURITY DEFINER` de worker limitan las operaciones por fila sin conceder DML directo.
- Se purgan en lotes los eventos procesados hace más de 30 días. Cada lote admite hasta 1000 filas. Los eventos agotados se conservan para revisión.


### Reversiones

- Solo una reversión completa por entrada (índice único parcial).
- Validar que reversión pertenezca a mismo espacio/moneda y se construya intercambiando débitos/créditos del original.
- No permitir reversión de reversión sin especificación explícita.
- Corregir un gasto compartido con liquidaciones dependientes requiere flujo de ajuste y confirmaciones, nunca `UPDATE` silencioso.

### Corrección mediante reversión en el historial (AMU-029)

Corregir un movimiento confirmado no lo edita: se revierte mediante la reversión auditada y se registra un movimiento nuevo. `financial_transactions` permanece inmutable. El historial y el detalle exponen el enlace en ambos sentidos: la reversión muestra `reversalOf` y el original `reversedBy`, que apunta a la única reversión permitida. La reversión de un movimiento ordinario conserva cuenta primaria, cuenta contraparte e importe positivo, registra la fecha civil actual del perfil y no tiene categoría ni descripción; el original conserva su fecha, categoría histórica (aunque la categoría se archive) y descripción.

El filtro `accountId` coincide con la cuenta primaria o la contraparte e incluye transferencias, pagos de tarjeta y reversiones. El filtro `type=REVERSAL` lista solo reversiones. En `categoryId`, los asientos compartidos conservan la categoría original incluso en la reversión. La corrección no crea categorías ni partidas nuevas de consumo: la reversión solo invierte el asiento original y el movimiento nuevo se contabiliza aparte. AMU-113 permite editar la categoría en ingresos y gastos y la descripción en ingresos, gastos, transferencias y pagos de tarjeta. Cada cambio efectivo se audita sin registrar sus valores. Se bloquea la edición de originales revertidos, reversiones y movimientos con alguna cuenta archivada (ADR-032).

### Política contable de gastos compartidos

Los ADR-017 y ADR-049 proponen confirmación del pagador, aceptación individual y anulación coordinada por los titulares. Desde la migración 00048, el pagador confirma desde una cuenta o tarjeta propia activa. Se conserva el historial de gastos con financiación externa anterior a esa migración. El libro personal de un participante registra su parte al aceptarla. La fachada de 00041 guarda la categoría y la referencia al asiento en un vínculo privado. La fachada 00044 proyecta asientos y reversiones con categorías para el titular del espacio personal. La migración 00047 añade al presupuesto y al historial general la parte propia contabilizada en EXPENSE, aunque otros participantes tengan anulaciones pendientes. Cada contraasiento retira el consumo del presupuesto de ese titular en el período de la compra original. El consumo se obtiene de la partida EXPENSE y se representa por separado de la financiación del pagador. El trigger de reversión exige el estado de anulación del gasto y de la parte correspondiente.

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

- Moneda del hogar distinta de la moneda personal de un miembro: exigir igualdad o definir contabilización multimoneda (ADR-022; no aplica en MVP, todo USD).
- Semántica de gasto compartido pagado parcialmente sin vinculación bancaria.
- Cambios de reglas tras reembolsos o salida de miembros.
- Reembolsos parcialmente confirmados / disputados y resolución del historial.
- Al revertir un gasto o pago de tarjeta vinculado a un vencimiento personal, se desvincula el movimiento y el vencimiento vuelve a `PENDING`. El cambio, su auditoría y el asiento inverso confirman juntos (ADR-036).
- Anulación coordinada y bloqueo de la reversión personal ordinaria de gastos compartidos (ADR-017, Propuesto).


### Archivo de cuentas financieras

El archivo cambia el estado de la cuenta financiera y su cuenta contable en una sola transacción. Se conservan el saldo materializado y los asientos ya contabilizados. Las fachadas de alta y reversión comprueban que todas las cuentas financieras involucradas estén activas mientras las mantienen bloqueadas en orden de ID. Una cuenta archivada debe reactivarse antes de volver a usarla en un asiento. Las cuentas de sistema conservan su estado activo.

## Gasto presupuestario mensual (ADR-034)

El resumen combina los movimientos de `financial_transactions`, las partidas de consumo compartido y las asignaciones del presupuesto. Toma los `EXPENSE` del espacio con fecha efectiva desde el primer día civil del mes hasta el primer día del mes siguiente, exclusivo, incluidas las condonaciones de cuentas por cobrar. También suma `interest_minor + fees_minor` de los `LOAN_PAYMENT` no revertidos con la categoría de `loan_payment_details` (ADR-041). Una reversión completa excluye su gasto original en ese mismo mes. La categoría vigente atribuye el gasto incluso si se archivó después de asignarla. Compras con tarjeta cuentan en la fecha de compra. Aperturas, ingresos, transferencias, pagos de tarjeta, capital y desembolsos de préstamo y ajustes de saldo quedan fuera.

Las devoluciones compartidas reducen el consumo por el crédito a `EXPENSE` del titular en la fecha y categoría de la devolución. Una devolución en noviembre de una compra de octubre puede dejar noviembre con gasto neto negativo y disponible superior al tope, sin modificar octubre. Esto también se aplica a categorías sin asignación. El contraasiento de la devolución retira ese crédito en el mes de la devolución.

Las filas del presupuesto y el gasto agregado se leen bajo el mismo snapshot. SQL suma por categoría en `numeric` y verifica el rango al convertir a `bigint`. Go comprueba los dos extremos de `int64` en las sumas entre categorías y sin asignación y en las restas de disponibles. El disponible del tope mensual incluye el gasto sin asignación. Este cálculo solo lee movimientos y deja la contabilización en las rutas del libro mayor.

### Reemplazo de gasto compartido (ADR-065)

El pagador revierte y financia el reemplazo en la misma transacción. Cada titular revierte su propia parte al responder al reemplazo. Si acepta, registra el nuevo consumo. Si rechaza, conserva únicamente la reversión. El saldo por pareja refleja las nuevas aceptaciones. Las reversiones aún pendientes permanecen en la diferencia de exigibilidad de ADR-053. Cada presupuesto retira el cargo del mes original cuando se contabiliza la reversión correspondiente.

### Presupuesto del hogar (ADR-064)

El consumo del hogar usa los pagos compartidos vigentes por fecha de gasto, una vez por compra, y aplica el signo de cada ajuste. La disputa mantiene el pago y la anulación lo excluye desde su inicio. Para cada categoría y para el mes, la suma de aportes por pagador coincide con el gasto neto. El gasto sin asignación entra una sola vez en el total. Las clasificaciones del hogar no alteran la instantánea contable de EP-08 ni el consumo del presupuesto personal.

## Obligaciones recurrentes (ADR-036)

Los importes esperados y los vencimientos son datos de planificación. Generar, omitir o ajustar un vencimiento conserva intactos movimientos, asientos, partidas y saldos. Vincular un movimiento vigente reutiliza su importe real y no exige que su cuenta esté activa. Desvincular conserva el movimiento; revertir un movimiento vinculado exige reactivar las cuentas archivadas (ADR-030).

El resumen suma por moneda el `expected_minor` vigente de cada vencimiento pendiente, incluidos los ajustes individuales. Excluye pagados y omitidos. El conteo de atrasos es independiente del importe mensual, por lo que un pendiente atrasado del mes contribuye a ambos indicadores. PostgreSQL acumula en `numeric` y comprueba el rango al convertir a `bigint` antes de devolver los totales.

**Enmienda de ADR-036 aprobada el 2026-12-20.** El vínculo de un movimiento existente comprueba el tipo y la cuenta de destino bajo bloqueo, en orden obligación, movimiento y vencimiento. La obligación ordinaria admite solo `EXPENSE`, incluso una compra con tarjeta. La obligación de tarjeta exige `CARD_PAYMENT` a su `cardAccountId`. La de préstamo o deuda informal exige `LOAN_PAYMENT` a su `loanAccountId`. Un tipo o destino incompatible devuelve 422 `OBLIGATION_PAYMENT_TYPE_MISMATCH` sin cambios en planificación, reserva ni libro. Los vínculos previos conservan su historial y se pueden desvincular o revertir.

Solo una obligación sin tarjeta ni préstamo admite `/pay`. El servidor bloquea la obligación antes del vencimiento y rechaza el pago directo de obligaciones de tarjeta, préstamo o deuda informal con 422 `OBLIGATION_PAYMENT_TYPE_MISMATCH`, sin crear asiento. Una tarjeta requiere `/card-payment` y un préstamo o deuda informal requiere `/loan-payment`.

El pago directo de una obligación ordinaria registra un único gasto por la fachada normal del libro mayor y vincula su movimiento al vencimiento en la misma transacción. Los presupuestos atribuyen el gasto a su fecha efectiva y a su categoría vigente. Un fallo de contabilización revierte los cambios de planificación y la reserva de idempotencia. La descripción opcional del pago sigue las reglas de los movimientos y, si falta, usa el nombre de la obligación; el listado y el detalle de movimientos exponen el vínculo en `obligationPayment` dentro del mismo espacio (ADR-036).

## Verificación y reconstrucción de saldos (ADR-044)

`amuniva.verify_ledger_balances()` cuenta cuentas revisadas, saldos divergentes y filas de saldo faltantes; el worker la ejecuta con `LEDGER_VERIFY_INTERVAL` (24 h por defecto; 0 la deshabilita) y registra los conteos sin importes, en `INFO` si son cero y `ERROR` si hay divergencias. Nunca repara por sí solo.

Runbook operativo:
1. Antes de reparar, confirma que existe respaldo reciente y revisa la ejecución del worker (`ledger balance verification found divergences`) o `task ops:ledger-verify` (`--dry-run` no aplica a verify; imprime los conteos).
2. Investiga la causa raíz (por ejemplo un error de aplicación o una escritura manual del dueño) y conserva la evidencia. No se edita `ledger_account_balances` a mano.
3. Ejecuta primero un dry-run, acotado a un espacio si es posible: `task ops:ledger-rebuild -- --space <uuid> --dry-run` o `task ops:ledger-rebuild -- --dry-run`. Informa cuántas cuentas repararía sin escribir, pero toma los mismos bloqueos `FOR UPDATE` brevemente (ensayo fiel); conviene ejecutarlo con baja actividad.
4. Si los conteos cuadran, ejecuta la reconstrucción real con los mismos argumentos sin `--dry-run`. Cada espacio corre en su propia transacción con `lock_timeout` de 2 s, timeout de 2 minutos por espacio y un `run_id` común. El comando se detiene en el primer espacio fallido; la salida JSON parcial conserva `run_id`, `spaces_processed`, `accounts_checked` ya confirmados, `failed_space_index` y `sqlstate`. Los espacios confirmados quedan bajo ese mismo `run_id`; corrige la causa y reintenta el resto (o todo).
5. Códigos operativos: `22004` = `p_space_id` nulo (el modo global solo existe en el CLI); `AM107` = espacio personal inexistente o de tipo distinto; `55P03` = `lock_timeout` de 2 s agotado (conflicto transitorio mapeado por el CLI; reintenta con menos actividad); `AM109` = los totales desde `journal_postings` superan `bigint` (no se repara; investiga datos corruptos).
6. Revisa `amuniva.ledger_balance_repairs` filtrando por `run_id` o `space_id` (como `app_migrator`): cada fila guarda cuenta, totales anteriores y nuevos, y el instante. Las reparaciones son append-only.
7. Repite `task ops:ledger-verify` hasta obtener `mismatched_accounts = 0` y `missing_balance_rows = 0`, y vuelve a revisar la causa raíz antes de cerrar el incidente.

La función `rebuild_ledger_balances(p_space_id, p_dry_run)` exige un espacio personal concreto (`NULL` devuelve `22004`); el modo global es exclusivo del comando, que itera espacios y agrupa los conteos (`spaces_processed`, `accounts_checked`, `accounts_repaired`) con el `run_id` de la ejecución. En dry-run `accounts_repaired` indica cuentas que se repararían, sin escribir.

## Apartados de metas (ADR-051 y ADR-057)

Los aportes, retiros y usos vigentes se compensan por meta y cuenta. Ese neto nunca queda por debajo de cero. El saldo contable y el presupuesto se calculan sin esos registros. El disponible de una cuenta resulta de restar la suma de sus apartados al saldo, y puede quedar negativo si después se contabiliza un gasto. La lectura usa aritmética decimal exacta para representar también el caso extremo en que esa diferencia exceda el rango de BIGINT. El bloqueo de la cuenta serializa el control de fondos, las escrituras de apartados y el archivo con la contabilización. El bloqueo de la meta protege su progreso y evita archivarla mientras tenga apartados.

Un uso vincula un único gasto personal con el importe liberado del apartado vigente. El gasto entra al libro y al presupuesto por el importe total. La baja del apartado coincide con el incremento del importe usado. Los agregados se calculan con aritmética exacta y la conversión a BIGINT exige que el total representable esté en rango. Los bloqueos se toman en orden meta, cuenta y libro.

La reversión del gasto y el reapartado comparten una transacción. El saldo posterior al contraasiento debe cubrir la suma de apartados vigentes y el importe que se restaura. Con una cuenta o meta archivada, falta de fondos o un fallo de contabilización, la operación deja intactos el libro y el uso. El historial conserva los importes originales y la referencia que vincula el uso con el gasto revertido.

### Saldos compartidos por pareja (ADR-052)

La lectura suma las partes aceptadas de gastos confirmados a favor de quien financió el gasto y a cargo de la contraparte. Compensa ambas direcciones en aritmética exacta y PostgreSQL comprueba el rango de `BIGINT` al convertir el neto. El cálculo usa exclusivamente snapshots compartidos y la membresía del solicitante.

Los pagos EP-09 registran asientos de transferencia y conservan las aplicaciones a las partes como evidencia de la reserva. La compensación cruzada cancela Por cobrar y Por pagar por igual dentro de cada libro. La diferencia de exigibilidad de las partes y los pagos emitidos en tránsito son las partidas de conciliación del ADR-053.

La salida y el archivo del hogar carecen de efecto contable. Las obligaciones propias se siguen conciliando con los mismos hechos compartidos, incluso después de revocar el acceso al hogar.

El perdón debita el gasto propio del titular del adelanto y acredita su Por cobrar. La confirmación personal revierte el asiento de gasto y Por pagar del participante. La diferencia de exigibilidad del ADR-053 conserva el importe pendiente de reversión hasta esa confirmación.

El cierre administrativo conserva el efecto contable que ya existe. Para una anulación interrumpida, la conciliación mantiene el saldo de las partidas personales aún sin reversión en la diferencia de exigibilidad.

Los ajustes de gastos liquidados conservan los asientos originales. El signo del delta determina la dirección de la obligación. El cobro adicional aumenta gasto y Por cobrar para el pagador según el reparto. La devolución reduce gasto y genera Por pagar por los importes que el pagador debe distribuir. Los participantes registran su efecto al aceptar. El asiento se concilia dentro del espacio de su titular y el presupuesto incluye el crédito al gasto como consumo negativo.

## Metas comunes (ADR-074)

Por lote vigente, apartado = aporte − retirado − liberado por uso. Libre para otro uso = apartado − comprometido. Al salir ambos quedan en cero. El progreso suma apartados y usos USED, sin sumar dos veces los compromisos. Una disputa no admite más aceptaciones. El primer rechazo cancela todos los HELD de ese gasto bajo el bloqueo del hogar. Cada reserva vuelve a estar libre dentro de la meta sin asiento, incluso tras la salida del pagador o con reembolsos aplicados. Las partes USED y sus asientos se conservan. Un uso revertido conserva la liberación original. Los apartados no generan partidas ni consumo. Para USD 1 000 aportados 600/400, si paga la primera persona, debita 600 a gasto y 400 a Por cobrar y acredita 1 000 al fondeo. Al aceptar, la segunda debita 400 a gasto y acredita 400 a Por pagar. Los presupuestos leen las mismas proyecciones de EP-08. La liquidación no suma gasto.

## Vista de eventos personales (ADR-059)

La asignación explícita afecta únicamente a planificación. El principal de un préstamo, el pago de tarjeta y la financiación de terceros no generan consumo. El detalle conserva los gastos revertidos con aporte cero. Un gasto en un evento sigue contando íntegramente según ADR-034 en el mes de la compra. Nunca se suman ambas vistas para producir un total contable.
