# QA, validación y definición de terminado

## Estrategia de testing

- Unit (`go test`): cálculos int64 con desbordamiento, redondeo, asignación de porcentajes/importes, reglas de tipo contable, fechas.
- Integración PG19 (servicio `postgres_test` de Docker Compose): migraciones vacías, FKs compuestas, constraints, triggers diferidos, reversión, idempotencia, carreras de transacción.
- Seguridad: acceso cruzado por IDs, membresías inactivas, recursos compartidos y salida de hogar.
- API: DTOs, status codes, headers, paginación, errores y replay.
- Frontend: Vitest + Testing Library para componentes y lógica de formularios (importes como string, nunca `number`).
- End-to-end (Playwright): caso individual + hogar, importes y reportes verificables.
- Operación: backup+restore, rollback de despliegue, migraciones desde versión previa, alerta ante errores.

## Matriz de aislamiento de hogares (AMU-057/058)

Las rutas de la tabla son relativas a `/api/v1/spaces/{spaceId}`. El inventario ejecutable completo está en [route_privacy_test.go](../backend/cmd/api/route_privacy_test.go). Al agregar una operación registra su ámbito público, de sesión, personal, de hogar o de ambos espacios. El test compara el inventario con el router y el requisito de cookie de OpenAPI. En cada ruta protegida exige 401, `UNAUTHENTICATED` y `no-store` sin cookie. La matriz de integración de hogares comprueba el aislamiento entre usuarios autenticados. Las rutas de sesión requieren además pruebas de la autorización de cada recurso.

| Alcance | Métodos y rutas |
|---|---|
| Ambos | `GET` del espacio |
| HOUSEHOLD | `PATCH` del espacio (ADMIN) |
| HOUSEHOLD | `GET /members` |
| PERSONAL | `GET /shared-expense-activity`, `GET /shared-expense-activity/{expenseId}/funding` |
| HOUSEHOLD | `POST /shared-expenses/{expenseId}/replacements` |
| HOUSEHOLD | `GET/PUT /shared-expenses/default-split` |
| HOUSEHOLD | `GET /shared-expenses/contributions` |
| HOUSEHOLD | `GET/POST /shared-expenses`, `GET /shared-expenses/{expenseId}`, `POST /shared-expenses/{expenseId}/commands` |
| HOUSEHOLD | `PATCH/DELETE /members/{memberId}` |
| PERSONAL | `GET /categories` |
| PERSONAL | `GET/POST /accounts` |
| PERSONAL | `GET/PATCH /accounts/{accountId}` |
| PERSONAL | `POST /accounts/{accountId}/opening-balance-correction` |
| PERSONAL | `POST /accounts/{accountId}/balance-adjustment` |
| PERSONAL | `POST /accounts/{accountId}/archive` |
| PERSONAL | `POST /accounts/{accountId}/reactivate` |
| PERSONAL | `GET/POST /accounts/{accountId}/installment-purchases` |
| PERSONAL | `GET/PATCH /accounts/{accountId}/loan` |
| PERSONAL | `GET /accounts/{accountId}/loan/suggestion` |
| PERSONAL | `GET /accounts/{accountId}/loan/schedule` |
| PERSONAL | `POST /accounts/{accountId}/loan/payments` |
| PERSONAL | `POST /accounts/{accountId}/loan/disbursements` |
| PERSONAL | `GET/PATCH /accounts/{accountId}/receivable` |
| PERSONAL | `POST /accounts/{accountId}/receivable/collections` |
| PERSONAL | `POST /accounts/{accountId}/receivable/lendings` |
| PERSONAL | `GET/POST /transactions` |
| PERSONAL | `GET/PATCH /transactions/{transactionId}` |
| PERSONAL | `POST /transactions/{transactionId}/reversal` |
| HOUSEHOLD | `GET/POST /household-budgets`, `GET/PATCH/DELETE /household-budgets/{budgetId}` |
| HOUSEHOLD | `PUT/DELETE /household-budgets/{budgetId}/allocations/{categoryId}`, `PUT /household-budgets/{budgetId}/expenses/{expenseId}` |
| PERSONAL/HOUSEHOLD | `GET/POST /event-budgets`, `GET/PUT/DELETE /event-budgets/{budgetId}` |
| PERSONAL/HOUSEHOLD | `GET /event-budgets/{budgetId}/movements`, `PUT/DELETE /event-budgets/{budgetId}/movements/{transactionId}` |
| PERSONAL | `GET/POST /budgets` |
| PERSONAL | `GET/PATCH/DELETE /budgets/{budgetId}` |
| PERSONAL | `PUT/DELETE /budgets/{budgetId}/allocations/{categoryId}` |
| PERSONAL | `GET/POST /obligations` |
| PERSONAL | `GET/PATCH/DELETE /obligations/{obligationId}` |
| PERSONAL | `GET /obligation-occurrences` |
| PERSONAL | `PATCH /obligation-occurrences/{occurrenceId}` |
| PERSONAL | `POST/DELETE /obligation-occurrences/{occurrenceId}/link` |
| PERSONAL | `POST /obligation-occurrences/{occurrenceId}/pay` |
| PERSONAL | `POST /obligation-occurrences/{occurrenceId}/loan-payment` |
| PERSONAL | `POST /obligation-occurrences/{occurrenceId}/card-payment` |
| PERSONAL | `POST/DELETE /obligation-occurrences/{occurrenceId}/skip` |
| PERSONAL | `GET /reminders` |
| PERSONAL | `POST /reminders/{occurrenceId}/dismiss` |
| PERSONAL | `POST /reminders/{occurrenceId}/snooze` |
| PERSONAL | `GET/POST /goals` |
| PERSONAL | `GET/PATCH /goals/{goalId}` |
| PERSONAL | `GET/POST /goals/{goalId}/contributions` |
| PERSONAL | `POST /goals/{goalId}/contributions/{contributionId}/void` |
| HOUSEHOLD | `GET/POST /invitations` |
| HOUSEHOLD | `DELETE /invitations/{invitationId}` |
| HOUSEHOLD | `POST /invitations/{invitationId}/resend` |

