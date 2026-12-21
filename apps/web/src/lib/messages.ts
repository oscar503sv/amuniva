import { settlementMessages } from "../features/settlements/messages";
import { householdMessages } from "../features/household/messages";
import { sharedExpenseMessages } from "../features/shared-expenses/messages";
import { spaceMessages } from "../layout/space-messages";
import { goalMessages } from "../features/goals/messages";
import { budgetMessages } from "../features/budgets/messages";
import { accountMessages } from "../features/accounts/messages";
import { activityMessages } from "../features/activity/messages";
import { movementFormMessages } from "../features/movement-form/messages";
import { loanMessages } from "../features/loans/messages";
import { obligationMessages } from "../features/obligations/messages";
import { receivableMessages } from "../features/receivables/messages";

const es = {
  hideAmounts: "Ocultar cifras",
  showAmounts: "Mostrar cifras",
  amountHidden: "Importe oculto",
  ...accountMessages.es,
  ...activityMessages.es,
  ...budgetMessages.es,
  ...goalMessages.es,
  ...householdMessages.es,
  ...sharedExpenseMessages.es,
  ...settlementMessages.es,
  ...spaceMessages.es,
  ...loanMessages.es,
  ...receivableMessages.es,
  ...obligationMessages.es,
  brand: "Amuniva",
  language: "Idioma",
  accountMenu: "Menú de cuenta",
  profileGreeting: "Hola, {name}",
  spanish: "Español",
  english: "English",
  spanishShort: "ES",
  englishShort: "EN",
  tagline: "Tu dinero, tu camino.",
  intro:
    "Organiza tus finanzas personales y toma decisiones con claridad, a tu ritmo.",
  login: "Iniciar sesión",
  loginIntro: "Accede a tu espacio personal.",
  register: "Crear cuenta",
  registerIntro: "Empieza a organizar tus finanzas en tu propio espacio.",
  email: "Correo electrónico",
  password: "Contraseña",
  confirmPassword: "Confirmar contraseña",
  passwordHint:
    "Usa al menos 12 caracteres. Una frase fácil de recordar funciona bien.",
  showPassword: "Mostrar contraseña",
  hidePassword: "Ocultar contraseña",
  forgot: "Olvidé mi contraseña",
  forgotTitle: "Recuperar contraseña",
  forgotIntro:
    "Te enviaremos un enlace para elegir una contraseña nueva si existe una cuenta asociada.",
  sendLink: "Enviar enlace",
  recoverySent:
    "Si el correo está asociado a una cuenta activa, recibirás un enlace para restablecer la contraseña.",
  registered:
    "Si el registro está disponible para {email}, recibirás un enlace de verificación.",
  backLogin: "Volver a iniciar sesión",
  verify: "Verificar correo",
  verifyIntro: "Confirma tu correo electrónico para completar el registro.",
  verified: "Tu correo se verificó correctamente.",
  resendPrompt: "¿No te llegó?",
  resendEmail: "Reenviar correo",
  resendVerificationEmail: "Reenviar correo de verificación",
  verificationRequestTitle: "Reenviar correo de verificación",
  verificationRequestIntro:
    "Introduce tu correo y te enviaremos un enlace nuevo si la cuenta existe y aún no está verificada.",
  verificationRequestSent:
    "Si la cuenta existe y aún no está verificada, te enviaremos un nuevo enlace.",
  resendCountdown: "Podrás reenviar en {seconds} s.",
  resendCooldownAnnouncement: "Podrás reenviar el correo en 60 s.",
  resendReadyAnnouncement: "Ya puedes reenviar el correo.",
  resendVerification: "Reenviar enlace de verificación",
  verificationResent:
    "Si tu correo sigue pendiente de verificación, recibirás un enlace nuevo.",
  reset: "Cambiar contraseña",
  resetIntro: "Elige una contraseña nueva para volver a acceder a tu cuenta.",
  newPassword: "Nueva contraseña",
  resetDone:
    "Tu contraseña se actualizó. Puedes iniciar sesión con la nueva contraseña.",
  invalidLink: "Este enlace es inválido o ya venció.",
  invalidCredentials: "Revisa el correo y la contraseña e inténtalo de nuevo.",
  invalidEmail: "Introduce un correo electrónico válido.",
  passwordTooShort: "La contraseña es demasiado corta.",
  passwordTooLong: "La contraseña es demasiado larga.",
  passwordsMismatch: "Las contraseñas no coinciden.",
  required: "Completa este campo.",
  invalidInput: "Revisa los campos e inténtalo de nuevo.",
  retryWait: "Demasiados intentos. Inténtalo de nuevo en {seconds} s.",
  retryReady: "Ya puedes reintentar.",
  localeSaveFailed: "No pudimos guardar el idioma. Inténtalo de nuevo.",
  genericError: "No pudimos completar la solicitud. Inténtalo de nuevo.",
  requestNetworkError:
    "No pudimos conectarnos. Comprueba tu conexión e inténtalo de nuevo.",
  requestServerError:
    "El servicio tiene un problema temporal. Inténtalo de nuevo en unos momentos.",
  permissionError: "No tienes acceso a esta sección.",
  sessionExpired: "Tu sesión ha vencido. Inicia sesión de nuevo.",
  transientConflict:
    "La información cambió mientras trabajabas. Vuelve a intentarlo.",
  serviceRetryWait:
    "El servicio no está disponible. Inténtalo de nuevo en {seconds} s.",
  conflictRetryWait:
    "La información cambió mientras trabajabas. Inténtalo de nuevo en {seconds} s.",
  createFirstAccount: "Crear tu primera cuenta",
  accountsEmptyHint:
    "Agrega una cuenta para registrar tus ingresos, gastos y transferencias.",
  activityEmptyHint:
    "Los ingresos, gastos y transferencias que registres aparecerán aquí.",
  goalEmptyHint: "Define cuánto quieres ahorrar y sigue tu progreso.",
  resourceMissing: "Comprueba la dirección o vuelve a la lista.",
  archivedEmptyHint: "Los elementos que archives aparecerán aquí.",
  rateLimited:
    "Hay demasiadas solicitudes. Espera un momento e inténtalo de nuevo.",
  unavailable:
    "El servicio no está disponible en este momento. Inténtalo de nuevo.",
  logout: "Cerrar sesión",
  home: "Inicio",
  navigation: "Navegación principal",
  moneyNavigation: "Dinero",
  planningNavigation: "Planificación",
  settingsNavigation: "Configuración",
  openNavigation: "Abrir navegación",
  closeNavigation: "Cerrar navegación",
  expandSidebar: "Expandir barra lateral",
  collapseSidebar: "Colapsar barra lateral",
  backAccounts: "Volver a Cuentas",
  backHousehold: "Volver a Hogar",
  backHome: "Volver a Inicio",
  pendingPayment: "1 pago pendiente",
  pendingPayments: "{count} pagos pendientes",
  overduePayments: "Hay pagos atrasados",
  skip: "Ir al contenido",
  personal: "Mi espacio personal",
  overview: "Resumen",
  overviewNoAccounts: "No hay cuentas incluidas en el resumen.",
  overviewIntro: "Tu actividad financiera aparecerá aquí.",
  profile: "Tu perfil",
  profileSettings: "Perfil",
  verifiedEmail: "Correo verificado",
  pendingEmail: "Correo pendiente de verificación",
  timeZone: "Zona horaria",
  loading: "Cargando…",
  pageLoadFailed: "No se pudo cargar esta página.",
  reloadPage: "Recargar página",
  sending: "Enviando…",
  retry: "Reintentar",
  notFound: "Página no encontrada",
  notFoundIntro: "Comprueba la dirección o vuelve al inicio.",
  ...movementFormMessages.es,
};

