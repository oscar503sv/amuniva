import { financeKey } from "../../lib/queries/finance";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { PageChrome, PageHeader } from "../../layout/page-header";
import {
  Alert,
  Avatar,
  Button,
  Card,
  Field,
  Icon,
  SegmentedControl,
  Select,
  SkinPicker,
} from "@amuniva/ui";
import type { AvatarIcon } from "@amuniva/ui";
import { useQueryClient } from "@tanstack/react-query";
import { use, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { ProfileHero } from "./profile-hero";
import { updateProfile } from "../../lib/commands/profile";
import type { Profile, ProfilePatch } from "../../lib/api";
import { RequestError } from "../../lib/request-error";
import { useI18n } from "../../lib/i18n";
import { profileEditKey, profileKey } from "../../lib/profile";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import "./profile.css";

const icons = {
  leaf: ["Hoja", "Leaf"],
  sprout: ["Brote", "Sprout"],
  mountain: ["Montaña", "Mountain"],
  sun: ["Sol", "Sun"],
  moon: ["Luna", "Moon"],
  wave: ["Ola", "Wave"],
  cactus: ["Cactus", "Cactus"],
  bird: ["Pájaro", "Bird"],
  fish: ["Pez", "Fish"],
  cat: ["Gato", "Cat"],
  fox: ["Zorro", "Fox"],
  owl: ["Búho", "Owl"],
  hummingbird: ["Colibrí", "Hummingbird"],
  pineapple: ["Piña", "Pineapple"],
  coffee: ["Café", "Coffee"],
} satisfies Record<AvatarIcon, [string, string]>;

const settings = {
  es: {
    personal: "Datos personales",
    manage: "Gestionar",
    manageReminders: "Gestionar recordatorios",
    enabled: "Activados",
    disabled: "Desactivados",
    customize: "Tu avatar",
    unchanged: "Sin cambios pendientes",
    changed: "Cambios sin guardar",
    saving: "Guardando cambios…",
    avatar: "Vista previa del avatar",
    icon: "Icono",
    color: "Color",
    initials: "Usar iniciales",
    defaultColor: "Usar color predeterminado",
    displayName: "Nombre para mostrar",
    nameError:
      "Escribe de 1 a 60 caracteres sin saltos de línea ni caracteres de control.",
    preferences: "Preferencias",
    searchZone: "Buscar zona horaria",
    zoneHint:
      "La zona horaria afecta a las fechas, los cortes de mes, los presupuestos y los vencimientos.",
    detected: (zone: string) => `Detectamos ${zone}, ¿usarla?`,
    week: "Inicio de semana",
    monday: "Lunes",
    sunday: "Domingo",
    hide: "Ocultar importes al abrir",
    notifications: "Notificaciones por correo",
    householdEmails:
      "Avisarme cuando alguien se una a mi hogar o salga de él, incluidos mis propios cambios.",
    marketingEmails:
      "Quiero recibir por correo novedades y ofertas de Amuniva. Puedo darme de baja cuando quiera.",
    requiredEmails:
      "Los correos de cuenta, seguridad e invitaciones se envían siempre.",
    security: "Cuenta y seguridad",
    password: "Cambiar contraseña",
    sessions: "Sesiones activas",
    data: "Exportar o eliminar datos",
    soon: "Próximamente",
    save: "Guardar cambios",
    saved: "Cambios guardados.",
  },
  en: {
    personal: "Personal details",
    manage: "Manage",
    manageReminders: "Manage reminders",
    enabled: "Enabled",
    disabled: "Disabled",
    customize: "Your avatar",
    unchanged: "No pending changes",
    changed: "Unsaved changes",
    saving: "Saving changes…",
    avatar: "Avatar preview",
    icon: "Icon",
    color: "Color",
    initials: "Use initials",
    defaultColor: "Use default color",
    displayName: "Display name",
    nameError:
      "Enter 1 to 60 characters without line breaks or control characters.",
    preferences: "Preferences",
    searchZone: "Search time zones",
    zoneHint:
      "Your time zone affects dates, month cutoffs, budgets and due dates.",
    detected: (zone: string) => `We detected ${zone}. Use it?`,
    week: "Start of week",
    monday: "Monday",
    sunday: "Sunday",
    hide: "Hide amounts on open",
    notifications: "Email notifications",
    householdEmails:
      "Tell me when someone joins or leaves my household, including my own membership changes.",
    marketingEmails:
      "I want to receive news and offers from Amuniva by email. I can unsubscribe at any time.",
    requiredEmails: "Account, security and invitation emails are always sent.",
    security: "Account and security",
    password: "Change password",
    sessions: "Active sessions",
    data: "Export or delete data",
    soon: "Coming soon",
    save: "Save changes",
    saved: "Changes saved.",
  },
};

const timeZones = Intl.supportedValuesOf?.("timeZone") ?? [];
const selectableIcons = Object.keys(icons) as AvatarIcon[];

function changedValues(profile: Profile, patch: ProfilePatch) {
  return Object.fromEntries(
    (Object.keys(patch) as (keyof ProfilePatch)[]).map((key) => [
      key,
      profile[key],
    ]),
  );
}

function TimeZoneField({
  value,
  onChange,
}: {
  value: string;
  onChange: (zone: string) => void;
}) {
  const { locale, t } = useI18n();
  const labels = settings[locale];
  const id = useId();
  const [search, setSearch] = useState("");
  const detected = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const zones = [
    ...new Set(["UTC", value, detected, ...timeZones].filter(Boolean)),
  ].sort();
  const term = search.trim().toLowerCase().replaceAll(" ", "_");
  return (
    <div className="profile-zone-fields">
      <Field
        label={labels.searchZone}
        type="search"
        value={search}
        onChange={(event) => setSearch(event.target.value)}
      />
      <div className="ui-field">
        <label htmlFor={id}>{t.timeZone}</label>
        <Select
          id={id}
          value={value}
          aria-describedby={`${id}-hint`}
          onChange={(event) => onChange(event.target.value)}
        >
          {zones
            .filter(
              (zone) => zone === value || zone.toLowerCase().includes(term),
            )
            .map((zone) => (
              <option key={zone} value={zone}>
                {zone.replaceAll("_", " ")}
              </option>
            ))}
        </Select>
        <p id={`${id}-hint`} className="page-description">
          {labels.zoneHint}
        </p>
      </div>
      {detected && detected !== value && (
        <Button
          variant="secondary"
          onClick={() => {
            onChange(detected);
            setSearch("");
          }}
        >
          {labels.detected(detected)}
        </Button>
      )}
    </div>
  );
}

export function ProfileSettings({ profile }: { profile: Profile }) {
  const { locale, t } = useI18n();
  const labels = settings[locale];
  const chrome = use(PageChrome);
  const language = locale === "es" ? 0 : 1;
  const queryClient = useQueryClient();
  const retry = useRetryWait();
  const sending = useRef(false);
  const form = useRef<HTMLFormElement>(null);
  const [draft, setDraft] = useState<ProfilePatch>({});
  const nameId = useId();
  const [nameInvalid, setNameInvalid] = useState(false);
  const [saved, setSaved] = useState(false);
  const current = { ...profile, ...draft };
  const save = useWriteMutation({
    mutationKey: profileEditKey,
    mutationFn: updateProfile,
    async onMutate(patch) {
      await queryClient.cancelQueries({ queryKey: profileKey, exact: true });
      const previous = queryClient.getQueryData<Profile>(profileKey);
      queryClient.setQueryData<Profile>(
        profileKey,
        (stored) => stored && { ...stored, ...patch },
      );
      return previous;
    },
    onError(error, patch, previous) {
      retry.block(error);
      if (previous) {
        queryClient.setQueryData<Profile>(
          profileKey,
          (stored) =>
            stored && { ...stored, ...changedValues(previous, patch) },
        );
      }
    },
    onSuccess(updated, patch) {
      queryClient.setQueryData<Profile>(
        profileKey,
        (stored) => stored && { ...stored, ...changedValues(updated, patch) },
      );
      if (patch.timeZone !== undefined) {
        void queryClient.invalidateQueries({ queryKey: financeKey });
      }
      setDraft({});
      setSaved(true);
    },
    onSettled() {
      sending.current = false;
    },
  });

  function edit(patch: ProfilePatch) {
    setDraft((previous) => ({ ...previous, ...patch }));
    setSaved(false);
    if (save.isError) save.reset();
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    if (sending.current || retry.blocked) return;
    const patch = { ...draft };
    if (typeof patch.displayName === "string") {
      const raw = patch.displayName;
      const name = raw.normalize("NFC").trim();
      if (
        /[^\p{L}\p{M}\p{N}\p{P}\p{S}\p{Zs}]/u.test(raw) ||
        [...name].length > 60 ||
        (raw !== "" && !name)
      ) {
        setNameInvalid(true);
        document.getElementById(nameId)?.focus();
        return;
      }
      patch.displayName = name || null;
    }
    retry.clear();
    sending.current = true;
    save.mutate(patch);
  }

  const dirty = Object.keys(draft).length > 0;
  return (
    <form ref={form} className="profile-settings" onSubmit={submit}>
      <PageHeader back="home">{t.profileSettings}</PageHeader>
      <ProfileHero current={current} label={labels.avatar} />
      <div className="profile-editor">
        <div className="profile-grid">
          <Card className="profile-section">
            <h2>
              <Icon name="profile" />
              {labels.personal}
            </h2>
            <fieldset
              disabled={save.isPending}
              className="profile-fields"
              aria-label={labels.personal}
            >
              <Field
                label={labels.displayName}
                id={nameId}
                autoComplete="nickname"
                value={current.displayName ?? ""}
                error={nameInvalid ? labels.nameError : undefined}
                onChange={(event) => {
                  setNameInvalid(false);
                  edit({ displayName: event.target.value });
                }}
              />
              <div className="profile-sample">
                <Avatar
                  displayName={current.displayName}
                  email={profile.email}
                  icon={current.avatarIcon}
                  color={current.avatarColor}
                />
                <div>
                  <strong>{labels.customize}</strong>
                  <span>
                    {current.avatarIcon
                      ? icons[current.avatarIcon][language]
                      : labels.initials}
                  </span>
                </div>
              </div>
              <fieldset className="profile-options">
                <legend>{labels.icon}</legend>
                <div className="profile-choices">
                  <label className="profile-choice profile-initials">
                    <input
                      type="radio"
                      name="avatar-icon"
                      aria-label={labels.initials}
                      checked={current.avatarIcon == null}
                      onChange={() =>
                        edit({ avatarIcon: null, avatarColor: null })
                      }
                    />
                    <span>
                      <Avatar
                        size="sm"
                        displayName={current.displayName}
                        email={profile.email}
                      />
                      {labels.initials}
                      <Icon name="check" />
                    </span>
                  </label>
                  {selectableIcons.map((icon) => (
                    <label
                      className="profile-choice"
                      key={icon}
                      title={icons[icon][language]}
                    >
                      <input
                        type="radio"
                        name="avatar-icon"
                        aria-label={icons[icon][language]}
                        checked={current.avatarIcon === icon}
                        onChange={() => edit({ avatarIcon: icon })}
                      />
                      <span>
                        <Avatar
                          size="sm"
                          icon={icon}
                          color={current.avatarColor}
                        />
                        <Icon name="check" />
                      </span>
                    </label>
                  ))}
                </div>
              </fieldset>
              <SkinPicker
                name="avatar-color"
                label={labels.color}
                locale={locale}
                value={current.avatarColor}
                defaultLabel={labels.defaultColor}
                disabled={current.avatarIcon == null}
                onChange={(avatarColor) => edit({ avatarColor })}
              />
            </fieldset>
          </Card>
          <Card className="profile-section">
            <h2>
              <Icon name="globe" />
              {labels.preferences}
            </h2>
            <fieldset
              className="profile-fields"
              disabled={save.isPending}
              aria-label={labels.preferences}
            >
              <div className="profile-setting">
                <span>{t.language}</span>
                <SegmentedControl
                  label={t.language}
                  value={current.preferredLocale}
                  options={[
                    { value: "es", label: t.spanish },
                    { value: "en", label: t.english },
                  ]}
                  onChange={(preferredLocale) => edit({ preferredLocale })}
                />
              </div>
              <TimeZoneField
                value={current.timeZone}
                onChange={(timeZone) => edit({ timeZone })}
              />
              <div className="profile-setting">
                <span>{labels.week}</span>
                <SegmentedControl
                  label={labels.week}
                  value={current.weekStart ?? "MONDAY"}
                  options={[
                    { value: "MONDAY", label: labels.monday },
                    { value: "SUNDAY", label: labels.sunday },
                  ]}
                  onChange={(weekStart) => edit({ weekStart })}
                />
              </div>
              <label className="profile-checkbox">
                <Icon name="eyeOff" />
                <span>{labels.hide}</span>
                <input
                  type="checkbox"
                  checked={current.hideAmountsByDefault ?? false}
                  onChange={(event) =>
                    edit({ hideAmountsByDefault: event.target.checked })
                  }
                />
              </label>
            </fieldset>
            <div className="profile-reminders">
              <Icon name="bell" />
              <div>
                {t.remindersTitle}
                <span>
                  {profile.remindersEnabled === false
                    ? labels.disabled
                    : labels.enabled}
                </span>
              </div>
              <Button
                variant="secondary"
                aria-haspopup="dialog"
                aria-label={labels.manageReminders}
                disabled={!chrome?.openReminders}
                onClick={chrome?.openReminders}
              >
                {labels.manage}
              </Button>
            </div>
          </Card>
        </div>
        <Card className="profile-section">
          <h2>
            <Icon name="bell" />
            {labels.notifications}
          </h2>
          <fieldset
            className="profile-fields"
            disabled={save.isPending}
            aria-label={labels.notifications}
          >
            <label className="profile-checkbox">
              <span>{labels.householdEmails}</span>
              <input
                type="checkbox"
                checked={current.householdEmails ?? true}
                onChange={(event) =>
                  edit({ householdEmails: event.target.checked })
                }
              />
            </label>
            <label className="profile-checkbox">
              <span>{labels.marketingEmails}</span>
              <input
                type="checkbox"
                checked={current.marketingEmails ?? false}
                onChange={(event) =>
                  edit({ marketingEmails: event.target.checked })
                }
              />
            </label>
            <p className="page-description">{labels.requiredEmails}</p>
          </fieldset>
        </Card>
        <div className="profile-save" data-active={dirty || saved || undefined}>
          <div className="profile-feedback">
            <div role="status">
              {!saved && !save.isError && !retry.wait && (
                <span>
                  <Icon name={dirty ? "edit" : "check"} />
                  {save.isPending
                    ? labels.saving
                    : dirty
                      ? labels.changed
                      : labels.unchanged}
                </span>
              )}
            </div>
            {save.isError && !retry.wait && (
              <RequestError
                error={save.error}
                onRetry={() => form.current?.requestSubmit()}
              />
            )}
            <RetryWait wait={retry.wait} />
            <Alert tone="success">{saved ? labels.saved : undefined}</Alert>
          </div>
          <Button
            type="submit"
            icon="check"
            busy={save.isPending}
            disabled={retry.blocked || !dirty}
          >
            {labels.save}
          </Button>
        </div>
      </div>
      <Card className="profile-section profile-security">
        <h2>
          <Icon name="lock" />
          {labels.security}
        </h2>
        <ul>
          {(
            [
              [labels.password, "lock"],
              [labels.sessions, "clock"],
              [labels.data, "archive"],
            ] as const
          ).map(([item, icon]) => (
            <li className="profile-security-item" key={item}>
              <Button disabled variant="quiet" icon={icon}>
                {item}
              </Button>
              <span>{labels.soon}</span>
            </li>
          ))}
        </ul>
      </Card>
    </form>
  );
}