`GET /api/v1/me/shared-expense-inbox` tiene cobertura separada para validar que cada tarea se limite al titular y que un retiro bloquee su lectura.

Las operaciones personales requieren al titular activo. En el hogar, los integrantes activos pueden leer el detalle y listar integrantes. Renombrar, cambiar roles, retirar integrantes y gestionar invitaciones (incluido su listado) requieren ADMIN. El resumen personal usa las lecturas de la tabla. Dashboard y exportaciones carecen de rutas registradas en este contrato.

El caso de integración coteja la matriz con OpenAPI y comprueba en PostgreSQL 19 los 404 uniformes, los roles del hogar, el retiro, el IDOR de recursos hijos sin escrituras y la independencia de los datos personales usados por el resumen.
El retiro en esta matriz se comprueba de forma secuencial antes y después del commit. Las carreras reales se prueban en `households_integration_test.go`.

`TestHouseholdBudget*` comprueba en PG19 el acceso de ADMIN y MEMBER, el rechazo cruzado de hogares y espacios personales, el retiro, la copia idempotente, la auditoría y dos escrituras con la misma versión. Comprueba además la atribución del pago completo, el aislamiento del consumo personal, anulaciones, reembolsos, devoluciones y la suma de los aportes por categoría y mes. Vitest verifica privacidad de importes y recarga sin sobrescritura. Chromium prueba la creación, la asignación y un conflicto real bajo la CSP.

Las seis rutas de seguridad de `/api/v1/me` son de sesión. Las pruebas
`TestAccountSecurity*` cubren el rechazo de una revocación ajena, el efecto
inmediato en middleware, las cuotas por cuenta e IP, la reautenticación y el
bloqueo compartido, los enlaces ajenos o caducados, el consumo único, la
carrera por el correo, los avisos y los reintentos idempotentes. El inventario
de privilegios exige que solo el worker ejecute las dos funciones de entrega.

## Verificación del frontend AMU-049 y AMU-050

| Pantalla o sección | Carga | Sin datos | Error recuperable |
|---|---|---|---|
| Resumen · saldos | Esqueleto anunciado | Acceso a Cuentas | Reintento de saldos |
| Resumen · presupuesto | Carga del mes y su detalle | Sin presupuesto, acceso a Presupuestos | Reintento del mes o detalle |
| Resumen · próximos pagos | Carga de vencimientos y sus nombres | Sin pagos en 90 días, acceso a Pagos | Reintentos de vencimientos, nombres y recordatorios |
| Resumen · meta destacada / movimientos recientes | Carga por sección | Crear una meta / registrar movimiento | Reintento por sección |
| Resumen · perfil | Carga de sesión y perfil | El perfil autenticado presenta sus datos | Reintento del perfil y acceso a inicio de sesión |
| Cuentas y detalle · cuotas, préstamo, por cobrar | Carga de lista, ficha, cuotas o calendario | Crear primera cuenta, volver a activas o ver el estado de cuotas | Reintento local; enlace a la lista si la cuenta del enlace directo falta o está fuera de alcance |
| Actividad y alta de movimiento | Carga del historial, cuenta y categorías | Registrar movimiento o ir a Cuentas | Reintentos de historial, datos auxiliares o envío |
| Presupuestos | Carga del mes y sus categorías | Crear presupuesto del mes o copiar el anterior | Reintento por consulta; si el detalle caducó, actualizar primero el mes |
| Pagos, obligaciones y recordatorios | Carga separada del resumen, listas y diálogos | Crear la primera obligación o ajustar filtros | Reintento local de la consulta fallida |
| Metas, detalle y aportes | Carga de metas y aportes | Crear meta, volver a activas o registrar aporte desde la ficha | Reintento local; enlace a la lista para una meta ausente o fuera de alcance |
| Perfil y páginas públicas | Carga del perfil, consulta de sesión o indicador durante el envío | Formulario inicial, confirmación o ayuda para solicitar otro enlace | Mensaje de formulario y posibilidad de reintento |

