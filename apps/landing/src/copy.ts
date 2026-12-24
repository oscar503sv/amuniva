export const copy = {
  es: {
    title: "Finanzas personales y gastos del hogar",
    skip: "Saltar al contenido",
    nav: "Principal",
    home: "Inicio",
    features: "Funciones",
    plans: "Planes",
    contact: "Contacto",
    language: "English",
    beta: "Beta privada",
    headline: ["Tu dinero,", "tu camino."],
    intro:
      "Organiza tu dinero y comparte gastos en casa. Tu espacio personal siempre es privado.",
    action: "Pedir invitación",
    fallback: "O escríbenos a",
    subject: "Invitación a la beta de Amuniva",
    message: "Hola, quiero probar Amuniva.",
    details: [
      [
        "Cuentas y tarjetas",
        "Registra tus ingresos y gastos, revisa tus saldos y exporta tus datos.",
      ],
      [
        "Planes del mes",
        "Define tu presupuesto mensual, sigue tus metas de ahorro y consulta cuándo vencen tus obligaciones.",
      ],
      [
        "Gastos en casa",
        "Reparte los gastos del hogar y revisa cuánto le toca pagar a cada persona.",
      ],
    ],
    privacy:
      "Formar parte de un hogar no da a nadie acceso a tus cuentas, saldos ni movimientos personales.",
    manual: "Amuniva no se conecta a bancos ni mueve dinero real.",
    note: "Durante la beta, Amuniva es gratis y estos límites aún no se aplican.",
    included:
      "Ambos planes incluyen movimientos y presupuesto mensual sin límite.",
    free: [
      "Hasta 5 cuentas activas",
      "Hasta 4 metas personales y 4 del hogar",
      "1 evento o proyecto personal y 1 del hogar",
      "Hasta 10 obligaciones",
      "Hogar de 2 personas",
    ],
    plus: [
      "Cuentas activas ilimitadas",
      "Metas ilimitadas",
      "Eventos y proyectos ilimitados",
      "Obligaciones ilimitadas",
      "Hogar de hasta 6 personas",
    ],
    soon: "Próximamente",
    monthly: "/mes",
    annual: "o $59.99/año",
    currency: "Precios en USD",
    terms: "Términos",
    policy: "Política de privacidad",
    missing: "No encontramos esta página",
  },
  en: {
    title: "Personal finances and household expenses",
    skip: "Skip to content",
    nav: "Main",
    home: "Home",
    features: "Features",
    plans: "Plans",
    contact: "Contact",
    language: "Español",
    beta: "Private beta",
    headline: ["Your money,", "your way."],
    intro:
      "Manage your money and share household expenses. Your personal space always stays private.",
    action: "Request an invitation",
    fallback: "Or write to",
    subject: "Invitation to the Amuniva beta",
    message: "Hi, I’d like to try Amuniva.",
    details: [
      [
        "Accounts and cards",
        "Record income and expenses, check your balances and export your data.",
      ],
      [
        "Monthly planning",
        "Set a monthly budget, track your savings goals and see when your obligations are due.",
      ],
      [
        "Household expenses",
        "Split household expenses and see how much each person owes.",
      ],
    ],
    privacy:
      "Joining a household never gives anyone access to your personal accounts, balances or transactions.",
    manual: "Amuniva doesn’t connect to banks or move real money.",
    note: "Amuniva is free during the beta. These limits don’t apply yet.",
    included:
      "Both plans include unlimited transactions and monthly budgeting.",
    free: [
      "Up to 5 active accounts",
      "Up to 4 personal and 4 household goals",
      "1 personal and 1 household event or project",
      "Up to 10 obligations",
      "2-person household",
    ],
    plus: [
      "Unlimited active accounts",
      "Unlimited goals",
      "Unlimited events and projects",
      "Unlimited obligations",
      "Up to 6 people per household",
    ],
    soon: "Coming soon",
    monthly: "/month",
    annual: "or $59.99/year",
    currency: "Prices in USD",
    terms: "Terms",
    policy: "Privacy Policy",
    missing: "Page not found",
  },
} as const;

export type Language = keyof typeof copy;
