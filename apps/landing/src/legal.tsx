import { en } from "../../web/src/legal/en.ts";
import { es } from "../../web/src/legal/es.ts";
import { legalContact, legalVersion } from "../../web/src/lib/legal.ts";
import { copy, type Language } from "./copy.ts";

export function Legal({
  lang,
  kind,
}: {
  lang: Language;
  kind: "privacy" | "terms";
}) {
  const text = { es, en }[lang];
  const sections = text[kind];
  return (
    <div className="legal">
      <h1>{kind === "terms" ? copy[lang].terms : copy[lang].policy}</h1>
      <p>
        {text.date} · <time dateTime={legalVersion}>{legalVersion}</time>
      </p>
      <div className="document">
        <nav aria-labelledby="contents">
          <h2 id="contents">{text.index}</h2>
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
              <h2 id={id}>{title}</h2>
              {paragraphs.map((p) => (
                <p key={p}>{p}</p>
              ))}
              {["controller", "contact", "rights"].includes(id) && (
                <a href={"mailto:" + legalContact}>{legalContact}</a>
              )}
              {id === "rights" && (
                <p>
                  <a
                    href="https://www.jurisprudencia.gob.sv/DocumentosBoveda/R/2/2020-2029/2024/11/11685F.HTML"
                    rel="noreferrer"
                  >
                    {text.source}
                  </a>
                </p>
              )}
            </section>
          ))}
          <a href="#contents">{text.top}</a>
        </article>
      </div>
    </div>
  );
}