Las consultas usan los mismos estados en ES y EN. La red, los 5xx y los conflictos tienen mensajes de recuperación. En los enlaces directos de cuentas y metas, 403 y 404 llevan a «Página no encontrada» con un enlace a la lista. Otras consultas diferencian permisos y ausencia de datos. El manejador central de 401 vuelve al inicio de sesión y limpia la caché privada. Las respuestas 429 y 503 con `Retry-After` en segundos deshabilitan el reintento durante la espera. Los mensajes usan traducciones locales y omiten cuerpos de error e identificadores internos.

- [x] Chromium con API simulada y movimiento reducido. Se recorrieron 16 rutas a 320, 375, 768 y 1280 px, y con zoom del navegador al 200 %. Se comprobó un encabezado principal por ruta y el reflujo sin desplazamiento horizontal de página.
- [x] Teclado. Se comprobó el salto al contenido, el foco al navegar, el ciclo de Tab y Mayús+Tab en diálogos, Escape, el retorno del foco y el menú «Más acciones». Las tablas anchas conservan su estructura con desplazamiento interno accesible por teclado.
- [x] Contraste. Las pruebas cubren texto atenuado, éxito, error, bordes de controles, indicador de foco y skins compartidas de avatar y tarjeta. La fila de pago seleccionada usa tinta para que sus metadatos mantengan contraste sobre salvia.
- [ ] Auditoría con NVDA o VoiceOver, verificación táctil en dispositivos reales y recorrido de todas las escrituras con teclado y una API real.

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

Para EP-08, FIN-011 cubre la suma de asignaciones y financiación y FIN-016 cubre la anulación previa a la liquidación con confirmación por titular. El reembolso de FIN-012 y los casos de ajuste tras liquidación de FIN-016 corresponden a EP-09. Las pruebas de EP-08 fuerzan el orden de los comandos en dos sesiones PostgreSQL y verifican aceptación duplicada, aceptación contra anulación, confirmación del pagador contra anulación, retiro y provisión única de las cuentas del hogar. La financiación con tarjeta acredita el pasivo y deja el consumo propio separado del importe adelantado.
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

## Gestión de hogares (AMU-051/054/056)

En PostgreSQL 19, `TestHouseholdRoutesAndPermissions` verifica el alta y el replay idempotente, accesos cruzados y roles, revocación inmediata, proyección pública del listado y auditoría. `TestHouseholdConcurrentCreation` exige exactamente un alta para el mismo actor. `TestHouseholdConcurrentAdminDemotions` exige conservar un ADMIN activo después de dos cambios simultáneos. `TestHouseholdCapacityAndLockPrivileges` verifica el límite de seis integrantes activos y los permisos del bloqueo. En web se prueban el alta con reintento, el renombrado, los roles y la confirmación de retiro.

Las invitaciones (AMU-052/053) agregan `TestHouseholdInvitation*` sobre PostgreSQL 19 real: solo hash de token tras la emisión del worker, 404 uniforme para token inválido/vencido/usado/de otro correo, 403 para correo sin verificar, 403/404 por rol y hogar ajeno, capacidad con pendientes, reenvío con `REVOKED`/`EXPIRED` + nueva invitación, enfriamiento y límite horario con 429, reactivación de membresía, conflicto de integrante activo y de otro hogar, auditoría y logs sin PII, privilegios sin debilitar grants y concurrencia con barrera (doble aceptación, aceptar contra revocar y dos aceptaciones por el último cupo). En web se prueban la invitación por correo, cupos, reenvío con 429, revocación, lista de invitaciones del invitado y la página de aceptación desde el enlace.

## Integración continua (CI)

El [workflow](../.github/workflows/ci.yml) se ejecuta en cada PR hacia `main` y cada push a `main`. El token tiene `contents: read`. Las acciones están fijadas por SHA, Go y sus herramientas por los módulos del backend, Node por `.nvmrc` y pnpm por `package.json`. Un push nuevo en la misma PR cancela la ejecución anterior.

| Job | Qué ejecuta |
|---|---|
| `backend` | `gofmt -l`, `task check` (build, vet, golangci-lint con etiqueta integration y pruebas unitarias con detector de carreras), `task sqlc:diff` y `task vulncheck`. |
| `database` | `task env:init`, `task db:reset-test --yes` en el runner desechable con PG19 fijado por digest, `task db:test-migrations` (compara los esquemas tras up, down a cero y up), `task test:db` y `task db:check-logs-test`. |
| `contract` | Validación de Compose de producción sin levantarlo, registro de rutas y matriz de privacidad, Redocly, regeneración temporal de `schema.d.ts` con comparación exacta y typecheck del cliente. |
| `frontend` | Instalación congelada, typecheck, lint, RuleTester, Vitest normal y en serie con semilla impresa, build, límites gzip y validación de los Caddyfiles del proxy. Incluye la landing en lint, typecheck, Vitest, build y tamaño. |
| `e2e` | PostgreSQL, goose, API y Caddy en Compose efímero. Playwright en Chromium usa registro sintético, login, Inicio, Cuentas, detalle, regreso y creación de un movimiento. Falla ante errores de consola o de página, violaciones de CSP y hallazgos graves o críticos de axe. |

