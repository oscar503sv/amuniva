import path from "node:path";

const rule = (messages, create) => ({
  meta: { type: "problem", schema: [], messages },
  create,
});
const prop = (node) =>
  node.computed ? node.property.value : node.property.name;
const fileName = (context) => context.filename.replaceAll("\\", "/");
const writeMethods = new Set(["POST", "PUT", "PATCH", "DELETE"]);
const globalObjects = new Set(["window", "globalThis", "self"]);
const browserIO = new Set([
  "localStorage",
  "sessionStorage",
  "indexedDB",
  "fetch",
  "XMLHttpRequest",
  "WebSocket",
  "EventSource",
  "sendBeacon",
]);

const boundaries = rule(
  {
    network:
      "Move network and browser storage access to the app’s src/lib. Use a typed query or command.",
    write:
      "Define writes in lib/commands and pass Idempotency-Key via personalWrite or idempotentWrite where required by OpenAPI.",
    mutation:
      "Use useWriteMutation from lib/use-write-mutation to lock duplicate submissions.",
    feature:
      "Import only the public index of another feature. Shared code belongs in lib.",
    lib: "lib cannot depend on features. Move shared contracts and utilities into lib.",
    ui: "packages/ui must be independent of the apps. Pass data through props.",
    key: "Use a query key factory from lib/queries instead of an inline array.",
    privacy: "Use useMoneyFormat so hidden amounts remain private.",
  },
  (context) => {
    const file = fileName(context);
    const lib = /\/apps\/(?:web|console)\/src\/lib\//.test(file);
    const commands = file.includes("/lib/commands/");
    const feature = file.match(/\/features\/([^/]+)\//)?.[1];
    const report = (node, messageId) => context.report({ node, messageId });
    const clients = new Set(["apiClient"]);
    function dependency(node) {
      const source = node.source;
      const spec =
        source?.type === "TemplateLiteral" && !source.expressions.length
          ? source.quasis[0].value.cooked
          : source?.value;
      if (typeof spec !== "string") return;
      const target = spec.startsWith(".")
        ? path.posix.resolve(path.posix.dirname(file), spec)
        : spec;
      if (
        file.includes("/packages/ui/") &&
        /(?:^@amuniva\/(?:web|console)|(?:^|\/)apps\/(?:web|console))(?:\/|$)/.test(
          target,
        )
      )
        report(node, "ui");
      const other = target.match(/(?:^|\/)features\/([^/]+)(?:\/(.*))?$/);
      if (other && lib) report(node, "lib");
      if (
        other &&
        feature &&
        other[1] !== feature &&
        other[2] &&
        !/^index(?:\.tsx?)?$/.test(other[2])
      )
        report(node, "feature");
      const imports =
        node.specifiers?.map((s) => s.imported?.name ?? s.local?.name ?? "*") ??
        [];
      const wildcard =
        !imports.length ||
        node.specifiers.some((s) => s.type === "ImportNamespaceSpecifier");
      if (
        !lib &&
        spec === "@tanstack/react-query" &&
        (wildcard || imports.includes("useMutation"))
      )
        report(node, "mutation");
      if (spec === "@amuniva/api-client") {
        if (!lib && (wildcard || imports.includes("apiClient")))
          report(node, "network");
        // A namespace or dynamic import exposes all write methods under
        // arbitrary aliases. Require a named client import in read modules.
        if (lib && !commands && wildcard && node.importKind !== "type")
          report(node, "write");
        for (const s of node.specifiers ?? [])
          if (s.imported?.name === "apiClient") clients.add(s.local.name);
      }
      if (!file.endsWith("/lib/privacy.tsx") && imports.includes("formatMoney"))
        report(node, "privacy");
    }
    return {
      ImportDeclaration: dependency,
      ExportNamedDeclaration: dependency,
      ExportAllDeclaration: dependency,
      ImportExpression: dependency,
      Identifier(node) {
        if (lib || !browserIO.has(node.name)) return;
        if (
          node.parent.type === "MemberExpression" &&
          node.parent.property === node &&
          !node.parent.computed
        )
          return;
        if (
          node.parent.type === "Property" &&
          node.parent.key === node &&
          !node.parent.computed
        )
          return;
        report(node, "network");
      },
      ObjectPattern(node) {
        if (commands) return;
        const source = node.parent.init ?? node.parent.right;
        if (!clients.has(source?.name)) return;
        for (const entry of node.properties) {
          if (entry.type !== "Property") continue;
          const name = entry.computed
            ? entry.key.value
            : (entry.key.name ?? entry.key.value);
          if (writeMethods.has(name)) report(entry, "write");
        }
      },
      MemberExpression(node) {
        const name = prop(node);
        if (
          !lib &&
          (globalObjects.has(node.object.name) ||
            node.object.name === "navigator") &&
          browserIO.has(name)
        )
          report(node, "network");
        if (
          !commands &&
          clients.has(node.object.name) &&
          writeMethods.has(name)
        )
          report(node, "write");
        if (!lib && name === "useMutation") report(node, "mutation");
      },
      Property(node) {
        if (
          !file.includes("/lib/queries/") &&
          (node.key.name ?? node.key.value) === "queryKey"
        ) {
          const inline = (v) =>
            v.type === "ArrayExpression" ||
            (v.type === "ConditionalExpression" &&
              (inline(v.consequent) || inline(v.alternate))) ||
            (v.type === "TSAsExpression" && inline(v.expression));
          if (inline(node.value)) report(node, "key");
        }
      },
    };
  },
);

const money = rule(
  {
    cast: "Keep money as MoneyString or bigint minor units. Use parseAmountToMinor, usdMinor or useMoneyFormat.",
    intl: "Use useMoneyFormat for amounts and lib/format for numeric formatting.",
  },
  (context) => {
    const report = (node) => context.report({ node, messageId: "cast" });
    const monetary = (node) =>
      node &&
      /amount|balance|minor|money|price|cost|principal|debt|fee|spent|creditLimit|total|earmark|available|paymentAmount/i.test(
        context.sourceCode.getText(node),
      );
    const moneyReference = (node) =>
      node.type === "Identifier"
        ? monetary(node)
        : node.type === "MemberExpression" && monetary(node.property);
    const numberLiteral = (node) =>
      node.type === "Literal" && typeof node.value === "number";
    return {
      BinaryExpression(node) {
        if (!["-", "*", "/", "%", "**"].includes(node.operator)) return;
        if (
          (moneyReference(node.left) && numberLiteral(node.right)) ||
          (moneyReference(node.right) && numberLiteral(node.left))
        )
          report(node);
      },
      CallExpression(node) {
        const call = node.callee;
        const name = call.type === "MemberExpression" ? prop(call) : call.name;
        if (
          name === "toFixed" ||
          name === "parseFloat" ||
          (call.object?.name === "Math" &&
            node.arguments.some(moneyReference)) ||
          (name === "Number" && monetary(node.arguments[0]))
        )
          report(node);
      },
      UnaryExpression(node) {
        if (node.operator === "+" && monetary(node.argument)) report(node);
      },
      MemberExpression(node) {
        if (
          node.object.name === "Intl" &&
          prop(node) === "NumberFormat" &&
          !/\/lib\/(format|money)\.ts$/.test(fileName(context))
        )
          context.report({ node, messageId: "intl" });
      },
    };
  },
);

const copy = rule(
  {
    literal:
      "Translate visible text and accessible labels via useI18n and lib/catalogs.",
  },
  (context) => {
    function check(node) {
      if (!node) return;
      if (node.type === "JSXExpressionContainer") check(node.expression);
      if (node.type === "ConditionalExpression") {
        check(node.consequent);
        check(node.alternate);
      }
      if (node.type === "LogicalExpression") check(node.right);
      if (node.type === "TemplateLiteral") node.quasis.forEach(check);
      const text =
        node.type === "TemplateElement" ? node.value.cooked : node.value;
      if (typeof text === "string" && /\p{L}/u.test(text))
        context.report({ node, messageId: "literal" });
    }
    return {
      JSXText: check,
      JSXExpressionContainer(node) {
        if (["JSXElement", "JSXFragment"].includes(node.parent.type))
          check(node);
      },
      JSXAttribute(node) {
        if (
          [
            "aria-label",
            "alt",
            "title",
            "placeholder",
            "label",
            "aria-description",
            "aria-valuetext",
          ].includes(node.name.name)
        )
          check(node.value);
      },
    };
  },
);

export default { rules: { boundaries, money, "translated-jsx": copy } };
