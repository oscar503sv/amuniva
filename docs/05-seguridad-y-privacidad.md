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

## Autenticación propia (ADR-008)

Al no usar un proveedor externo, estos controles son responsabilidad del código y requieren revisión de seguridad independiente antes de la beta:

- **Sesiones opacas:** token aleatorio de 32 bytes (`crypto/rand`) en cookie `HttpOnly; Secure; SameSite=Lax; Path=/`; en PG solo se guarda su hash (SHA-256), con expiración absoluta e inactividad, revocación individual y "cerrar todas". Rotar el token al iniciar sesión y al elevar privilegios.
- **Requisito de la historia de autenticación.** La validación de cada sesión debe comprobar también `users.status = 'ACTIVE'`. Suspender o cerrar una cuenta debe revocar todas sus sesiones en la misma transacción que cambia el estado. La consulta de revocación masiva queda pendiente de esa historia.
- **CSRF:** web y API bajo el mismo sitio (doc 02); `SameSite=Lax` + verificación de `Origin`/`Sec-Fetch-Site` en métodos con efecto; token CSRF adicional si se agregan formularios cross-site.
- **Tokens de correo y códigos de recuperación MFA.** Generar cada valor con al menos 16 bytes (128 bits) de `crypto/rand`, almacenar su hash SHA-256 y verificarlo por coincidencia exacta del hash. La entropía de los valores permite usar hashes sin sal y declarar `code_hash` como `UNIQUE` global. Los tokens de correo (verificación, recuperación de cuenta e invitaciones) son de un solo uso, vencen pronto y la respuesta es idéntica exista o no la cuenta.
- **Rate limiting y bloqueo progresivo:** el límite por IP vive en memoria mientras haya una sola instancia de API; el contador de fallos y el bloqueo **por cuenta** se guardan en PG para que un reinicio no los borre.
- **MFA TOTP** obligatorio para la consola (RFC 6238), con códigos de recuperación hasheados; opcional para usuarios finales después del MVP. El secreto TOTP no puede hashearse (hay que verificarlo), así que se guarda **cifrado** con AES-GCM y una clave fuera de la BD (variable de entorno o archivo de secretos), con `key_id` para rotarla. La rotación deshabilita el factor activo e inserta una copia recifrada en la misma transacción; las columnas del secreto son inmutables (doc 03, «Endurecimiento posterior a DB-10»). Se guarda el último paso de tiempo usado para rechazar la reutilización del mismo código.
- **Sesiones en PG sin amplificar escrituras:** `last_seen_at` se actualiza solo si pasaron más de 5 minutos; el worker purga por lotes las sesiones y tokens vencidos.
- **Tablas de auth separadas** (`user_credentials`, `user_sessions`, `user_tokens`, `mfa_totp_factors`; doc 03): las consultas habituales de `users` nunca leen hashes ni secretos.
- **Comparaciones de secretos** en tiempo constante (`crypto/subtle`).
- Pruebas: enumeración de cuentas, fijación de sesión, reutilización de tokens, sesión revocada, cookie robada tras logout.
- FK compuestas por espacio; evitar IDOR con pruebas de accesos cruzados y campos proyectados mínimos.
- SQL parametrizado; secretos fuera de Git e imágenes; roles PG separados para runtime y migraciones.
- No exponer base de datos a internet; TLS HTTPS público; credenciales DB privadas.
- `audit_events` de cambios de acceso, movimientos, suscripciones y operaciones administrativas sin copiar descripciones/saldos sensibles.
- Exportación solo de información autorizada; eliminación con retención/ciclo de vida explícito.
- Controles de sesión de soporte: elevación acotada, consentimiento cuando corresponda, duración limitada, auditoría y revocación.
- No grabación de pantallas financieras en analítica y no volcar payloads sensibles en Sentry/logs.

## Pruebas negativas imprescindibles

1. Usuario A no puede listar/crear/leer/editar cuentas o gastos de espacio B aunque conozca UUID.
2. Admin del hogar no puede leer saldos/ingresos privados de un miembro.
3. Usuario removido del hogar no puede usar token viejo para acciones ni listados.
4. Payer de gasto compartido no puede vincular transacción bancaria privada ajena.
5. Cliente no puede pasar postings SQL ni balances calculados al backend.
6. Exportación de hogar no incluye fuentes de pago privadas no autorizadas.
7. Soporte no puede suplantar usuario y consultar cuentas por defecto.
8. Conteos y dashboard no permiten inferir patrimonios de otros miembros.

## Modelado de historial

No eliminar cascada contable; separar identidad visible actual de historial actor/membresía. Decidir política legal de retención y anonimización antes de funcionalidades de eliminación de cuenta.
