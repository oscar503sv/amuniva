import {
  Alert,
  AppShell,
  Button,
  Card,
  DateInput,
  Dialog,
  EmptyState,
  Field,
  LoadingState,
  PasswordField,
  SegmentedControl,
  Select,
  Skeleton,
} from "@amuniva/ui";
import { fireEvent, render, screen } from "@testing-library/react";
import { createRef } from "react";
import { expect, it, vi } from "vitest";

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

it("names modal dialogs and respects pending close guards for both close paths", () => {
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
  expect(screen.getByRole("button", { name: "Cerrar" })).toBeDisabled();
  expect(close).not.toHaveBeenCalled();
  rerender(modal(false));
  fireEvent(dialog, new Event("cancel", { cancelable: true }));
  expect(close).toHaveBeenCalledOnce();
  fireEvent.click(screen.getByRole("button", { name: "Cerrar" }));
  expect(close).toHaveBeenCalledTimes(2);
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
