# QA, validación y definición de terminado

## Estrategia de testing

- Unit (`go test`): cálculos int64 con desbordamiento, redondeo, asignación de porcentajes/importes, reglas de tipo contable, fechas.
- Integración PG19 (servicio `postgres_test` de Docker Compose): migraciones vacías, FKs compuestas, constraints, triggers diferidos, reversión, idempotencia, carreras de transacción.
- Seguridad: acceso cruzado por IDs, membresías inactivas, recursos compartidos y salida de hogar.
- API: DTOs, status codes, headers, paginación, errores y replay.
- Frontend: Vitest + Testing Library para componentes y lógica de formularios (importes como string, nunca `number`).
- End-to-end (Playwright): caso individual + hogar, importes y reportes verificables.
- Operación: backup+restore, rollback de despliegue, migraciones desde versión previa, alerta ante errores.

## Suite mínima financiera

| Código | Caso | Resultado esperado |
|---|---|---|
| FIN-001 | Ingreso 500 USD | Activo +500, ingreso +500 |
| FIN-002 | Egreso 80 USD | Activo -80, gasto +80 |
| FIN-003 | Transferencia 200 USD | Suma activos conservada, sin ingreso/egreso |
| FIN-004 | Compra TC 150 USD | Pasivo +150, gasto +150 |
| FIN-005 | Pago TC 150 USD | Pasivo -150, banco -150, gasto no aumenta |
| FIN-006 | Partidas desbalanceadas | COMMIT rechazado |
| FIN-007 | Fallo a mitad de asiento | Rollback completo |
| FIN-008 | Dos POST simultáneos misma idem | Un asiento |
| FIN-009 | Misma idem y payload diferente | 409 |
| FIN-010 | Reversión exacta | Efecto neto neutralizado; historial preservado |
| FIN-011 | Allocation compartida | Suma == total exacto |
| FIN-012 | Reembolso | No crea gasto de consumo |
| FIN-013 | IDOR | No filtra saldo privado |
| FIN-014 | Operaciones concurrentes | Invariantes contables se sostienen |
| FIN-015 | Rebuild snapshot | Mismo saldo que ledger |
| FIN-016 | Corrección tras liquidación | Flujo controlado; no UPDATE silencioso |
| FIN-017 | Cross-space posting | FK/servicio rechaza |
| FIN-018 | Cross-currency posting | FK/servicio rechaza |
| FIN-019 | Insert posterior al posteo | Rechazado |
| FIN-020 | Miembro LEFT/REMOVED | Acceso revocado |

## Suite mínima de base de datos

Se ejecuta contra PostgreSQL 19 real en el servicio `postgres_test` de Docker Compose, como `app_runtime` salvo indicación expresa. Las pruebas concurrentes usan conexiones `pgx` separadas en `READ COMMITTED`.

| Código | Caso | Resultado esperado |
|---|---|---|
| DBT-001 | Migraciones `up → down a 0 → up` desde base vacía | Sin errores; esquema final idéntico (`pg_dump --schema-only`) |
| DBT-002 | Matriz de privilegios real vs. esperada (tablas y funciones) | Iguales; ninguna función ejecutable por `PUBLIC` |
| DBT-003 | `app_runtime` intenta `INSERT/UPDATE/DELETE` directo en `journal_entries`/`journal_postings`/`ledger_account_balances` | Permiso denegado |
| DBT-004 | `ledger_account` con `space_id` de un hogar | FK rechaza (ADR-021) |
| DBT-005 | Tarjeta de crédito apuntando a ledger ASSET; `households` sobre espacio PERSONAL | FK/CHECK rechaza |
| DBT-006 | Carga concurrente de asientos sobre las mismas cuentas | `ledger_account_balances` = `SUM` de postings; sin deadlocks |
| DBT-007 | Cada FK tiene índice de soporte | Consulta de catálogo sin resultados pendientes (o excepción documentada) |
| DBT-008 | Token de sesión/correo consumido dos veces en paralelo | Solo un consumo tiene éxito |
| DBT-009 | Importe fuera de tope (0, negativo, > 10¹⁴) | CHECK rechaza |

## Definition of Done universal

- [ ] Aceptación demostrable de la historia.
- [ ] Validación de entrada y permisos aplicados en backend (Go).
- [ ] `go vet` + `golangci-lint` + `go test -race` relevantes ejecutados (y typecheck/lint/tests en frontend si aplica).
- [ ] Migración goose, `sqlc` regenerado sin diferencias y prueba de base vacía cuando cambia esquema; grants explícitos de cada tabla nueva y matriz de privilegios (DBT-002) actualizada.
- [ ] Pruebas de concurrencia e idempotencia cuando toca dinero.
- [ ] Textos de UI, errores y correos disponibles en ES y EN.
- [ ] Respuestas de error seguras; cero secretos/datos sensibles en logs.
- [ ] Documentación y ADR actualizados.
- [ ] Evidencia en comentario de issue/PR (comandos, resultado, limitaciones).
- [ ] Revisada seguridad de accesos entre espacios.