La landing se prueba en el mismo job `e2e` mediante `pnpm test:landing` contra Caddy con el perfil `landing`. Valida ambos idiomas, coincidencia de secciones y versión con los catálogos legales de la SPA, enlaces, CSP, axe a 320 y 1440 px, caché y 404 sin consumir sesiones. Las pruebas recorren la cabecera móvil con Tab y comprueban que el texto fluya a 320 px y a 1024 px con el texto al 200 %. El job comprueba la ausencia de HSTS en local y arranca la misma imagen con el Compose independiente para exigir exactamente `Strict-Transport-Security: max-age=31536000` en producción. `pnpm size` admite hasta 140 000 bytes para **todo** el sitio, incluidos HTML en ambos idiomas, CSS, errores y metadatos comprimidos con gzip, fuente WOFF2 e imagen PNG a tamaño real. Rechaza cualquier archivo JS.

`task test:db` necesita `jq`. Ejecuta todos los paquetes con `-tags integration -race -count=1`, incluidas las pruebas unitarias y semillas de fuzz. El script comprueba los eventos JSON, falla si se omite cualquier prueba o subprueba y exige pruebas de concurrencia, privacidad y privilegios. Los paquetes sin archivos de test pueden emitir `skip` sin campo `Test`. Los casos de seguridad de funciones comparan propietario, `SECURITY DEFINER`, `search_path` y permisos, incluido `PUBLIC`.

**Decisión propuesta sobre Squawk.** Mantener la prueba sobre PG19 y la revisión de bloqueos en cada migración. Un linter histórico sobre las migraciones de arranque y las funciones SQL requeriría clasificar avisos de operaciones intencionales. Evaluar Squawk solo sobre migraciones nuevas cuando se fijen presupuestos de bloqueo para despliegue. La reversibilidad del esquema de prueba no garantiza migraciones sin bloqueo ni autoriza un down en producción.

### Verificación local del backend

En una copia aislada con proyecto Compose propio y puertos libres, usa los comandos siguientes. `db:reset-test` destruye los datos de la base de pruebas del proyecto seleccionado.

```bash
task check
task sqlc:diff
task vulncheck
task env:init
task db:reset-test --yes
task db:test-migrations
task test:db
task db:check-logs-test
```

### Edición y reaceptación (AMUNI-156)

`TestSharedExpenseEdit*` cubre consentimiento, acceso cruzado, categorías y cuentas propias, cambio de mes y participantes, idempotencia, conciliación y carreras con edición, respuesta, pago y salida. `TestSharedExpenseReplacementConstraints` comprueba permisos, ciclos, unicidad y hogar en PostgreSQL 19. La E2E de smoke usa dos sesiones, worker y Mailpit locales para verificar los correos, una invitación real y axe a mitad de la animación de la tarea y de ambos diálogos. El script de CI configura el origen de Mailpit solo en loopback.

### Verificación local de la web

```bash
pnpm install --frozen-lockfile
pnpm typecheck && pnpm lint && pnpm test:lint
pnpm --filter @amuniva/api-client check
pnpm --filter @amuniva/api-client typecheck
pnpm test
pnpm --filter @amuniva/web test --maxWorkers=1 --sequence.shuffle --sequence.seed=18719
pnpm build && pnpm size
pnpm exec playwright install --only-shell chromium
bash infrastructure/scripts/test-web-stack.sh
```

Para reproducir un fallo de orden sustituye la semilla por el valor del job. Vitest baraja tanto archivos como casos dentro de cada archivo. Las pruebas que miden la primera importación de un módulo necesitan un archivo aislado, como `lazy-profile.test.tsx`. Limpiar las llamadas a un mock conserva la caché del módulo.

### Presupuesto de JavaScript inicial

El presupuesto suma una sola vez el gzip de cada JS del manifiesto Vite alcanzable por imports estáticos desde la entrada y los componentes de la ruta. La referencia de este lote con el lockfile actual es la siguiente.

| Ruta | Referencia (bytes gzip) | Tope | Margen |
| --- | ---: | ---: | ---: |
| `/login` | 163 973 | 165 000 | 1 027 (0,6 %) |
| `/app` | 193 204 | 198 000 | 4 796 (2,4 %) |
| Consola · Inicio | 116 421 | 125 000 | 8 579 (6,9 %) |
| Consola · acceso con QR | 123 272 | 125 000 | 1 728 (1,4 %) |
| Consola · Usuarios | 118 400 | 125 000 | 6 600 (5,3 %) |
| Consola · Soporte | 121 217 | 125 000 | 3 783 (3,0 %) |

