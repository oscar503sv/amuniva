#!/usr/bin/env bash
# Run from the repository root with librsvg installed. Bump the version in
# filenames and email.go together when the artwork changes (immutable cache).
set -euo pipefail
out=apps/web/public/assets
mkdir -p "$out"
rsvg-convert -w 108 -h 108 apps/landing/public/favicon.svg > "$out/email-logo-v1.png"
# Landscape contains plain SVG with JSX attribute names and palette variables.
sed -n '/<svg/,/<\/svg>/p' apps/web/src/landscape.tsx |
  sed -e 's/className="landscape"/xmlns="http:\/\/www.w3.org\/2000\/svg"/' \
      -e 's/strokeLinecap/stroke-linecap/g;s/strokeWidth/stroke-width/g' \
      -e 's/var(--color-peach)/#E8B6A0/g;s/var(--color-ivory)/#F6F3EA/g' \
      -e 's/var(--color-green)/#275E4C/g;s/var(--color-sage)/#A7CCB1/g;s/var(--color-ink)/#233B32/g' |
  # Blend the left edge into the green header, as on the public sign-in page.
  sed '/<g fill="#E8B6A0">/i\
<defs><linearGradient id="fade"><stop stop-color="white" stop-opacity="0"/><stop offset=".22" stop-color="white"/></linearGradient><mask id="edge"><rect width="600" height="340" fill="url(#fade)"/></mask></defs><g mask="url(#edge)">
  s|</svg>|</g></svg>|' |
  rsvg-convert -w 510 -h 289 > "$out/email-landscape-v1.png"
test "$(wc -c < "$out/email-landscape-v1.png")" -le 40000
