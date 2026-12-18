import {
  Alert,
  AppShell,
  Button,
  Card,
  Field,
  PasswordField,
  Skeleton,
} from "@amuniva/ui";
import { fireEvent, render, screen } from "@testing-library/react";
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
