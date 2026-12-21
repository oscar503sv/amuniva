import { randomUUID } from "node:crypto";
import { execFileSync } from "node:child_process";
import { expect, test } from "@playwright/test";
import {
  audit,
  member,
  origin,
  pauseHouseholdAnimations,
  send,
  mailToken,
} from "./household-helpers.mjs";

test.use({
  baseURL: origin,
  locale: "es-SV",
  launchOptions: { executablePath: process.env.CHROMIUM_PATH },
});

test("personal export is accessible and excludes the other member", async ({
  page,
  browser,
}) => {
  const partner = await browser.newContext({ baseURL: origin });
  try {
    const password = randomUUID();
    const [me, other] = await Promise.all([
      member(page, password),
      member(partner),
    ]);
    const home = await send(page, "households", { name: "Casa" });
    const invitation = await send(page, "spaces/" + home.id + "/invitations", {
      email: other.email,
    });
    await send(
      partner,
      "household-invitations/" + invitation.id + "/accept",
      {},
      204,
    );
    await send(partner, "spaces/" + other.space + "/accounts", {
      type: "BANK",
      name: "FOREIGN-ACCOUNT",
      openingBalance: "1",
    });
    await pauseHouseholdAnimations(page);
    await page.goto("/app/settings/profile");
    const trigger = page.getByRole("button", { name: "Exportar mis datos" });
    await expect(trigger).toBeVisible();
    await audit(page, "Perfil");
    await trigger.click();
    const dialog = page.getByRole("dialog", { name: "Exportar mis datos" });
    const field = dialog.getByLabel("Contraseña actual", { exact: true });
    await expect(field).toBeVisible();
    await audit(page, "Exportar (animación)", true);
    await field.fill(password);
    const button = dialog.getByRole("button", { name: "Descargar ZIP" });
    await button.hover();
    await audit(page, "Exportar (hover)");
    const ready = page.waitForEvent("download");
    await button.click();
    const file = await ready;
    expect(file.suggestedFilename()).toMatch(
      /^amuniva-\d{4}-\d{2}-\d{2}\.zip$/,
    );
    await expect(dialog).toBeHidden();
    // Check every uncompressed member, without writing private data to the report.
    execFileSync(
      "python3",
      [
        "-c",
        `
import json,sys,zipfile
owner,foreign=json.load(sys.stdin)
with zipfile.ZipFile(sys.argv[1]) as z:
    data=json.loads(z.read("data.json"))
    assert data["export_version"]==1 and data["profile"][0]["email"]==owner
    assert data["legal_acceptances"][0]["source"]=="registration"
    assert data["households"][0]["name"]=="Casa"
    assert {"profile","accounts","cards","loans","movements","goals","postings","shared_expenses","settlements"} <= data.keys()
    assert set(z.namelist())=={"README.txt","data.json"}|{k+".csv" for k,v in data.items() if isinstance(v,list)}
    for entry in z.namelist():
        body=z.read(entry)
        assert foreign.encode() not in body and b"FOREIGN-ACCOUNT" not in body
        if entry.endswith(".csv"): assert body.startswith(bytes.fromhex("efbbbf"))
`,
        await file.path(),
      ],
      { input: JSON.stringify([me.email, other.email]) },
    );
    await mailToken(me.email, /(Se inició una descarga)/);
  } finally {
    await partner.close();
  }
});
