import js from "@eslint/js";
import tseslint from "typescript-eslint";
import hooks from "eslint-plugin-react-hooks";
import a11y from "eslint-plugin-jsx-a11y";
import amuniva from "./tools/eslint-plugin-amuniva/index.mjs";

const app = [
  "apps/{web,console}/src/**/*.{ts,tsx}",
  "packages/ui/src/**/*.{ts,tsx}",
];
const tests = [
  "**/*.test.{ts,tsx}",
  "**/*.test-support.{ts,tsx}",
  "**/test-setup.ts",
  "**/test-request.ts",
];
const limit = (max) => ({
  "max-lines": ["error", { max, skipBlankLines: true, skipComments: true }],
});

// Existing oversized files have individual caps. Reduce these as they are split.
const legacyCaps = {
  "apps/web/src/features/accounts/account-form.tsx": 1045,
  "apps/web/src/features/activity/activity.tsx": 798,
  "apps/web/src/features/finance.test.tsx": 2151,
  "apps/web/src/features/movement-form/MovementFormPage.tsx": 1420,
  "apps/web/src/features/obligations/obligation-form.tsx": 929,
  "apps/web/src/features/obligations/obligations.test.tsx": 1569,
  "apps/web/src/features/obligations/occurrence-dialogs.tsx": 1365,
  "apps/web/src/features/obligations/payments-page.tsx": 736,
  "apps/web/src/features/shared-expenses/shared-expenses.test.tsx": 3179,
  "apps/web/src/router.tsx": 708,
  "packages/ui/src/index.tsx": 665,
};

export default tseslint.config(
  { ignores: ["**/dist/**", "**/coverage/**"] },
  {
    files: ["**/*.{ts,tsx}"],
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
  },
  {
    files: ["**/*.tsx"],
    extends: [a11y.flatConfigs.recommended, hooks.configs.flat.recommended],
  },
  {
    files: app,
    ignores: tests,
    plugins: { amuniva },
    rules: {
      ...limit(600),
      "amuniva/boundaries": "error",
      "amuniva/money": "error",
      "amuniva/translated-jsx": "error",
      "no-restricted-syntax": [
        "error",
        {
          selector: "JSXAttribute[name.name='style']",
          message: "Use a CSS class. Inline styles violate the proxy CSP.",
        },
        {
          selector: "JSXAttribute[name.name='dangerouslySetInnerHTML']",
          message: "Render escaped JSX children instead of injecting HTML.",
        },
      ],
    },
  },
  { files: tests, rules: limit(1500) },
  ...Object.entries(legacyCaps).map(([file, max]) => ({
    files: [file],
    rules: limit(max),
  })),
);