Si cambia la división de rutas, actualiza las entradas de [check-bundle.mjs](../tools/check-bundle.mjs). Ante un exceso, ejecuta `pnpm build && pnpm size` en la base y en el cambio con la misma versión de Node y dependencias instaladas con `--frozen-lockfile`. Revisa los imports estáticos y difiere los módulos ajenos a la pantalla. Los índices públicos de features solo exportan símbolos y cargadores, porque el build elimina los índices sin usos. Importa CSS desde el componente propietario. Si el aumento es necesario, documenta el coste y el motivo en el PR y ajusta el tope de la ruta afectada y esta tabla en el mismo cambio.

El SDK de monitoreo se importa en tiempo ocioso solo cuando hay DSN. El E2E verifica las dos sondas y la CSP sin DSN, luego recrea API y proxy con un DSN sintético y un colector HTTPS efímero. Playwright comprueba la CSP, el evento y el 429 al sexto envío aunque se falsifiquen las cabeceras de IP. El colector rechaza cabeceras ajenas a la lista permitida, tanto en el recorrido web como en el privado de la API. Repetir esta prueba al cambiar Caddy.

La prueba `e2e/legal.spec.mjs` requiere el stack desechable de CI. El script registra una cuenta sintética con una contraseña aleatoria y cambia su versión de aceptación solo en esa base. Playwright comprueba que debe renovar para acceder y que conserva las opciones de exportar y cerrar la cuenta. También comprueba el alta explícita, la lectura en diálogo sin perder la ruta ni el estado del formulario, el retorno del foco, las anclas y el cambio de idioma. Axe revisa ambos diálogos, el registro y las páginas públicas. En el registro, el diálogo de Términos y las páginas públicas detiene la animación de entrada a mitad del recorrido.

El script E2E requiere Docker Compose y usa el contenido de `HEAD` en una copia temporal con secretos generados por `init-env.sh`. Reserva los puertos de loopback 18500–18505 y las subredes 172.31.204.0/24 y 172.31.205.0/24. Ejecuta una sola instancia por host. Puedes indicar un Chromium local con `CHROMIUM_PATH`. El script elimina el stack y los volúmenes al salir.

La prueba de consola inicia una sesión web para preparar el hogar y comprobar la revocación. Como todos los navegadores comparten IP y la suite web ya usa los 20 intentos de login de una ventana de 15 minutos, el script recrea solo el proceso de API y espera su disponibilidad entre ambas suites. Se conservan los datos de PostgreSQL y cada suite se ejecuta con los límites reales.

### Reglas automáticas y edición asistida

[ESLint](../eslint.config.mjs) aplica el [plugin local](../tools/eslint-plugin-amuniva/index.mjs) al código de producto web, consola y UI. El máximo es de 600 líneas efectivas y 1500 en pruebas. `legacyCaps` fija topes individuales para ocho módulos de producción y tres suites existentes hasta dividirlos. Las pruebas y utilidades de fixtures pueden simular red, almacenamiento y texto literal. El cliente generado mantiene su propia comprobación de contrato.

Las escrituras tipadas de `apiClient` se definen en `apps/web/src/lib/commands`. El contrato generado exige la cabecera para las operaciones que la declaran. Usa el mismo intento para reintentos de una escritura incierta. Las operaciones que carecen de esa cabecera en el contrato, como actualizar metadatos, conservan su firma. `lib/api.ts` encapsula la sesión y el perfil. Las consultas y sus claves se definen en `lib/queries`. En las consultas usa una importación nombrada de `apiClient`. El plugin bloquea la desestructuración de métodos de escritura y las importaciones dinámicas o de espacio de nombres del cliente fuera de comandos.

El análisis es sintáctico. Reconoce alias de imports nombrados y rutas literales, incluidas plantillas sin interpolación. Revisa manualmente rutas o nombres de métodos calculados, reasignaciones y alias indirectos. Para dinero detecta nombres monetarios en conversiones con `Number`, `+` unario, llamadas a `Math` y operaciones de resta, multiplicación, división, resto y potencia con literales `number`. No deduce el origen de variables con nombres genéricos ni los tipos de ambos operandos en expresiones arbitrarias. Conserva los cálculos en `MinorUnits` y usa literales `bigint` como `100n`.

[Claude Code](../.claude/settings.json) ejecuta `.claude/lint-edited.mjs` después de Edit o Write. Solo revisa el archivo TS o TSX editado dentro del proyecto y entrega los diagnósticos por stderr con código 2. Se omite cuando falta ESLint local. La comprobación completa sigue siendo `pnpm lint`.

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

Los GET de gastos compartidos, su detalle, aportaciones, bandeja y actividad siguen el mismo patrón de los GET de movimientos, metas y cuentas. El limitador por usuario de esas rutas se aplica a mutaciones.

## Apartados de metas (AMUNI-149)

La integración con PostgreSQL prueba aportes concurrentes en metas distintas sobre una cuenta común, retiro contra la cuenta equivocada, archivo de meta y cuenta, rechazo de tarjeta y de cuenta ajena, replay canónico y conflicto al cambiar de cuenta con la misma clave. También comprueba que un gasto posterior se contabiliza y activa el aviso, que el apartado conserva el saldo y que un aporte anterior se puede anular estando archivada la meta. Las pruebas de interfaz cubren selección de cuenta, privacidad, estado sin cuentas, historial anterior y detalle de saldos.

