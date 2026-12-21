export const securityCopy = {
  es: {
    factor: "Verificación en dos pasos",
    factorCode: "Código de la aplicación o de recuperación",
    enabled: "La verificación en dos pasos está activa.",
    remaining: "Códigos de recuperación restantes: {count}.",
    setup: "Configurar aplicación",
    confirm: "Activar verificación",
    regenerate: "Regenerar códigos",
    disable: "Desactivar verificación",
    cancelFactor: "Cancelar",
    disabled: "Desactivaste la verificación en dos pasos.",
    qr: "Código QR para tu aplicación de autenticación",
    manual: "Clave manual",
    codesTitle: "Guarda tus códigos de recuperación",
    saveCodes:
      "Solo se muestran una vez. Guárdalos fuera de este dispositivo. Cada código sirve para iniciar sesión una vez si pierdes acceso a la aplicación.",
    savedCodes: "Ya guardé los códigos",
    lost: "La operación ya se procesó. Si perdiste la respuesta, vuelve a configurar la aplicación o regenera los códigos.",
    instructions: {
      setup:
        "Añade una aplicación de autenticación para proteger tu cuenta. Confirma tu contraseña para empezar.",
      confirm:
        "Escanea el QR o introduce la clave manual en tu aplicación. Escribe el primer código en los próximos 10 minutos. Al activar, se cerrarán las demás sesiones web.",
      regenerate:
        "Se invalidarán todos los códigos anteriores. Confirma tu contraseña y usa un código nuevo.",
      disable:
        "Solo necesitarás la contraseña para entrar. Se eliminarán los códigos de recuperación y se cerrarán las demás sesiones web.",
    },
    title: "Cuenta y seguridad",
    password: "Cambiar contraseña",
    updatePassword: "Guardar contraseña",
    email: "Cambiar correo",
    sessions: "Sesiones activas",
    data: "Exportar mis datos",
    exportNote:
      "Descarga un ZIP con tu perfil, tus finanzas y tu participación en hogares en CSV y JSON. El archivo contiene datos sensibles. Guárdalo en un lugar seguro.",
    download: "Descargar ZIP",
    exporting: "Preparando descarga…",
    current: "Contraseña actual",
    newEmail: "Nuevo correo electrónico",
    passwordNote: "Al cambiar tu contraseña se cerrarán las demás sesiones.",
    emailNote: "Seguirás usando tu correo actual hasta que confirmes el nuevo.",
    sent: "Te enviamos un enlace si el correo está disponible. Caduca en 30 minutos.",
    passwordDone: "Contraseña actualizada. Cerramos las demás sesiones.",
    thisSession: "Esta sesión",
    other: "Otro navegador",
    created: "Inicio",
    last: "Última actividad",
    endOthers: "Cerrar las demás sesiones",
    ended: "Sesión cerrada.",
    endedOthers: "Cerramos las demás sesiones.",
    privacy:
      "El navegador es aproximado. La actividad se actualiza cada cinco minutos como máximo.",
    confirmIntro:
      "Usa tu nuevo correo la próxima vez que inicies sesión. Al confirmar, se cerrarán las demás sesiones.",
    confirmed:
      "Tu nuevo correo ya está verificado. Cerramos las demás sesiones.",
    login: "Inicia sesión con tu correo anterior para confirmar el cambio.",
    back: "Volver al perfil",
  },
  en: {
    factor: "Two-step verification",
    factorCode: "Authenticator or recovery code",
    enabled: "Two-step verification is on.",
    remaining: "Recovery codes remaining: {count}.",
    setup: "Set up authenticator",
    confirm: "Enable verification",
    regenerate: "Regenerate codes",
    disable: "Disable verification",
    cancelFactor: "Cancel",
    disabled: "Two-step verification is off.",
    qr: "QR code for your authenticator app",
    manual: "Manual key",
    codesTitle: "Save your recovery codes",
    saveCodes:
      "You’ll only see these once. Store them somewhere safe outside this device. Each code lets you sign in once if you lose access to your app.",
    savedCodes: "I’ve saved my codes",
    lost: "This operation already completed. If you missed the response, set up your app again or regenerate your codes.",
    instructions: {
      setup:
        "Add an authenticator app to protect your account. Confirm your password to get started.",
      confirm:
        "Scan the QR code or enter the manual key in your app. Enter the first code within 10 minutes. Enabling verification signs you out of other web sessions.",
      regenerate:
        "All previous codes will stop working. Confirm your password and use a fresh code.",
      disable:
        "Only your password will be required to sign in. This deletes your recovery codes and signs you out of other web sessions.",
    },
    title: "Account and security",
    password: "Change password",
    updatePassword: "Save password",
    email: "Change email",
    sessions: "Active sessions",
    data: "Export my data",
    exportNote:
      "Download a ZIP with your profile, finances and household activity in CSV and JSON. The file contains sensitive data. Store it somewhere safe.",
    download: "Download ZIP",
    exporting: "Preparing download…",
    current: "Current password",
    newEmail: "New email address",
    passwordNote: "Changing your password signs you out of all other sessions.",
    emailNote:
      "Keep using your current email until you confirm the new address.",
    sent: "We sent a link if the email is available. It expires in 30 minutes.",
    passwordDone: "Password updated. All other sessions have been signed out.",
    thisSession: "This session",
    other: "Other browser",
    created: "Started",
    last: "Last active",
    endOthers: "Sign out of other sessions",
    ended: "Session signed out.",
    endedOthers: "All other sessions have been signed out.",
    privacy:
      "Browser names are approximate. Activity updates at most once every five minutes.",
    confirmIntro:
      "Once confirmed, use your new email to sign in. All other sessions will be signed out.",
    confirmed:
      "Your new email is verified. All other sessions have been signed out.",
    login: "Sign in with your previous email to confirm the change.",
    back: "Back to profile",
  },
} as const;
