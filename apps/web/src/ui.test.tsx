import {
  Alert,
  AppShell,
  Button,
  Card,
  DateInput,
  Dialog,
  DialogCancel,
  type DialogHandle,
  EmptyState,
  Field,
  Icon,
  LoadingState,
  LoadingGroup,
  keepDialogFocus,
  PasswordField,
  SegmentedControl,
  Select,
  Skeleton,
} from "@amuniva/ui";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { createRef } from "react";
import { beforeAll, expect, it, vi } from "vitest";

it("associates a field with its label, hint, and live validation error", () => {
  render(
    <Field
      label="Correo"
      hint="Usa tu correo personal"
      error="Introduce un correo válido"
    />,
  );
  const input = screen.getByRole("textbox", { name: "Correo" });
  expect(input).toHaveAccessibleDescription(
    "Usa tu correo personal Introduce un correo válido",
  );
  expect(input).toHaveAttribute("aria-invalid", "true");
  expect(
    screen.getByText("Introduce un correo válido").parentElement,
  ).toHaveAttribute("aria-live", "polite");
});

it("keeps picker labels, refs and submitted values on the native controls", () => {
  const account = createRef<HTMLSelectElement>();
  const date = createRef<HTMLInputElement>();
  const { container } = render(
    <form aria-label="Filtros">
      <label htmlFor="account">
        Cuenta
        <Select id="account" ref={account} name="account">
          <option value="">Todos</option>
          <option value="cash">Efectivo</option>
        </Select>
      </label>
      <label htmlFor="since">Desde</label>
      <DateInput ref={date} id="since" name="since" min="1970-01-01" />
    </form>,
  );
  const select = screen.getByRole("combobox", { name: "Cuenta" });
  const input = screen.getByLabelText("Desde");
  expect(account.current).toBe(select);
  expect(date.current).toBe(input);
  expect(input).toHaveAttribute("type", "date");
  expect(input).toHaveAttribute("min", "1970-01-01");
  fireEvent.change(select, { target: { value: "cash" } });
  fireEvent.change(input, { target: { value: "2026-12-01" } });
  const form = screen.getByRole<HTMLFormElement>("form");
  expect(Object.fromEntries(new FormData(form))).toEqual({
    account: "cash",
    since: "2026-12-01",
  });
  expect(container.querySelectorAll('svg[aria-hidden="true"]')).toHaveLength(2);
  expect(container.querySelector("style, [style]")).toBeNull();
});

it("forwards picker validation and disabled states without extra tab stops", () => {
  render(
    <>
      <Select aria-label="Cuenta" disabled />
      <DateInput
        aria-label="Hasta"
        aria-invalid="true"
        aria-describedby="range"
      />
      <span id="range">Rango inválido</span>
    </>,
  );
  expect(screen.getByRole("combobox")).toBeDisabled();
  const date = screen.getByLabelText("Hasta");
  expect(date).toBeInvalid();
  expect(date).toHaveAccessibleDescription("Rango inválido");
  expect(screen.queryByRole("button")).toBeNull();
});

it("toggles password visibility accessibly and resets when asked", () => {
  const { rerender } = render(
    <PasswordField
      label="Contraseña"
      showPasswordLabel="Mostrar contraseña"
      hidePasswordLabel="Ocultar contraseña"
      resetKey={0}
    />,
  );
  const input = screen.getByLabelText("Contraseña");
  expect(input).toHaveAttribute("type", "password");
  const toggle = screen.getByRole("button", { name: "Mostrar contraseña" });
  expect(toggle).toHaveAttribute("type", "button");
  expect(toggle).toHaveAttribute("aria-controls", input.id);
  fireEvent.click(toggle);
  expect(input).toHaveAttribute("type", "text");
  expect(
    screen.getByRole("button", { name: "Ocultar contraseña" }),
  ).toBeVisible();
  rerender(
    <PasswordField
      label="Contraseña"
      showPasswordLabel="Mostrar contraseña"
      hidePasswordLabel="Ocultar contraseña"
      resetKey={1}
    />,
  );
  expect(input).toHaveAttribute("type", "password");
  expect(
    screen.getByRole("button", { name: "Mostrar contraseña" }),
  ).toBeVisible();
});

it("retains an accessible name and blocks clicks while sending", () => {
  const action = vi.fn();
  const { rerender } = render(
    <Button onClick={action} busy>
      Guardar
    </Button>,
  );
  const button = screen.getByRole("button", { name: "Guardar" });
  expect(button).toHaveAttribute("aria-busy", "true");
  expect(button).toHaveAttribute("aria-disabled", "true");
  fireEvent.click(button);
  expect(action).not.toHaveBeenCalled();
  rerender(<Button onClick={action}>Guardar</Button>);
  fireEvent.click(button);
  expect(action).toHaveBeenCalledOnce();
});

