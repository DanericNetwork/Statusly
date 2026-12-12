# syntax=docker/dockerfile:1
# The production web image: the Next.js standalone server on port 3000.
# Build context: the repo root, for the pnpm workspace and its lockfile.
#
#   docker build -f apps/web/Dockerfile -t statusly-web .

FROM node:24-alpine AS build
ENV COREPACK_ENABLE_DOWNLOAD_PROMPT=0 \
    NEXT_TELEMETRY_DISABLED=1 \
    npm_config_store_dir=/pnpm/store
WORKDIR /repo
# pnpm at the version pinned in package.json.
COPY package.json ./
RUN corepack enable && corepack install
# Dependencies first, so a code change doesn't reinstall them.
COPY pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/web/package.json apps/web/
RUN --mount=type=cache,id=pnpm-store,target=/pnpm/store \
    pnpm install --frozen-lockfile --filter web...
COPY apps/web apps/web
RUN --mount=type=cache,id=next-cache,target=/repo/apps/web/.next/cache \
    pnpm --filter web build

FROM node:24-alpine
ENV NODE_ENV=production \
    NEXT_TELEMETRY_DISABLED=1 \
    HOSTNAME=0.0.0.0 \
    PORT=3000
WORKDIR /app
# Owned by root, so the app can't change its own code; it runs as node.
COPY --from=build /repo/apps/web/.next/standalone ./
COPY --from=build /repo/apps/web/.next/static ./apps/web/.next/static
COPY --from=build /repo/apps/web/public ./apps/web/public
# Next writes its runtime cache here: the one directory node may write to.
RUN mkdir apps/web/.next/cache && chown node:node apps/web/.next/cache
USER node
EXPOSE 3000
CMD ["node", "apps/web/server.js"]
# The manifest is served without the setup gate or the backend.
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD ["wget", "-q", "--spider", "http://127.0.0.1:3000/manifest.webmanifest"]
