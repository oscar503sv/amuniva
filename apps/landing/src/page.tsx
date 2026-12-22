import { renderToStaticMarkup } from "react-dom/server";
import { Icon } from "../../../packages/ui/src/icon.tsx";
import { Landscape } from "../../web/src/landscape.tsx";
import { legalContact } from "../../web/src/lib/legal.ts";
import { copy, type Language } from "./copy.ts";
import { Legal } from "./legal.tsx";

export const origin = "https://amuniva.com";
export const pages = ["", "terms", "privacy", "404"] as const;
type Page = (typeof pages)[number];

export function path(lang: Language, page: Page) {
  return (lang === "en" ? "/en/" : "/") + page;
}

// Replace this one link once the production app is available.
function PrimaryLink({ lang }: { lang: Language }) {
  const t = copy[lang];
  const query = `subject=${encodeURIComponent(t.subject)}&body=${encodeURIComponent(t.message)}`;
  return (
    <>
      <a className="action" href={`mailto:${legalContact}?${query}`}>
        <Icon name="mail" />
        {t.action}
      </a>
      <p className="fallback">
        {t.fallback} <span>{legalContact}</span>
      </p>
    </>
  );
}

function Home({ lang }: { lang: Language }) {
  const t = copy[lang];
  const icons = ["wallet", "calendar", "household"] as const;
  return (
    <>
      <section className="hero">
        <div className="intro">
          <p className="beta">{t.beta}</p>
          <h1>
            {t.headline[0]} <span>{t.headline[1]}</span>
          </h1>
          <p>{t.intro}</p>
          <PrimaryLink lang={lang} />
        </div>
        <svg width="0" height="0" aria-hidden="true" className="mask">
          <defs>
            <clipPath id="hillside" clipPathUnits="objectBoundingBox">
              <path d="M0 1C.095 .88 .015 .42 .135 .31L.14 0H1V1Z" />
            </clipPath>
          </defs>
        </svg>
        <Landscape />
      </section>
      <div id="features">
        {t.details.map(([title, body], i) => (
          <section key={title}>
            <span className="symbol">
              <Icon name={icons[i]!} />
            </span>
            <h2>{title}</h2>
            <p>{body}</p>
          </section>
        ))}
      </div>
      <div className="privacy">
        <Icon name="lock" />
        <p>
          <strong>{t.privacy}</strong> {t.manual}
        </p>
      </div>
      <section id="plans">
        <div className="overview">
          <h2>{t.plans}</h2>
          <p>{t.note}</p>
          <p>{t.included}</p>
          <small>{t.currency}</small>
        </div>
        <div className="comparison">
          {(["free", "plus"] as const).map((plan) => (
            <section key={plan} className={plan}>
              <h3>
                {plan === "plus" ? (
                  <>
                    Plus <span>{t.soon}</span>
                  </>
                ) : (
                  "Free"
                )}
              </h3>
              <p className="price">
                {plan === "plus" ? (
                  <>
                    <b>$6.99</b>
                    {t.monthly} <span>{t.annual}</span>
                  </>
                ) : (
                  <b>$0</b>
                )}
              </p>
              <ul>
                {t[plan].map((item) => (
                  <li key={item}>
                    <Icon name="check" />
                    {item}
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </div>
      </section>
    </>
  );
}

export function render(lang: Language, page: Page, stylesheet: string) {
  const t = copy[lang];
  const other = lang === "es" ? "en" : "es";
  const home = path(lang, "");
  const title =
    { "": t.title, privacy: t.policy, terms: t.terms, "404": t.missing }[page] +
    " · Amuniva";
  const url = origin + path(lang, page);
  const description = page ? title : t.intro;
  return (
    "<!doctype html>" +
    renderToStaticMarkup(
      <html lang={lang}>
        <head>
          <meta charSet="utf-8" />
          <meta name="viewport" content="width=device-width, initial-scale=1" />
          <title>{title}</title>
          <meta name="description" content={description} />
          {page === "404" ? (
            <meta name="robots" content="noindex" />
          ) : (
            <>
              <link rel="canonical" href={url} />
              <link
                rel="alternate"
                hrefLang="es"
                href={origin + path("es", page)}
              />
              <link
                rel="alternate"
                hrefLang="en"
                href={origin + path("en", page)}
              />
              <link
                rel="alternate"
                hrefLang="x-default"
                href={origin + path("es", page)}
              />
              <meta property="og:type" content="website" />
              <meta property="og:title" content={title} />
              <meta property="og:description" content={description} />
              <meta property="og:url" content={url} />
              <meta property="og:image" content={origin + "/amuniva.png"} />
            </>
          )}
          <link
            rel="icon"
            href="/favicon.svg"
            type="image/svg+xml"
            sizes="any"
          />
          <link
            rel="apple-touch-icon"
            href="/apple-touch-icon.png"
            sizes="180x180"
          />
          <link rel="stylesheet" href={stylesheet} />
        </head>
        <body>
          <a className="skip" href="#main">
            {t.skip}
          </a>
          <header>
            <a className="brand" href={home}>
              Amuniva
            </a>
            <a
              className="language"
              lang={other}
              hrefLang={other}
              href={path(other, page === "404" ? "" : page)}
            >
              <Icon name="globe" />
              {t.language}
            </a>
            <nav aria-label={t.nav}>
              {page ? (
                <a href={home}>{t.home}</a>
              ) : (
                <>
                  <a href="#features">{t.features}</a>
                  <a href="#plans">{t.plans}</a>
                  <a href="#support">{t.contact}</a>
                </>
              )}
            </nav>
          </header>
          <main id="main" tabIndex={-1}>
            {page === "" ? (
              <Home lang={lang} />
            ) : page === "404" ? (
              <div className="missing">
                <p>404</p>
                <h1>{t.missing}</h1>
                <a href={home}>{t.home}</a>
              </div>
            ) : (
              <Legal lang={lang} kind={page} />
            )}
          </main>
          <footer id="support">
            <a href={"mailto:" + legalContact}>
              <Icon name="mail" />
              {legalContact}
            </a>
            <a
              href={path(lang, "terms")}
              aria-current={page === "terms" ? "page" : undefined}
            >
              {t.terms}
            </a>
            <a
              href={path(lang, "privacy")}
              aria-current={page === "privacy" ? "page" : undefined}
            >
              {t.policy}
            </a>
          </footer>
        </body>
      </html>,
    )
  );
}