it("exposes landmarks, the skip target, and live alerts", () => {
  render(
    <AppShell
      brand="Amuniva"
      navigation="Inicio"
      navigationLabel="Principal"
      actions={<Button>Salir</Button>}
      skipLabel="Saltar"
    >
      <Card>
        <Skeleton />
        <Alert>Revisa los campos</Alert>
      </Card>
    </AppShell>,
  );
  expect(
    screen.getByRole("navigation", { name: "Principal" }),
  ).toHaveTextContent("Inicio");
  expect(screen.getByRole("main")).toHaveAttribute("id", "main-content");
  expect(screen.getByRole("link", { name: "Saltar" })).toHaveAttribute(
    "href",
    "#main-content",
  );
  expect(screen.getByText("Revisa los campos").parentElement).toHaveAttribute(
    "aria-live",
    "assertive",
  );
});

it("renders a segmented radiogroup with native radio semantics", () => {
  const onChange = vi.fn();
  const options = [
    { value: "es", label: "ES", ariaLabel: "Español" },
    { value: "en", label: "EN", ariaLabel: "English" },
  ] as const;
  const { rerender } = render(
    <SegmentedControl
      label="Idioma"
      value="es"
      options={options}
      onChange={onChange}
    />,
  );
  const group = screen.getByRole("radiogroup", { name: "Idioma" });
  expect(group).toBeVisible();
  expect(group).toHaveAttribute("data-count", "2");
  expect(group).toHaveAttribute("data-selected", "0");
  expect(group.querySelector(".ui-segmented__thumb")).not.toHaveAttribute(
    "style",
  );
  const spanish = screen.getByRole("radio", { name: "Español" });
  const english = screen.getByRole("radio", { name: "English" });
  expect(spanish).toBeChecked();
  expect(english).not.toBeChecked();
  fireEvent.click(english);
  expect(onChange).toHaveBeenCalledWith("en");

  rerender(
    <SegmentedControl
      label="Idioma"
      value="en"
      options={options}
      onChange={onChange}
      disabled
    />,
  );
  expect(screen.getByRole("radio", { name: "English" })).toBeChecked();
  expect(screen.getByRole("radio", { name: "Español" })).toBeDisabled();
});

it("keeps segmented choices named, described and selectable without inline styles", () => {
  const onChange = vi.fn();
  const { container } = render(
    <>
      <SegmentedControl
        name="kind"
        label="Tipo"
        value="a"
        errorId="kind-error"
        options={["a", "b", "c", "d"].map((value) => ({ value, label: value }))}
        onChange={onChange}
      />
      <p id="kind-error">Elige un tipo</p>
    </>,
  );
  expect(screen.getByRole("radiogroup")).toHaveAccessibleDescription(
    "Elige un tipo",
  );
  const choice = screen.getByRole("radio", { name: "d" });
  expect(choice).toHaveAttribute("name", "kind");
  fireEvent.click(choice);
  expect(onChange).toHaveBeenCalledWith("d");
  expect(container.querySelector("style, [style]")).toBeNull();
});

it("keeps icons decorative and the password toggle disabled with its field", () => {
  const { container } = render(
    <>
      <PasswordField
        label="Clave"
        disabled
        showPasswordLabel="Mostrar"
        hidePasswordLabel="Ocultar"
      />
      <EmptyState icon="wallet">
        <p>Sin cuentas</p>
      </EmptyState>
      <Button icon="plus">Crear cuenta</Button>
      <Alert tone="success">Guardada</Alert>
    </>,
  );
  expect(screen.getByRole("button", { name: "Mostrar" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "Crear cuenta" })).toBeEnabled();
  expect(screen.getByText("Sin cuentas")).toBeVisible();
  expect(screen.getByText("Guardada").parentElement).toHaveAttribute(
    "aria-live",
    "polite",
  );
  expect(container.querySelector("svg:not([aria-hidden=true])")).toBeNull();
});

beforeAll(() => {
  // JSDOM lacks the native modal methods. Keep focus and cancel events real.
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
});

