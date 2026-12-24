// Kept out of the shared catalog so only the budgets page downloads it.
export const pastBudgetLabels = {
  es: {
    title: "Este mes ya terminó y no tuvo presupuesto",
    hint: "Puedes crear uno para comparar lo que gastaste. No cambia tus cuentas ni los demás meses.",
    goCurrent: "Ir al mes actual",
  },
  en: {
    title: "This month has ended and had no budget",
    hint: "You can create one to compare what you spent. It won’t change your accounts or other months.",
    goCurrent: "Go to current month",
  },
} as const;