La lectura de saldos por pareja en EP-09 se prueba con deudas cruzadas, partes pendientes, rechazadas y anuladas, y tres integrantes para comprobar que el tercero no recibe el saldo del par. La ruta también se incluye en la matriz de privacidad del hogar.

El ciclo de reembolsos verifica conciliación por titular en tres integrantes después de registrar partes, aceptar, disputar, cancelar y confirmar. Las barreras cubren pagos simultáneos que superarían el neto y dos confirmaciones del mismo pago.

Los escenarios de salida voluntaria y remoción comprueban el 404 con la misma sesión, el bloqueo de partes pendientes y la confirmación de un pago desde la ruta personal. La carrera entre registrar desde el hogar y salir permite el registro solo si precede a la revocación.

El escenario de perdón fuerza la carrera entre el pago y el perdón de una parte, comprueba la exclusión del neto, y confirma la reversión en la bandeja personal después de salir. El consumo del participante se mantiene hasta confirmar.

El escenario de cierre administrativo comprueba ambos estados bloqueados, deniega el cierre a un miembro y a un tercero, conserva intacto el libro del participante durante el cierre y contabiliza un solo contraasiento tras su reincorporación y confirmación.

FIN-016 cubre el bloqueo por aplicaciones, la conciliación de deltas positivos y negativos, el rechazo con una parte aceptada, la reversión coordinada y la carrera entre aceptación de un delta y pago. También comprueba el límite inferior del total y de cada parte.

La matriz de EP-09 compara respuestas a recursos ajenos e inexistentes. Usa centinelas para cuentas, categorías, descripciones y otras referencias privadas. Verifica las rutas personales además de las rutas del hogar, y compara snapshots solo de los hogares, actores y registros derivados del escenario. La matriz de reembolsos recorre las acciones de confirmación, disputa y cancelación como deudor, acreedor y tercero en los cuatro estados persistidos.

El fuzz de devoluciones contrasta el piso por participante con la conciliación e incluye partes pendientes, rechazadas, perdonadas y de exintegrantes en sus semillas. Las pruebas de auditoría comprueban los identificadores de cada transición y la defensa a nivel de base contra la reversión ordinaria de asientos de reembolso y perdón.

Las pruebas del contrato de liquidación comprueban el motivo enumerado, la visibilidad del motivo para ambas partes, las acciones disponibles antes y después de aplicar un pago, y los nombres visibles en saldos, pagos y bandeja tras la salida. Los centinelas verifican que las mismas respuestas excluyan cuentas, notas y datos de terceros.

El piso de los ajustes se verifica también sin consultar la vista de capacidad. La prueba suma las partes aceptadas con su signo y comprueba que las devoluciones reservadas mantengan el resultado no negativo por participante y gasto original. Las pruebas de cierre administrativo enfrentan la confirmación personal con la del hogar y comprueban que solo se contabilice una reversión.

### Ciclo del hogar (AMUNI-157)

`pnpm test:e2e` incluye `household.spec.mjs`. Usa dos sesiones y el enlace de Mailpit para crear un hogar, invitar, compartir un gasto y aceptar una parte. Comprueba los saldos de ambos titulares, el pago y su confirmación, el saldo liquidado y el 404 con la misma sesión tras salir. Axe comprueba también el contraste a mitad de la entrada de listas y diálogos.

## Consola administrativa (ADR-070)

Los scripts raíz de pnpm cubren web y consola. ESLint aplica las reglas de límites de módulos y escrituras a ambas aplicaciones. El hook compartido se encuentra en `packages/query-hooks`. La consola comprueba la entrada estática y cada ruta perezosa con sus dependencias, incluido el generador local de QR en el acceso. El job de contrato compara cada ruta con la cookie de su ámbito.

`TestConsoleFoundation` requiere la base de pruebas PostgreSQL 19 sin asignaciones iniciales. Comprueba el bootstrap, los cinco roles por HTTP, la separación de sesiones, factores y códigos, reuso, recuperación, caducidad, bloqueo, cierre de cuenta, cambio de contraseña, auditoría y las carreras de confirmación y revocación mutua. `TestConsoleOwnerRecovery` prueba la transferencia de emergencia, sus dos eventos CLI, el rechazo de cuentas no elegibles, la separación de privilegios de BD y HTTP, la invalidación de sesiones y desafíos y la carrera de cambio de rol contra el cierre del actor. `TestConsoleRetention` comprueba la ventana de 365 días y los privilegios de mantenimiento.

El script de CI crea dos cuentas sintéticas verificadas en la base desechable y ejecuta el bootstrap real por stdin. `e2e/console.spec.mjs` comprueba en Chromium el alta, los códigos, la gestión de acceso, el historial y la salida. Revisa CSP, desbordamiento y hallazgos de axe graves y críticos, también con el historial en pantalla pequeña.

