# Piloto de Owlee en Coolify

AMUNI-158 · [ADR-062](02-arquitectura-y-adrs.md#adr-062--monitoreo-de-errores-y-disponibilidad-amuni-158) · [Operación del stack](07-docker-despliegue-y-operaciones.md)

Procedimiento pendiente de ejecución en Coolify. Empezar en staging con datos sintéticos. Owlee es software temprano. Fijar versión y conservar la imagen y el respaldo previos a cada actualización. El proveedor no garantiza una migración inversa.

## 1. Crear un servicio independiente

1. Crear DNS para `monitor.amuniva.com`. En Coolify usar un recurso de imagen Docker separado, `ghcr.io/coollabsio/owlee:0.1.0`. Verificar la procedencia y fijar el digest de la versión comprobada. Configurar dominio HTTPS y puerto **interno** 8080 detrás de Traefik. No publicar puertos del host, dar acceso al socket Docker, compartir la red de PostgreSQL ni montar secretos de Amuniva.
2. Limitar el recurso inicialmente a 0,5 vCPU y 512 MiB. Usar una réplica con un volumen persistente exclusivo en `/var/lib/owlee`. Dejar `OWLEE_DATABASE_URL` sin definir para usar SQLite. Verificar los límites efectivos en el despliegue y medir memoria, reinicios por OOM, CPU, disco libre y latencia de la API antes y después. Si hay presión, bajar cuotas o detener el piloto.
3. Fijar estas variables en el recurso de Owlee.

| Variable | Valor |
| --- | --- |
| `OWLEE_ENV` | `production` |
| `OWLEE_PUBLIC_ORIGIN` | `https://monitor.amuniva.com` sin barra final |
| `OWLEE_APP_KEY` | Secreto persistente. Generar una sola vez con `openssl rand -base64 32` en una terminal privada y custodiar fuera del VPS |
| `OWLEE_PROXY_HOPS` | `1` para Traefik como único salto. Ajustar si hay más proxies y limitar `OWLEE_TRUSTED_PROXIES` a los pares reales |
| `OWLEE_CHECK_RETENTION_DAYS`, `OWLEE_ERROR_RETENTION_DAYS` | `14` cada una |
| `OWLEE_SMTP_HOST`, `OWLEE_SMTP_PORT`, `OWLEE_SMTP_FROM`, `OWLEE_SMTP_USERNAME`, `OWLEE_SMTP_PASSWORD` | Para alertas por correo, configurar un remitente y credenciales propios. Sin SMTP no se entregan los avisos por correo |

4. Restringir el panel y el alta inicial por VPN o lista de IP administrativas en Traefik. Permitir a los emisores del VPS únicamente `POST /api/<id-numérico>/envelope/` por HTTPS. Comprobar la IP de salida real del VPS y que la ruta de ingesta queda fuera de cualquier redirección al login. No hace falta abrirla a los navegadores. No habilitar registro abierto, analítica, replay, integraciones de logs, mapas de fuentes ni acceso público a datos internos.
5. Desde los logs **privados** de primer arranque abrir la URL de inicialización con token de un uso. No pegarla en tickets. Crear al propietario con contraseña única de gestor. Mantener solo administradores y proteger el acceso con MFA en la pasarela si la versión instalada carece de segundo factor. Restringir los logs de Coolify, desactivar logs detallados de peticiones y evitar que el proxy registre consultas o cabeceras. Guardar las credenciales SMTP o el webhook de Discord como secretos.

Referencias de la versión fijada para [instalación, TLS y copias](https://github.com/coollabsio/owlee/blob/v0.1.0/docs/install.md), [variables](https://github.com/coollabsio/owlee/blob/v0.1.0/docs/configuration.md) y [monitores, alertas e ingesta](https://github.com/coollabsio/owlee/blob/v0.1.0/docs/usage.md).

## 2. Conectar los tres emisores

En Owlee crear un proyecto y en **Apps** una aplicación de errores por entorno. Mantener desactivado **Store replays**. Configurar protección contra picos y un límite diario inicial de 1 000 eventos por entorno. Revisar descartes y 429 durante el piloto. El DSN contiene una clave pública de escritura. No usar un token administrativo ni un DSN con contraseña. Rotar la clave en caso de abuso.

En el recurso Git de Amuniva con `compose.coolify.yaml`, establecer las variables siguientes para el despliegue.

| Variable | Configuración |
| --- | --- |
| `SENTRY_DSN` | En ejecución. Copiar el DSN HTTPS de **Apps**, con clave pública alfanumérica, host y proyecto numérico, sin parámetros. Vacío desactiva los tres emisores |
| `SENTRY_ENVIRONMENT` | En ejecución. `staging` o `production`. Predeterminado `production` en Coolify y `development` en local |
| `SENTRY_RELEASE` | Argumento de build para las tres imágenes. Asignar el SHA del commit antes de construir. Predeterminado `local`. Tanto release como entorno admiten 1–64 letras ASCII, dígitos, puntos, guiones y guiones bajos |

Construir las imágenes la primera vez y en cada nueva release. Para cambiar de destino o entorno basta recrear API, worker y proxy con las mismas imágenes. El proxy prepara el HTML de arranque en tmpfs y deriva el destino de la CSP del DSN. Un DSN mal formado puede impedir el arranque. Retirarlo y recrear los tres servicios para recuperar el modo desactivado. No imprimir la configuración interpolada, los envelopes ni los DSN completos.

- Comprobar HTTPS, resolución y salida TCP 443 desde los tres servicios al destino. Limitar en el firewall la salida a lo necesario, incluido el correo del worker. No añadir `egress` a las redes de proxies confiables. Comprobar que la ruta normal de Caddy a la API aún usa el alias `api-coolify` en `proxy_api`.
- En staging comprobar que `/login` mantiene `script-src 'self'` y `connect-src 'self' https://monitor.amuniva.com`. Tras la carga del chunk diferido, provocar una excepción sintética en la consola de una sesión de prueba con `setTimeout(() => { throw new TypeError("synthetic") }, 0)`. Observar el POST a `/monitoring/envelope` y el evento en **Issues**. Verificar componente, release, entorno y plantilla de ruta. Inspeccionar el JSON allí sin copiarlo. Un 200 no garantiza almacenamiento si actúa un filtro.
- Verificar que no hay URL real, texto, cookies, usuario, datos financieros ni IP del visitante. En el receptor solo debe verse el origen de red del VPS. El túnel admite un máximo de 32 KiB y exige POST del mismo origen con tipo de envelope. El DSN viaja en la cabecera del envelope, compatible con la [ingesta de Owlee](https://github.com/coollabsio/owlee/blob/v0.1.0/internal/errortrack/ingest.go). Los 429 se comparten entre emisores del mismo proyecto.
- Verificar API y worker con pruebas aisladas y luego observar los primeros fallos reales por componente. No incluir rutas de fallo en producción. No se notifican errores 4xx, `TRANSIENT_CONFLICT` ni `NOT_READY`. No hay entrega garantizada durante una caída. Con el DSN vacío comprobar que desaparecen el meta y el origen adicional, que no se descarga el SDK y que el túnel responde 404.

## 3. Sondas, alertas y página de estado

1. En Owlee crear dos monitores HTTP GET públicos, sin credenciales, intervalo inicial de 60 s y timeout de 5 s. Exigir 200 y que el cuerpo contenga `"status":"ok"`. Usar el dominio público, ya que las sondas del servidor en producción rechazan destinos privados.
   - `https://amuniva.com/healthz` comprueba Traefik, Caddy y el proceso de API.
   - `https://amuniva.com/readyz` comprueba también PostgreSQL. Un fallo de base devuelve 503. Si solo falla esta sonda, revisar PostgreSQL, conexiones y migraciones antes de reiniciar la aplicación.
2. Crear un canal de correo con SMTP o de Discord con webhook entrante privado. Asociar ambos monitores, configurar aviso tras dos fallos consecutivos y recuperación, y activar avisos de errores del proyecto. Ensayar la caída y recuperación con un monitor temporal en staging que espere un estado incorrecto. Confirmar recepción en el destinatario. No reenviar eventos crudos.
3. **Monitor externo imprescindible.** El VPS y Owlee pueden caer juntos. En [UptimeRobot Free](https://uptimerobot.com/pricing/) crear un monitor HTTP(S) de `https://amuniva.com/healthz`, elegir cinco minutos, habilitar alertas de caída y recuperación a un correo externo al VPS y verificarlo. Sin tokens ni cabeceras. Probar la entrega con una URL temporal que devuelva 404, por ejemplo un archivo inexistente bajo `/assets/`. Mantenerlo incluso al cambiar de proveedor.
4. Opcionalmente publicar una página de estado con componentes de alto nivel y mensajes revisados. Omitir nombres internos, clientes e incidentes privados. Si se aloja en el mismo VPS también desaparece durante una caída completa. No abrir el dashboard para publicarla.

## 4. Copias, restauración y salida

Programar cada noche y antes de actualizar la ejecución de `/owlee backup /var/lib/owlee/backup-<fecha-UTC>.sqlite` dentro del contenedor, con un nombre nuevo. Extraer la instantánea consistente con `docker cp` desde un job administrativo, cifrarla y transferirla fuera del VPS. Verificar integridad y recepción antes de eliminar el temporal del volumen y del host. Guardar siete días, alertar si falta la copia diaria y custodiar la versión correspondiente de `OWLEE_APP_KEY` por separado. No copiar en vivo el archivo principal de SQLite.

Ensayar mensualmente en una instancia aislada, sin envíos de alertas. Con el servicio parado, restaurar `owlee.sqlite` en un volumen limpio con el propietario original, sin ficheros WAL o SHM antiguos. Arrancar con la misma imagen y clave. Comprobar acceso, configuración de canales, monitores y eventos. Para volver a una versión anterior restaurar su copia previa.

Para pasar a Sentry Cloud, comprobar cuota, región, acceso administrativo, supresión de IP, retención y condiciones de tratamiento. Si la retención del plan excede la política, resolverlo antes del cambio. Crear proyecto, sustituir únicamente `SENTRY_DSN`, recrear los tres emisores y repetir la comprobación en staging. No cambiar el código ni recompilar la SPA. Migrar ambas sondas y alertas fuera de Owlee antes de retirarlo. Tras confirmar la recepción, revocar el DSN anterior, desactivar monitores y canales duplicados, retirar dominio y servicio en Coolify, eliminar el volumen cuando termine la ventana de reversión y dejar expirar los respaldos y sus claves según la política.
