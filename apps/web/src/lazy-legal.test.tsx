import { setTestFetch } from "./features/movement-form/test-request";
import { act, fireEvent, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { showLogin } from "./lazy-routes.test-support";

let releaseCheckbox: () => void;
const checkboxChunk = new Promise<void>((resolve) => {
  releaseCheckbox = resolve;
});
vi.mock("./layout/legal-checkbox", async (importOriginal) => {
  await checkboxChunk;
  return importOriginal();
});
vi.mock("./legal/document", () => {
  throw new Error("Document chunk unavailable");
});

it("keeps registration usable while the checkbox loads and when the document fails", async () => {
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function () {
    this.open = false;
  };

  setTestFetch(async () =>
    Response.json({
      invitationRequired: false,
      supportEmail: "help@example.test",
    }),
  );
  const router = showLogin();
  await screen.findByRole("heading", { name: "Sign in" });
  await act(() => router.navigate({ to: "/register" }));
  const email = await screen.findByLabelText("Email address");
  fireEvent.change(email, { target: { value: "user@example.test" } });
  for (const label of ["Password", "Confirm password"])
    fireEvent.change(screen.getByLabelText(label), {
      target: { value: "valid password" },
    });
  const submit = screen.getByRole("button", { name: "Create account" });
  expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
  fireEvent.click(submit);
  expect(fetch).not.toHaveBeenCalled();

  releaseCheckbox();
  const checkbox = await screen.findByRole("checkbox");
  fireEvent.click(checkbox);
  const opener = within(email.closest("form")!).getByRole("link", {
    name: "Terms",
  });
  fireEvent.click(opener);
  const dialog = within(screen.getByRole("dialog", { name: "Terms" }));
  expect(await dialog.findByRole("alert")).toHaveTextContent(
    "This page could not be loaded.",
  );
  expect(dialog.getByRole("link", { name: /Open full page/ })).toHaveAttribute(
    "href",
    "/terms?lang=en",
  );
  fireEvent.click(dialog.getByRole("button", { name: "Close" }));
  expect(opener).toHaveFocus();
  expect(checkbox).toBeChecked();
  expect(email).toHaveValue("user@example.test");
  vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 202 }));
  fireEvent.click(submit);
  expect(
    await screen.findByRole("heading", { name: "Check your email" }),
  ).toBeVisible();
});