it("names modal dialogs and respects pending close guards for both close paths", () => {
  const close = vi.fn();
  const modal = (pending: boolean) => (
    <Dialog
      title="Asignar"
      closeLabel="Cerrar"
      onClose={close}
      closeDisabled={pending}
      focusKey="assign"
    >
      <p>Detalle</p>
    </Dialog>
  );
  const { rerender } = render(modal(true));
  const dialog = screen.getByRole("dialog", { name: "Asignar" });
  expect(screen.getByRole("heading")).toHaveFocus();
  fireEvent(dialog, new Event("cancel", { cancelable: true }));
  const button = screen.getByRole("button", { name: "Cerrar" });
  expect(button).toBeDisabled();
  expect(button).toHaveTextContent(/^$/);
  fireEvent.click(button);
  expect(close).not.toHaveBeenCalled();
  rerender(modal(false));
  fireEvent(dialog, new Event("cancel", { cancelable: true }));
  expect(close).toHaveBeenCalledOnce();
  fireEvent.click(screen.getByRole("button", { name: "Cerrar" }));
  expect(close).toHaveBeenCalledTimes(2);
});

it.each(["X", "Escape", "Cancel", "success"] as const)(
  "waits for the exit animation when closing via %s",
  (path) => {
    vi.useFakeTimers();
    vi.stubGlobal(
      "matchMedia",
      vi.fn(() => ({ matches: true })),
    );
    try {
      const close = vi.fn();
      const saved = vi.fn();
      const ref = createRef<DialogHandle>();
      const { rerender } = render(
        <Dialog ref={ref} title="Edit" closeLabel="Close" onClose={close}>
          <DialogCancel>Cancel</DialogCancel>
        </Dialog>,
      );
      const dialog = screen.getByRole("dialog");
      if (path === "success") {
        rerender(
          <Dialog
            ref={ref}
            title="Edit"
            closeLabel="Close"
            onClose={close}
            closeDisabled
          >
            <DialogCancel>Cancel</DialogCancel>
          </Dialog>,
        );
        act(() => ref.current?.close(saved));
      } else if (path === "Escape") {
        fireEvent(dialog, new Event("cancel", { cancelable: true }));
      } else {
        fireEvent.click(
          screen.getByRole("button", {
            name: path === "X" ? "Close" : "Cancel",
          }),
        );
      }
      expect(dialog).toHaveAttribute("open");
      expect(dialog).toHaveAttribute("data-closing", "true");
      expect(close).not.toHaveBeenCalled();
      expect(saved).not.toHaveBeenCalled();

      const target = path === "success" ? saved : close;
      if (path === "Escape") {
        act(() => vi.advanceTimersByTime(250));
      } else {
        const exit = new Event("animationend", { bubbles: true });
        Object.defineProperty(exit, "animationName", {
          value: "ui-dialog-exit",
        });
        fireEvent(screen.getByRole("heading"), exit);
        expect(target).not.toHaveBeenCalled();
        fireEvent(dialog, exit);
        act(() => vi.advanceTimersByTime(250));
      }
      expect(target).toHaveBeenCalledOnce();
    } finally {
      vi.unstubAllGlobals();
      vi.useRealTimers();
    }
  },
);