const en: Record<keyof typeof es, string> = {
  hideAmounts: "Hide amounts",
  showAmounts: "Show amounts",
  amountHidden: "Amount hidden",
  ...accountMessages.en,
  ...activityMessages.en,
  ...budgetMessages.en,
  ...goalMessages.en,
  ...householdMessages.en,
  ...sharedExpenseMessages.en,
  ...settlementMessages.en,
  ...spaceMessages.en,
  ...loanMessages.en,
  ...receivableMessages.en,
  ...obligationMessages.en,
  brand: "Amuniva",
  language: "Language",
  accountMenu: "Account menu",
  profileGreeting: "Hello, {name}",
  spanish: "Español",
  english: "English",
  spanishShort: "ES",
  englishShort: "EN",
  tagline: "Your money, your way.",
  intro:
    "Organize your personal finances and make decisions with clarity, at your own pace.",
  login: "Sign in",
  loginIntro: "Access your personal space.",
  register: "Create account",
  registerIntro: "Start organizing your finances in a space of your own.",
  email: "Email address",
  password: "Password",
  confirmPassword: "Confirm password",
  passwordHint:
    "Use at least 12 characters. An easy-to-remember phrase works well.",
  showPassword: "Show password",
  hidePassword: "Hide password",
  forgot: "Forgot my password",
  forgotTitle: "Recover password",
  forgotIntro:
    "We’ll send you a link to choose a new password if there’s an account associated with your email.",
  sendLink: "Send link",
  recoverySent:
    "If the email belongs to an active account, you’ll receive a password reset link.",
  registered:
    "If registration is available for {email}, you’ll receive a verification link.",
  backLogin: "Back to sign in",
  verify: "Verify email",
  verifyIntro: "Confirm your email address to complete registration.",
  verified: "Your email has been verified.",
  resendPrompt: "Didn’t get it?",
  resendEmail: "Resend email",
  resendVerificationEmail: "Resend verification email",
  verificationRequestTitle: "Resend verification email",
  verificationRequestIntro:
    "Enter your email and we’ll send you a new link if the account exists and isn’t verified yet.",
  verificationRequestSent:
    "If the account exists and isn’t verified yet, we’ll send you a new link.",
  resendCountdown: "You can resend in {seconds} s.",
  resendCooldownAnnouncement: "You can resend the email in 60 s.",
  resendReadyAnnouncement: "You can resend the email now.",
  resendVerification: "Resend verification link",
  verificationResent:
    "If your email still needs verification, you’ll receive a new link.",
  reset: "Change password",
  resetIntro: "Choose a new password to regain access to your account.",
  newPassword: "New password",
  resetDone:
    "Your password has been updated. You can sign in with your new password.",
  invalidLink: "This link is invalid or has expired.",
  invalidCredentials: "Check your email and password and try again.",
  invalidEmail: "Enter a valid email address.",
  passwordTooShort: "Your password is too short.",
  passwordTooLong: "Your password is too long.",
  passwordsMismatch: "Passwords do not match.",
  required: "Fill in this field.",
  invalidInput: "Check the fields and try again.",
  retryWait: "Too many attempts. Try again in {seconds} s.",
  retryReady: "You can try again now.",
  localeSaveFailed: "We couldn’t save your language. Try again.",
  genericError: "We couldn’t complete the request. Try again.",
  requestNetworkError:
    "We couldn’t connect. Check your connection and try again.",
  requestServerError:
    "The service is having a temporary problem. Try again in a moment.",
  permissionError: "You don’t have access to this section.",
  sessionExpired: "Your session has expired. Sign in again.",
  transientConflict:
    "The information changed while you were working. Try again.",
  serviceRetryWait: "The service is unavailable. Try again in {seconds} s.",
  conflictRetryWait:
    "The information changed while you were working. Try again in {seconds} s.",
  createFirstAccount: "Create your first account",
  accountsEmptyHint: "Add an account to track income, expenses, and transfers.",
  activityEmptyHint:
    "The income, expenses, and transfers you record will appear here.",
  goalEmptyHint: "Set a savings target and track your progress.",
  resourceMissing: "Check the address or return to the list.",
  archivedEmptyHint: "Items you archive will appear here.",
  rateLimited: "There are too many requests. Wait a moment and try again.",
  unavailable: "The service is currently unavailable. Try again.",
  logout: "Sign out",
  home: "Home",
  navigation: "Main navigation",
  moneyNavigation: "Money",
  planningNavigation: "Planning",
  settingsNavigation: "Settings",
  openNavigation: "Open navigation",
  closeNavigation: "Close navigation",
  expandSidebar: "Expand sidebar",
  collapseSidebar: "Collapse sidebar",
  backAccounts: "Back to accounts",
  backHousehold: "Back to household",
  backHome: "Back to home",
  pendingPayment: "1 pending payment",
  pendingPayments: "{count} pending payments",
  overduePayments: "Some payments are overdue",
  skip: "Skip to content",
  personal: "My personal space",
  overview: "Overview",
  overviewNoAccounts: "No accounts are included in the overview.",
  overviewIntro: "Your financial activity will appear here.",
  profile: "Your profile",
  profileSettings: "Profile",
  verifiedEmail: "Email verified",
  pendingEmail: "Email verification pending",
  timeZone: "Time zone",
  loading: "Loading…",
  pageLoadFailed: "This page could not be loaded.",
  reloadPage: "Reload page",
  sending: "Sending…",
  retry: "Try again",
  notFound: "Page not found",
  notFoundIntro: "Check the address or return home.",
  ...movementFormMessages.en,
};

export const messages = { es, en };
export type Locale = keyof typeof messages;
export type Message = keyof typeof es;

export function browserLocale(language: unknown): Locale {
  return typeof language === "string" &&
    language.toLowerCase().split("-")[0] === "en"
    ? "en"
    : "es";
}
