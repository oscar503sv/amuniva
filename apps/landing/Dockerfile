FROM node:26.14.0-alpine@sha256:454d0b047f8c94058fee4e5c4c05c6ff84eb61989321c334cbb6f343f295a9eb AS build
WORKDIR /src
RUN npm install --global pnpm@12.26.0
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml .npmrc ./
COPY packages/design-tokens ./packages/design-tokens
COPY apps/landing/package.json ./apps/landing/
RUN pnpm --filter @amuniva/landing... install --frozen-lockfile
COPY packages/ui/src/icon.tsx ./packages/ui/src/
COPY apps/web/tsconfig.json ./apps/web/
COPY apps/web/src/landscape.tsx ./apps/web/src/
COPY apps/web/src/lib/legal.ts ./apps/web/src/lib/
COPY apps/web/src/legal/es.ts apps/web/src/legal/en.ts ./apps/web/src/legal/
COPY apps/landing ./apps/landing
RUN pnpm --filter @amuniva/landing build

FROM caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0
COPY --from=build /src/apps/landing/dist/ /srv/
COPY apps/landing/Caddyfile /etc/caddy/Caddyfile
USER 1000:1000
ENV HOME=/tmp
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=3s --start-period=5s --retries=3 CMD wget -qO /dev/null http://127.0.0.1:8080/ || exit 1
CMD ["caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"]