it("closes immediately and restores opener focus with reduced motion", () => {
  vi.stubGlobal(
    "matchMedia",
    vi.fn((query: string) => ({
      matches: query === "(prefers-reduced-motion: reduce)",
    })),
  );
  try {
    const opener = <Button>Open</Button>;
    const { rerender } = render(opener);
    const open = screen.getByRole("button", { name: "Open" });
    open.focus();
    rerender(
      <>
        {opener}
        <Dialog
          title="Edit"
          closeLabel="Close"
          focusKey="edit"
          onClose={() => rerender(opener)}
        >
          <DialogCancel>Cancel</DialogCancel>
        </Dialog>
      </>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(open).toHaveFocus();
  } finally {
    vi.unstubAllGlobals();
  }
});

it("announces loading outside the inert skeletons", () => {
  const { container } = render(<LoadingState label="Cargando…" />);
  const status = screen.getByRole("status");
  expect(status).toHaveTextContent("Cargando…");
  expect(status.closest("[aria-busy=true], [inert]")).toBeNull();
  expect(
    container.querySelectorAll("[aria-busy=true][aria-hidden=true][inert]"),
  ).toHaveLength(2);
});

it("describes errors only while they apply", () => {
  const { rerender } = render(
    <Field label="Nombre" required error="Completa este campo" />,
  );
  const input = screen.getByLabelText("Nombre");
  expect(input).toHaveAccessibleDescription("Completa este campo");
  rerender(<Field label="Nombre" required />);
  expect(input).toHaveAttribute("aria-invalid", "false");
  expect(input).not.toHaveAttribute("aria-describedby");
});

it("shows a useful empty state with a named action and decorative icon", () => {
  const create = vi.fn();
  const { container } = render(
    <EmptyState
      icon="wallet"
      title="Sin cuentas"
      description="Agrega una cuenta para empezar."
      action={<Button onClick={create}>Crear tu primera cuenta</Button>}
    />,
  );
  expect(screen.getByText("Sin cuentas")).toBeVisible();
  expect(screen.getByText("Agrega una cuenta para empezar.")).toBeVisible();
  expect(container.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  fireEvent.click(
    screen.getByRole("button", { name: "Crear tu primera cuenta" }),
  );
  expect(create).toHaveBeenCalledOnce();
});

it("wraps dialog focus in both directions and returns it after Escape", () => {
  const modal = (
    <Dialog
      title="Editar"
      closeLabel="Cerrar"
      focusKey="edit"
      onClose={() => rerender(opener)}
    >
      <Field label="Nombre" />
    </Dialog>
  );
  const opener = <Button>Abrir</Button>;
  const { rerender } = render(opener);
  const open = screen.getByRole("button", { name: "Abrir" });
  open.focus();
  rerender(
    <>
      {opener}
      {modal}
    </>,
  );
  const dialog = screen.getByRole("dialog");
  const close = screen.getByRole("button", { name: "Cerrar" });
  const input = screen.getByRole("textbox", { name: "Nombre" });
  for (const element of [close, input]) {
    vi.spyOn(element, "getClientRects").mockReturnValue([
      { width: 44 },
    ] as unknown as DOMRectList);
  }
  input.focus();
  fireEvent.keyDown(input, { key: "Tab" });
  expect(close).toHaveFocus();
  fireEvent.keyDown(close, { key: "Tab", shiftKey: true });
  expect(input).toHaveFocus();
  fireEvent(dialog, new Event("cancel", { cancelable: true }));
  expect(open).toHaveFocus();
});

it.each([
  ["Before", true, "Last"],
  ["Before", false, "Before"],
  ["Between", true, "Between"],
  ["Between", false, "Between"],
  ["After", true, "After"],
  ["After", false, "First"],
] as const)(
  "handles Tab from %s with Shift=%s according to DOM order",
  (start, shiftKey, target) => {
    render(
      <dialog open onKeyDown={keepDialogFocus}>
        <p tabIndex={-1}>Before</p>
        <button type="button">First</button>
        <p tabIndex={-1}>Between</p>
        <button type="button">Last</button>
        <p tabIndex={-1}>After</p>
      </dialog>,
    );
    for (const button of screen.getAllByRole("button")) {
      vi.spyOn(button, "getClientRects").mockReturnValue([
        { width: 44 },
      ] as unknown as DOMRectList);
    }
    const current = screen.getByText(start);
    current.focus();
    // JSDOM does not move focus on unhandled Tab events.
    expect(fireEvent.keyDown(current, { key: "Tab", shiftKey })).toBe(
      start === target,
    );
    expect(screen.getByText(target)).toHaveFocus();
  },
);

it("renders decorative shared icons including the star path", () => {
  const { container } = render(<Icon name="star" />);
  const icon = container.querySelector("svg.ui-icon");
  expect(icon).toHaveAttribute("aria-hidden", "true");
  expect(icon).toHaveAttribute("fill", "none");
  expect(icon?.querySelector("path")?.getAttribute("d")).toBeTruthy();
});

it("reserves the list and card layout, delaying the shapes and announcing the group only once", () => {
  vi.useFakeTimers();
  try {
    const { container, unmount } = render(
      <LoadingGroup>
        <LoadingState label="Cargando…" layout="list" />
        <LoadingState label="Cargando…" layout="card" />
      </LoadingGroup>,
    );
    const status = screen.getByRole("status");
    expect(status).toHaveTextContent("Cargando…");
    expect(status.closest("[inert], [aria-busy=true]")).toBeNull();
    const row = container.querySelector(".ui-skeleton--row");
    expect(row).toHaveAttribute("aria-hidden", "true");
    expect(row?.parentElement).toHaveAttribute("aria-busy", "true");
    act(() => vi.advanceTimersByTime(174));
    expect(row?.parentElement).toHaveAttribute("data-visible", "false");
    act(() => vi.advanceTimersByTime(1));
    expect(row?.parentElement).toHaveAttribute("data-visible", "true");
    expect(container.querySelector(".ui-skeleton--card")).toHaveAttribute(
      "inert",
    );
    unmount();
  } finally {
    vi.useRealTimers();
  }
});
