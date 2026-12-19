import js from "@eslint/js";
import tseslint from "typescript-eslint";
import hooks from "eslint-plugin-react-hooks";
import a11y from "eslint-plugin-jsx-a11y";

export default tseslint.config(
  { ignores: ["**/dist/**", "**/coverage/**"] },
  {
    files: ["**/*.{ts,tsx}"],
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
  },
  {
    files: ["apps/web/src/**/*.{ts,tsx}"],
    ignores: [
      "**/*.test.*",
      "apps/web/src/lib/format.ts",
      "apps/web/src/lib/privacy.tsx",
      "apps/web/src/features/movement-form/amount.ts",
    ],
    rules: {
      "no-restricted-syntax": [
        "error",
        {
          selector: "ImportSpecifier[imported.name='formatMoney']",
          message: "Use useMoneyFormat for user-facing amounts.",
        },
        {
          selector:
            "MemberExpression[object.name='Intl'][property.name='NumberFormat']",
          message:
            "Centralize numeric formatting to avoid bypassing privacy for amounts.",
        },
      ],
    },
  },
  {
    files: ["**/*.tsx"],
    extends: [a11y.flatConfigs.recommended, hooks.configs.flat.recommended],
  },
);
