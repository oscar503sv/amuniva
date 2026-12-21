import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeAll, expect, it, vi } from "vitest";
import { I18n } from "../lib/i18n";
import { legalVersion } from "../lib/legal";
import LegalCheckbox from "./legal-checkbox";
import { LegalLinks } from "./legal-links";

beforeAll(() => {
  // JSDOM does not implement native dialog opening and closing.
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function () {
    this.open = false;
  };
});

it.each([
  [
    "es",
    "terms",
    "Términos",
    "Qué ofrece Amuniva",
    "Abrir en página completa (se abre en una pestaña nueva)",
  ],
  [
    "es",
    "privacy",
    "Política de privacidad",
    "Quién trata tus datos",
    "Abrir en página completa (se abre en una pestaña nueva)",
  ],
  [
    "en",
    "terms",
    "Terms",
    "What Amuniva offers",
    "Open full page (opens in a new tab)",
  ],
  [
    "en",
    "privacy",
    "Privacy Policy",
    "Who processes your data",
    "Open full page (opens in a new tab)",
  ],
] as const)(
  "reads %s %s in place and restores focus",
  async (locale, kind, name, section, fullPage) => {
    const change = vi.fn();
    render(
      <I18n initial={locale}>
        <LegalCheckbox disabled={false} onChange={change} />
      </I18n>,
    );
    const checkbox = screen.getByRole("checkbox");
    const checked = kind === "privacy";
    if (checked) fireEvent.click(checkbox);
    const opener = screen.getByRole("link", { name });
    const href = "/" + kind + "?lang=" + locale;
    expect(opener).toHaveAttribute("href", href);
    opener.focus();
    expect(fireEvent.click(opener)).toBe(false);
    const dialog = screen.getByRole("dialog", { name });
    const reader = within(dialog);
    expect(reader.getByRole("heading", { name, level: 2 })).toHaveFocus();
    expect(
      await reader.findByRole("heading", { name: section, level: 3 }),
    ).toBeVisible();
    expect(reader.getByText(legalVersion)).toBeVisible();
    const full = reader.getByRole("link", { name: fullPage });
    expect(full).toHaveAttribute("href", href);
    expect(full).toHaveAttribute("target", "_blank");
    if (kind === "privacy") {
      // Escape dispatches a native cancel event on a modal dialog.
      fireEvent(dialog, new Event("cancel", { cancelable: true }));
    } else {
      fireEvent.click(
        reader.getByRole("button", {
          name: locale === "es" ? "Cerrar" : "Close",
        }),
      );
    }
    expect(dialog).not.toBeInTheDocument();
    expect(opener).toHaveFocus();
    expect(checkbox).toHaveProperty("checked", checked);
    expect(change).toHaveBeenCalledTimes(checked ? 1 : 0);
  },
);

it("leaves modified clicks and standalone legal links to the browser", () => {
  render(
    <I18n initial="en">
      <LegalCheckbox disabled={false} />
      <LegalLinks />
    </I18n>,
  );
  const [opener, footer] = screen.getAllByRole("link", { name: "Terms" });
  for (const options of [
    { ctrlKey: true },
    { metaKey: true },
    { shiftKey: true },
    { altKey: true },
    { button: 1 },
  ])
    expect(fireEvent.click(opener!, options)).toBe(true);
  expect(fireEvent.click(footer!)).toBe(true);
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
});
