import { describe, it } from "node:test";
import { RuleTester } from "eslint";
import tseslint from "typescript-eslint";
import plugin from "./index.mjs";

RuleTester.describe = describe;
RuleTester.it = it;
const tester = new RuleTester({
  languageOptions: {
    parser: tseslint.parser,
    parserOptions: { ecmaFeatures: { jsx: true } },
  },
});
const root = "/repo/apps/web/src/";
const filename = root + "features/accounts/form.tsx";
const bad = (code, messageId, file = filename) => ({
  code,
  filename: file,
  errors: [{ messageId }],
});
tester.run("boundaries", plugin.rules.boundaries, {
  valid: [
    {
      filename,
      code: 'import {useWriteMutation} from "../../lib/use-write-mutation";',
    },
    {
      filename,
      code: 'import {api} from "../goals"; import type {Goal} from "../goals/index";',
    },
    {
      filename,
      code: 'import {ApiError, type ApiSchemas} from "@amuniva/api-client";',
    },
    {
      filename: root + "lib/commands/goals.ts",
      code: 'apiClient.POST(path, {params:{header:{"Idempotency-Key":key}}});',
    },
    {
      filename: root + "lib/queries/goals.ts",
      code: 'useQuery({queryKey:["goals",id]});',
    },
    {
      filename: root + "lib/privacy.tsx",
      code: 'sessionStorage.removeItem("key");',
    },
    { filename, code: "useQuery({queryKey:goalsKey(id)});" },
    {
      filename: root + "lib/queries/items.ts",
      code: 'import {apiClient as client} from "@amuniva/api-client"; const {GET} = client;',
    },
    {
      filename: root + "lib/commands/items.ts",
      code: 'const {apiClient: client} = await import("@amuniva/api-client"); const {POST: send} = client;',
    },
  ],
  invalid: [
    bad(
      'import {useMutation as save} from "@tanstack/react-query";',
      "mutation",
    ),
    bad('import * as query from "@tanstack/react-query";', "mutation"),
    bad('import {apiClient as client} from "@amuniva/api-client";', "network"),
    bad('apiClient["POST"](path);', "write"),
    bad("const { POST } = apiClient;", "write"),
    bad("({ DELETE: remove } = apiClient);", "write"),
    bad(
      'import {apiClient as client} from "@amuniva/api-client"; const {PATCH: edit} = client;',
      "write",
      root + "lib/queries/items.ts",
    ),
    bad(
      'const {apiClient: client} = await import("@amuniva/api-client"); client.POST(path);',
      "network",
    ),
    bad(
      "const {apiClient: client} = await import(`@amuniva/api-client`); client.PUT(path);",
      "write",
      root + "lib/queries/items.ts",
    ),
    bad(
      'import * as api from "@amuniva/api-client"; api.apiClient.DELETE(path);',
      "write",
      root + "lib/queries/items.ts",
    ),
    bad("apiClient.DELETE(path);", "write", root + "lib/queries/items.ts"),
    bad('window["sessionStorage"].clear();', "network"),
    bad("localStorage.getItem(key);", "network"),
    bad("fetch(url);", "network"),
    bad('useQuery({queryKey:["goals"] as const});', "key"),
    bad('client.invalidateQueries({queryKey:id ? ["goals",id] : key});', "key"),
    bad('import {formatMoney} from "../../lib/format";', "privacy"),
    bad('import("../loans/private");', "feature"),
    bad('export * from "../loans/foo";', "feature"),
    bad(
      'import type {Goal} from "../features/goals";',
      "lib",
      root + "lib/api.ts",
    ),
    bad(
      'import "../../../apps/web/src/lib/api";',
      "ui",
      "/repo/packages/ui/src/index.ts",
    ),
  ],
});
tester.run("money", plugin.rules.money, {
  valid: [
    "Number(month)",
    "Number(goal.percentage)",
    "BigInt(row.amountMinor)",
    "formatMinorToDecimal(42n)",
    "amount * 100n",
    "balance - paidMinor",
    "Math.round(goal.percentage)",
    "Math.floor(amounts.length / 2)",
  ],
  invalid: [
    ...[
      "Number(invoice.amount)",
      "amount * 1",
      "1 * row.balance",
      "amount - 0",
      "Math.round(amount)",
      "Math.floor(invoice.price)",
      "Number(openingBalance)",
      "+row.totalMinor",
      "parseFloat(price)",
      "Number.parseFloat(value)",
      "value.toFixed(2)",
    ].map((code) => bad(code, "cast")),
    bad("new Intl.NumberFormat()", "intl"),
  ],
});
tester.run("translated-jsx", plugin.rules["translated-jsx"], {
  valid: [
    "<b> + / … </b>",
    "<p>{t.login}</p>",
    '<div aria-label={t.brand} role="group"/>',
  ],
  invalid: [
    "<h1>Inicio</h1>",
    '<p>{"test"}</p>',
    '<b>{ok ? t.ok : "Error"}</b>',
    "<span>{`Hello ${name}`}</span>",
    '<button aria-label="Save"/>',
  ].map((code) => bad(code, "literal")),
});
