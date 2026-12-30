# Producto, alcance y reglas de negocio — Amuniva

**Propuesta:** «Organiza tu dinero hoy y construye tu futuro, solo o con quienes forman parte de tu vida». B2C; lanzamiento en **El Salvador** y expansión gradual (Centroamérica, luego México y Sudamérica); ES/EN, web responsive móvil primero; identidad Soft Organic (Plus Jakarta Sans, verde `#275E4C`, salvia `#A7CCB1`, marfil `#F6F3EA`, durazno `#E8B6A0`, tinta `#233B32`).

## Experiencias

- **Mi espacio**: único por usuario, privado y permanente; cuentas, ingresos, egresos, transferencias, pasivos, presupuestos, obligaciones y metas.
- **Nuestro hogar**: optativo; compartir gastos, distribución de responsabilidades, reembolsos y planificación autorizada, **sin** revelar automáticamente cuentas, movimientos ni saldos personales.
- **Metas del hogar (AMUNI-161)**. Antes de la beta, los integrantes pueden ahorrar juntos en USD desde cuentas privadas. El hogar ve progreso y aportes con fecha. Pagar genera un gasto compartido proporcional a lo aportado, con aceptación individual y reembolsos habituales (ADR-074).
- **Selector de contexto (AMU-055)**: la barra lateral (o el cajón en móvil) incluye un selector «Mi espacio / Nuestro hogar» implementado como navegación con `aria-current="true"`. El contexto se deriva de la ruta (`/app/household*` y `/household-invitations` = hogar; el resto = personal), sin estado oculto ni almacenamiento local. En el contexto hogar la barra lateral solo ofrece entradas del hogar y no muestra recordatorios ni enlaces a cuentas o movimientos personales. El avatar de la cabecera permite acceder a «Perfil y preferencias» y cerrar sesión en ambos contextos. «Nuevo movimiento» sigue disponible, pero el formulario indica siempre «Mi espacio · Privado — Solo tú ves este movimiento.»: los movimientos se registran únicamente en el espacio personal (ADR-021).
- **Platform Console**: uso exclusivo de Arqora; metadatos operativos, suscripciones, incidencias y soporte; no acceso financiero privado por defecto.

### Primeros pasos en el Resumen (AMUNI-170)

La lista guía a cada persona para agregar una cuenta, registrar un gasto o ingreso y crear un presupuesto mensual. El hogar es opcional. Quien ya pertenece a uno ve ese paso hecho y conserva la privacidad de sus cuentas. Solo se destaca el siguiente paso que se puede realizar. Sin una cuenta activa apta para registrar un movimiento, se explica qué hace falta.

Cuentan también las cuentas archivadas o excluidas del Resumen. El historial personal se consulta por gasto o ingreso con un solo resultado, sin contar aperturas ni ajustes. Para que el cambio de mes no reinicie la lista, se busca un presupuesto personal en tramos de hasta 24 meses, desde los meses actuales y futuros hasta el primero que se pudo crear al abrir el espacio. Los presupuestos de eventos y del hogar quedan fuera.

La lista desaparece al cumplir los tres pasos personales. También se puede ocultar en ese navegador. Al terminarla u ocultarla, solo se guarda que ya no debe mostrarse, bajo una huella del espacio personal permanente. Si el navegador bloquea el almacenamiento, la acción sigue disponible en la vista actual. Sin cuentas, la lista reemplaza las tarjetas vacías y conserva los avisos y la planificación existente. Si falla la comprobación del progreso, se muestra el Resumen habitual.

## Free / Plus (ADR-071 y ADR-078)

