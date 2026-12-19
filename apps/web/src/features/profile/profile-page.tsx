import { skins } from "@amuniva/design-tokens";
import {
  Alert,
  Avatar,
  Button,
  Card,
  Field,
  Icon,
  SegmentedControl,
} from "@amuniva/ui";
import type { AvatarIcon } from "@amuniva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { VerificationResend } from "../../auth";
import { updateProfile } from "../../lib/api";
import type { Profile, ProfilePatch } from "../../lib/api";
import { errorMessage } from "../../lib/errors";
import { useI18n } from "../../lib/i18n";
import { profileKey } from "../../lib/profile";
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

const skinLabels = {
  green: ["Verde de marca", "Brand green"],
  sage: ["Salvia", "Sage"],
  moss: ["Musgo", "Moss"],
  clay: ["Arcilla", "Clay"],
  terracotta: ["Terracota", "Terracotta"],
  sand: ["Arena", "Sand"],
  ocean: ["Océano", "Ocean"],
  plum: ["Ciruela", "Plum"],
  charcoal: ["Carbón", "Charcoal"],
} as const;

const settings = {
  es: {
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
    security: "Cuenta y seguridad",
    password: "Cambiar contraseña",
    sessions: "Sesiones activas",
    data: "Exportar o eliminar datos",
    soon: "Próximamente",
    save: "Guardar cambios",
    saved: "Cambios guardados.",
  },
  en: {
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
export const profileEditKey = ["profile", "edit"] as const;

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
    <div className="profile-fields">
      <Field
        label={labels.searchZone}
        type="search"
        value={search}
        onChange={(event) => setSearch(event.target.value)}
      />
      <div className="ui-field">
        <label htmlFor={id}>{t.timeZone}</label>
        <select
          id={id}
          className="profile-zone"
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
        </select>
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
  const language = locale === "es" ? 0 : 1;
  const queryClient = useQueryClient();
  const retry = useRetryWait();
  const sending = useRef(false);
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus({ preventScroll: true }), []);
  const [draft, setDraft] = useState<ProfilePatch>({});
  const [nameInvalid, setNameInvalid] = useState(false);
  const [saved, setSaved] = useState(false);
  const current = { ...profile, ...draft };
  const save = useMutation({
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
        void queryClient.invalidateQueries({ queryKey: ["finance"] });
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
        return;
      }
      patch.displayName = name || null;
    }
    retry.clear();
    sending.current = true;
    save.mutate(patch);
  }

  return (
    <form className="profile-settings" onSubmit={submit}>
      <h1 ref={heading} tabIndex={-1}>
        {t.profileSettings}
      </h1>
      <Card className="profile-section">
        <fieldset
          disabled={save.isPending}
          className="profile-fields profile-editable"
          aria-label={t.profileSettings}
        >
          <Avatar
            size="lg"
            label={labels.avatar}
            displayName={current.displayName}
            email={profile.email}
            icon={current.avatarIcon}
            color={current.avatarColor}
          />
          <Field
            label={labels.displayName}
            autoComplete="nickname"
            value={current.displayName ?? ""}
            error={nameInvalid ? labels.nameError : undefined}
            onChange={(event) => {
              setNameInvalid(false);
              edit({ displayName: event.target.value });
            }}
          />
          <fieldset className="profile-options">
            <legend>{labels.icon}</legend>
            <div className="profile-choices">
              <label className="profile-choice">
                <input
                  type="radio"
                  name="avatar-icon"
                  aria-label={labels.initials}
                  checked={current.avatarIcon == null}
                  onChange={() => edit({ avatarIcon: null, avatarColor: null })}
                />
                <span>
                  <Icon name="profile" />
                  {labels.initials}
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
                    <Avatar size="sm" icon={icon} color={current.avatarColor} />
                  </span>
                </label>
              ))}
            </div>
          </fieldset>
          <fieldset
            className="profile-options"
            disabled={current.avatarIcon == null}
          >
            <legend>{labels.color}</legend>
            <div className="profile-choices">
              <label className="profile-choice">
                <input
                  type="radio"
                  name="avatar-color"
                  aria-label={labels.defaultColor}
                  checked={current.avatarColor == null}
                  onChange={() => edit({ avatarColor: null })}
                />
                <span>{labels.defaultColor}</span>
              </label>
              {skins.map((color) => (
                <label
                  className="profile-choice"
                  key={color}
                  title={skinLabels[color][language]}
                >
                  <input
                    type="radio"
                    name="avatar-color"
                    aria-label={skinLabels[color][language]}
                    checked={current.avatarColor === color}
                    onChange={() => edit({ avatarColor: color })}
                  />
                  <span>
                    <span
                      className="profile-swatch"
                      data-avatar-color={color}
                    />
                  </span>
                </label>
              ))}
            </div>
          </fieldset>
        </fieldset>
        <Field label={t.email} value={profile.email} readOnly />
        <p className="email-status" data-verified={profile.emailVerified}>
          <Icon name={profile.emailVerified ? "check" : "mail"} />
          {profile.emailVerified ? t.verifiedEmail : t.pendingEmail}
        </p>
        {!profile.emailVerified && <VerificationResend authenticated />}
      </Card>
      <Card className="profile-section">
        <h2>{labels.preferences}</h2>
        <fieldset
          className="profile-fields profile-editable"
          disabled={save.isPending}
          aria-label={labels.preferences}
        >
          <SegmentedControl
            label={t.language}
            value={current.preferredLocale}
            options={[
              { value: "es", label: "Español" },
              { value: "en", label: "English" },
            ]}
            onChange={(preferredLocale) => edit({ preferredLocale })}
          />
          <TimeZoneField
            value={current.timeZone}
            onChange={(timeZone) => edit({ timeZone })}
          />
          <SegmentedControl
            label={labels.week}
            value={current.weekStart ?? "MONDAY"}
            options={[
              { value: "MONDAY", label: labels.monday },
              { value: "SUNDAY", label: labels.sunday },
            ]}
            onChange={(weekStart) => edit({ weekStart })}
          />
          <label className="profile-checkbox">
            <input
              type="checkbox"
              checked={current.hideAmountsByDefault ?? false}
              onChange={(event) =>
                edit({ hideAmountsByDefault: event.target.checked })
              }
            />
            {labels.hide}
          </label>
        </fieldset>
      </Card>
      <div>
        <Button
          type="submit"
          busy={save.isPending}
          disabled={retry.blocked || Object.keys(draft).length === 0}
        >
          {labels.save}
        </Button>
        <Alert>
          {save.isError && !retry.wait
            ? t[errorMessage(save.error)]
            : undefined}
        </Alert>
        <RetryWait wait={retry.wait} />
        <Alert tone="success">{saved ? labels.saved : undefined}</Alert>
      </div>
      <Card className="profile-section">
        <h2>{labels.security}</h2>
        <ul className="ui-list">
          {[labels.password, labels.sessions, labels.data].map((item) => (
            <li className="profile-security-item" key={item}>
              <Button disabled variant="quiet">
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