## Puertas de calidad

**Antes de beta individual:** FIN-001 a 010 y 013-019 verdes, DBT-001 a 009 verdes, sesiones/privacidad demostradas.  
**Antes de beta hogares:** FIN-011,012,016,020 verdes + ejercicios de salida de hogar.  
**Antes de lanzamiento:** restauración exitosa, pruebas de carga, cobros/cancelaciones, WCAG 2.2 AA, ES/EN, documentación legal revisada.

## Integración continua (CI)

El workflow [`.github/workflows/ci.yml`](../.github/workflows/ci.yml) se ejecuta en cada PR hacia `main` y en cada push a `main`. El token del workflow es de solo lectura (`contents: read`); las acciones de terceros (`actions/checkout`, `actions/setup-go`) están fijadas por SHA de commit y el resto de herramientas (`task`, `sqlc`, `golangci-lint`, `govulncheck`…) salen de `backend/tools/go.mod`, sin instaladores adicionales. Un push nuevo sobre una PR cancela la ejecución anterior.

| Job (check requerido) | Qué ejecuta |
|---|---|
| `backend` | `gofmt -l` sin resultados, `task check` (build, vet, golangci-lint y tests unitarios `-race`), `task sqlc:diff` y `task vulncheck` (`govulncheck`) |
| `database` | `task env:init` (contraseñas desechables generadas en el runner, nunca impresas), `task db:reset-test --yes` (PG19 fijado por digest en `compose.yaml`), `task db:test-migrations` (DBT-001), `task test:db` (integración `-race`, DBT-007 y concurrencia) y `task db:check-logs-test` |

Cada job declara `timeout-minutes` y usa la versión de Go de `backend/go.mod`. El typecheck, lint y tests del frontend se incorporan al workflow con AMU-002.

Reproducción local (mismos comandos que la CI):

```bash
task check
task sqlc:diff
task vulncheck
task env:init              # solo la primera vez
task db:reset-test --yes
task db:test-migrations
task test:db
task db:check-logs-test
```

Un fallo deliberado (test roto, `sqlc` desactualizado, `gofmt` pendiente o migración que no vuelve a subir) deja el PR en rojo.

## Checklist DB-10 — Auditoría del esquema del núcleo (2026-12-08)

Informe completo con evidencia en [`12-auditoria-esquema-nucleo.md`](12-auditoria-esquema-nucleo.md). Resumen del estado:

- [x] Normalización revisada (identidad, espacios, ledger, cuentas, movimientos, categorías, idempotencia, outbox): sin denormalizaciones accidentales; las intencionales están documentadas y protegidas por AM001.
- [x] Migraciones desde base vacía `up → down a 0 → up` (DBT-001) con esquema idéntico (`pg_dump --schema-only`).
- [x] Matriz de roles/privilegios volcada del catálogo y comparada con docs/03 y DBT-002 (tablas, columnas, funciones, secuencias, schema, base, default privileges, PUBLIC).
- [x] Inventario de 35 FK / CHECKs / UNIQUEs / 32 triggers (AM001/AM002/AM003), incluido el constraint trigger diferido de balance; nada documentado falta.
- [x] DBT-007 automatizado: `TestForeignKeySupportingIndexes` — 35/35 FK con índice de soporte; 4 sobre índices parciales `IS NOT NULL` justificados en la prueba; lista de excepciones vacía.
- [x] `task check`, `task sqlc:diff` y `task test:db` (×2) verdes; mapeo DBT-001..009 y FIN-001..010, 013..019 (capa DB) con evidencia en el informe.
- [x] Datos sintéticos + `EXPLAIN (ANALYZE, BUFFERS)` de las consultas principales (`task db:synthetic` / `task db:explain`, solo `postgres_test`): 160.000 movimientos generados **a través de la fachada**, sin desactivar triggers.
- [x] Hallazgos registrados con severidad y recomendación (ninguno crítico/alto); problemas abiertos y limitaciones (datos sintéticos, no QA de producción) explícitos en el informe.

Herramientas nuevas reutilizables: `infrastructure/scripts/db-synthetic.{sh,sql}` y `infrastructure/scripts/db-explain.{sh,sql}` con guardas que rechazan cualquier URL que no sea `postgres_test`.