- Free cuesta $0. En la beta el cobro está apagado. Al habilitarlo se compra un período de Plus por **USD 6.99 por un mes** o **USD 59.99 por doce meses** con tarjeta de crédito o débito en un enlace alojado por Wompi El Salvador. No se renueva solo.
- La compra cubre al titular en su espacio personal y al hogar donde participa activamente. Si cambia de hogar, la cobertura se traslada. Los demás integrantes conservan su propio plan personal. El hogar mantiene Plus mientras haya al menos un pagador activo con cobertura o un regalo vigente al hogar.
- La pantalla de Perfil muestra al comprador su historial, vencimiento y gracia. Se avisa por correo y en la app una semana antes, un día antes y al vencer. La renovación anticipada acumula tiempo. Una cortesía con fecha no retrasa la compra. Ambas coberturas pueden coincidir. Una cortesía indefinida oculta la compra. Durante las 72 horas de gracia se mantienen los beneficios y el nuevo período comienza al confirmar el pago. Después se compra desde el momento de confirmación.
- Se prevé devolución completa a petición durante siete días y por cobro doble en cualquier momento. El trámite es manual en Wompi. La gestión en consola queda para AMU-089 y su continuación.
- Con límites activos, Free permite 5 cuentas activas (incluidas tarjetas de crédito), 4 metas activas por espacio (4 personales y 4 por hogar, con cupos independientes), 10 obligaciones activas y 2 integrantes del hogar. Plus elimina los tres primeros límites y admite hasta 6 integrantes. Préstamos y cuentas por cobrar quedan fuera de las 5 cuentas.
- El presupuesto mensual personal y del hogar es gratuito, uno por espacio y período, sin límite de meses por plan. En Presupuestos, «Eventos y proyectos» permite elegir los gastos de un viaje, boda o remodelación. Free admite un evento activo por espacio y Plus, tantos como se necesiten. Archivar libera el cupo. El cupo del hogar es independiente del de cada integrante. Un gasto compartido puede vincularse al registrarlo o desde el evento y sigue contando en el mes de su fecha. Las fechas del evento son orientativas (AMUNI-167 y AMUNI-168, ADR-059).
- Cada espacio tiene su propio plan. El personal autorizado puede regalar Plus indefinidamente o hasta una fecha, también después de activar el cobro. Al pasar a Free todo lo existente sigue visible y utilizable. Solo se impiden altas, reactivaciones o desarchivos de recursos que agotaron su cupo. La recuperación de una cuenta suspendida mantiene su membresía previa con las reglas estructurales del hogar.
- La landing anuncia estos planes, con Plus como próximo (ADR-072).
- Transacciones manuales ilimitadas; downgrades no eliminan datos históricos.
- Antes de abrir ventas, revisar la [propuesta para el abogado](legal/propuesta-plus.md) y los [riesgos de cobro y liquidación](10-pendientes-y-riesgos.md).

## MVP dentro de alcance

Autenticación, espacios personales y hogares, cuentas y saldos registrados, libro mayor, ingreso/gasto/transferencia, tarjetas de crédito y pagos sin gasto duplicado, categorías, presupuestos, obligaciones, metas, actividad y dashboard, gastos compartidos, reparto igual/porcentaje/importes, reembolso externo documentado, exportación, suscripciones, consola mínima, seguridad, privacidad, monitoreo y respaldos.

## Fuera de MVP

Integración bancaria, custodia/movimiento real de dinero, pagos P2P, cambio automático de divisas, múltiples hogares simultáneos, apps nativas, IA, inversiones, hospitalidad/empresas, automatización de importaciones bancarias.

## Reglas de dominio

1. Al crear usuario se provisiona exactamente un espacio PERSONAL. Un hogar es otro espacio y nunca absorbe datos privados.
2. Un hogar activo por usuario en MVP, sin suponerlo irreversiblemente en el modelo físico.
3. Cuenta bancaria personal y asiento de pago real permanecen en espacio PERSONAL; un gasto compartido en HOUSEHOLD solo referencia de forma controlada su financiación.
4. La participación de gasto ≠ el flujo bancario pagado ≠ el saldo a reembolsar. Cada vista y reporte debe distinguirlos.
5. Compra con TC crea gasto + pasivo; pago de TC reduce pasivo + activo, sin nuevo gasto.
6. Obligaciones y presupuestos no son movimientos del libro mayor; metas iniciales son progreso declarado.
7. Una sola moneda por espacio, sin FX automático; el catálogo debe declarar `minor_units`. **MVP: solo USD** (El Salvador está dolarizado); otras monedas se habilitan al expandir a otros países.
8. Los reportes del hogar jamás suman automáticamente saldos o ingresos privados.
9. El usuario puede salir de un hogar; revocar acceso no implica borrar inmediatamente hechos históricos compartidos ni impedir exportar lo propio.
10. Gastos compartidos confirmados y con liquidaciones no se reescriben libremente: definir ajuste/reversión trazable.

## Criterios de éxito del MVP

Integridad de saldos, aislamiento comprobable, recuperación de respaldos, flujos personal/compartido comprensibles, pagos y cancelaciones probados, accesibilidad WCAG 2.2 AA y operación viable en VPS definido.
