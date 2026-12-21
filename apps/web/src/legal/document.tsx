import { SkipLink } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { Brand } from "../layout/brand";
import { BackLink } from "../layout/back-link";
import { SiteFooter } from "../layout/site-footer";
import { Landscape } from "../landscape";
import { useI18n } from "../lib/i18n";
import { legalVersion, legalContact } from "../lib/legal";
import { es } from "./es";
import { en } from "./en";
import "./document.css";

export function LegalDocument({ kind }: { kind: "terms" | "privacy" }) {
  const { t, locale } = useI18n();
  const copy = { es, en }[locale];
  const sections = copy[kind];
  const privacy = kind === "privacy";
  return (
    <div className="legal-page">
      <SkipLink label={t.skip} />
      <header>
        <Brand />
        <BackLink destination="login" />
      </header>
      <main id="main-content" tabIndex={-1}>
        <div className="legal-hero">
          <div>
            <h1>{privacy ? t.privacyPolicy : t.terms}</h1>
            <p>
              {copy.date} · <time dateTime={legalVersion}>{legalVersion}</time>
            </p>
          </div>
          <Landscape />
        </div>
        <div className="legal-body">
          <nav aria-labelledby="contents">
            <h2 id="contents" tabIndex={-1}>
              {copy.index}
            </h2>
            <ol>
              {sections.map(([id, title]) => (
                <li key={id}>
                  <a href={"#" + id}>{title}</a>
                </li>
              ))}
            </ol>
          </nav>
          <article>
            {sections.map(([id, title, ...paragraphs]) => (
              <section key={id} aria-labelledby={id}>
                <h2 id={id} tabIndex={-1}>
                  {title}
                </h2>
                {paragraphs.map((text) => (
                  <p key={text}>{text}</p>
                ))}
                {(id === "controller" ||
                  id === "contact" ||
                  id === "rights") && (
                  <a href={"mailto:" + legalContact}>{legalContact}</a>
                )}
                {id === "rights" && (
                  <p>
                    <a
                      href="https://www.jurisprudencia.gob.sv/DocumentosBoveda/R/2/2020-2029/2024/11/11685F.HTML"
                      rel="noreferrer"
                    >
                      {copy.source}
                    </a>
                  </p>
                )}
              </section>
            ))}
            <a href="#contents">{copy.top}</a>
          </article>
        </div>
      </main>
      <SiteFooter>
        {privacy ? (
          <Link to="/terms">{t.terms}</Link>
        ) : (
          <Link to="/privacy">{t.privacyPolicy}</Link>
        )}
      </SiteFooter>
    </div>
  );
}