`TestConsoleSupportPermissions` recorre los cinco roles y los seis POST, sesión USER, Origin, no-store, cambios de rol, auditoría y outbox. `TestConsoleSupportPrivacy` compara las claves JSON con listas cerradas sobre datos sintéticos, prueba correo exacto, UUID, consulta fallida y sin parciales, deniega espacios personales, purga un antiguo integrante y disputa el último cupo de búsqueda. `TestConsoleSupportSuspension` comprueba Owner, autosuspensión, validación de motivo, sesiones de ambos tipos, login, reactivación y carrera con el cierre. `TestConsoleSupportHouseholdLimits` protege el último ADMIN y la capacidad. `TestConsoleSupportHourlyLimit` verifica el límite compartido de reenvío. Ejecutar con PostgreSQL 19 y `task test:db` tras `task db:test-migrations`.

`TestConsoleSupportStaleStatus` fuerza una actualización sin coincidencias y verifica el 404 auditado y las sesiones intactas. `TestConsoleSupportQueryLength` cubre 254 y 255 caracteres en ambos tipos de búsqueda. `TestConsoleSupportOwnerVisibilityAfterRoleChange` comprueba que una degradación entre autorización y lectura no revela la condición de Owner.

Vitest comprueba los permisos efectivos, la protección de Owner, envíos duplicados, ausencia de correo en URL, navegación de hogar, anonimización ES/EN, confirmación y espera por cuota. Chromium recarga `/users`, busca una cuenta, consulta su hogar, cierra sesiones personales, suspende y reactiva en pantalla pequeña y verifica ambos motivos en Auditoría con las comprobaciones de axe y CSP habilitadas.

### Tickets y panel (AMU-091 y AMU-093)

- `TestConsoleTicketPermissions` prueba cada endpoint con los cinco roles, sesión USER, origen cruzado, no-store, filtros, historial y auditoría de éxitos y denegaciones por rol sin contenido libre. `TestConsoleTicketAssignmentRetry` cubre repeticiones, retirada, responsable degradado y ticket inexistente. `TestConsoleTicketAuditRollback` fuerza el fallo de auditoría y comprueba que ni el estado ni la cronología cambien. `TestConsoleTicketSerialization` enfrenta dos cambios de estado y revalida una autorización obtenida antes de degradar al actor. `TestConsoleTicketPagesAndQuota` recorre las dos páginas de listado e historial y verifica el 429 con espera.
- `TestConsoleTicketLifecycle` comprueba longitudes, referencias, espacio personal rechazado, cuenta cerrada y anonimizada, transiciones, caducidad y borrado del contenido por el worker. `TestTicketHistoryPrivileges`, DBT-002 y DBT-007 cubren inmutabilidad, permisos por columna, funciones y FK. `TestExportInventory` mantiene las dos exclusiones de ADR-068.
- `TestConsoleOperations` verifica las claves de agregados y semanas, datos sintéticos, ausencia de identificadores y texto privado, entregas, purgas, exportaciones y reutilización del resultado entre roles. `TestOperationsCache` usa reloj virtual para validar concurrencia, aislamiento de la serie semanal, caducidad y reintento tras error. Una sesión USER y un actor cuyo rol cambió siguen sin acceso con la caché llena. Ejecutar `task db:test-migrations` y `task test:db` en PostgreSQL 19 desechable.
- Vitest cubre el panel de Viewer y la denegación de Soporte, el comentario de Billing, doble envío, espera y cambio de idioma. Chromium comprueba la serie semanal y recorre creación, asignación, nota, ambas fichas, resolución, cierre, filtros y auditoría. Mantener el inicio de sesión de consola en la tanda existente, sin sumar logins web.

- En PostgreSQL 19, `TestConsoleExperiencePermissions` cubre los cinco roles, sesión USER y pérdida de rol para todas las lecturas afectadas. `TestConsoleTicketStaff` verifica elegibilidad, alias por sesión y retirada de correos. `TestConsoleFilteredBetaCursor` intercala estados entre páginas y `TestConsoleBetaProgress` cubre límites temporales, cancelación, deduplicación, verificación y cierre.
- Vitest contrasta 899 y 900 segundos de espera, los enlaces por permiso, rutas directas, filtros inválidos y ausencia de búsquedas automáticas. Chromium verifica la recarga por Caddy, Atrás, menú a 360 px, Escape, foco y confirmación de cancelación en el recorrido de consola existente. `pnpm size` incluye panel y administración diferidos con el mismo máximo de 125 000 B gzip por ruta.

## Planes por espacio (ADR-071)

Las pruebas de integración TestPlan* y TestConsolePlan* comprueban límites, privilegios de base, reintentos, carreras, vencimiento, errores de serialización y preservación del libro. Cubren la recuperación tras suspensión con el cupo ocupado, la exclusión de invitaciones pendientes para MEMBER y su cómputo para ADMIN en ambos modos, la respuesta opaca en ambos topes y la auditoría de operaciones propias de Owner y denegaciones a Admin. TestConsolePlanDatabaseCheck fuerza rechazos reales de PostgreSQL y comprueba que solo la restricción de vencimiento produce un error de validación. TestConsolePlanInvalidSelfReason comprueba la clasificación de acciones propias rechazadas. TestConsolePlanSerializationFailure verifica el registro del error sin contenido privado. TestHouseholdPrivacyMatrix incluye la ruta de plan. Vitest comprueba las etiquetas por rol y que una carga pendiente o una recarga fallida no muestre el máximo estructural con límites comerciales activos. TestExportInventory y TestExportData cubren la portabilidad personal y TestConsoleSupportPrivacy verifica la purga. La prueba de consola de la suite web concede y revoca Plus en ambas fichas con la sesión existente.

## Eventos del hogar (AMUNI-168)

La integración sobre PostgreSQL 19 comprueba las FK por hogar, privilegios exactos, reintentos y versiones, límites independientes, traslados, pendientes, rechazo, disputa, reemplazo, ajustes, anulación, exportación, purga y archivo al cerrar. Ejecutar `TestHouseholdEventLockOrder` con el detector de carreras. En cada ronda coinciden registro, asignación, archivo, eliminación, anulación y salida. Ningún bloqueo debe terminar en error del servidor. La matriz de privacidad incluye las ocho rutas y prueba la revocación.

El recorrido web reutiliza las dos sesiones del hogar. Comprueba la fecha única, la asignación al registrar, el pagador visible, el foco tras quitar y reasignar y el ancho de 360 px. Esperar las animaciones finitas antes de medir contraste y conservar las comprobaciones explícitas a mitad de la transición. `AMUNIVA_EVENT_SCREENSHOTS` permite guardar fuera del repositorio la lista, el detalle y el registro en español y los planes de la landing en ES/EN, a 360 y 1440 px.

## Plus prepago (ADR-078)

- Con PostgreSQL 19 migrar desde vacío y desde 00080, probar Down sin datos y comprobar el rechazo una vez registrada una compra. Regenerar sqlc y el cliente OpenAPI y revisar las diferencias. Ejecutar `test-integration.sh` con las URL de roles de prueba. Las pruebas `TestPlus` del paquete API requieren la etiqueta `integration` y admiten `-race`.
- El servidor HTTP local simula aceptación seguida de error, recuperación por referencia, webhook, retorno y conciliación concurrentes. Se comprueban duplicados, importes, modos, permisos, privacidad, vencimientos, regalo, años bisiestos, gracia, dos pagadores y cambios de hogar. Las pruebas de adaptador cubren renovación de token, respuestas de error, límites de enteros y URL de destino. Se verifica exportación y purga también con compra.
- En la base de integración local, `EXPLAIN (ANALYZE, BUFFERS)` como `app_runtime` para un hogar cubierto mostró `plus_by_buyer`, `plus_one_period` y `plus_refunds_pkey` (0,544 ms incluida la búsqueda del hogar). El agregado filtrado por `manual_grant_id IS NOT NULL` usó `plan_grants_current` sin consultar pagos (0,145 ms). Son mediciones de una muestra pequeña. Repetir con volumen representativo antes de aumentar tráfico.
- `infrastructure/scripts/test-web-stack.sh` mantiene el cobro apagado para las pruebas previas, reutiliza en un archivo efímero la sesión de aceptación legal y habilita un simulador Go local para `e2e/plus.spec.mjs`. Una sola prueba a 375 px elige doce meses y verifica retorno sin webhook, limpieza de URL, historial, plan efectivo y accesibilidad. Una segunda compra en la misma prueba confirma por webhook a través de Caddy, con 400 para un cuerpo alterado y 202 para el original firmado. No guardar ni publicar el estado de sesión como artefacto. No usar credenciales externas. Mantener los presupuestos de 165000 bytes gzip en login y 198000 en app.
- Para validar con el comercio, distinguir las pruebas locales de los pendientes externos del documento 10. No usar el sandbox como prueba de que un enlace solo permite una aprobación.

### Atención de pagos de Plus (AMU-089)

- Probar 00082 desde vacío y con compras en 00081. Verificar Down sin actividad y rechazo cuando quedan eventos o devoluciones. `TestConsolePayment*` cubre sesión, roles en HTTP y PostgreSQL, autogestión, búsqueda exacta, cursor, revisión, plazo, disociación, gracia, carreras, ajustes, exportación, historial y avisos. `TestSchemaGrants` y `TestSchemaRoutineAndSequenceGrants` mantienen las listas explícitas de permisos.
- Vitest comprueba la navegación desde Usuarios, visibilidad según rol, privacidad de importes, ambas confirmaciones, su reinicio al cambiar de motivo, reintento, doble envío, retorno con filtros y cursor e invalidación de ficha y panel. En PostgreSQL se comprueban las filas tras la purga, los bloqueos con otra conexión, los límites de 168 y 72 horas y la reactivación de avisos descartados sin repetir los enviados. El recorrido Chromium de consola arranca con ventas desactivadas, dos compras sintéticas y un duplicado. Desde el panel abre la revisión, recarga el detalle de una compra válida y registra una devolución con desplazamiento del período siguiente. El simulador del recorrido web usa únicamente loopback en el puerto 24729.
