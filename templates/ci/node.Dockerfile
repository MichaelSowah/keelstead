# SPDX-License-Identifier: AGPL-3.0-only
ARG NODE_BASE
FROM ${NODE_BASE} AS deps
ARG NODE_VERSION
ARG NPM_VERSION
WORKDIR /home/node/app
RUN test "$(/usr/local/bin/node --version)" = "v$NODE_VERSION" \
 && test "$(npm --version)" = "$NPM_VERSION" \
 && chown node:node .
USER node
COPY --chown=node:node app/package.json app/package-lock.json ./

FROM deps AS production
RUN npm ci --omit=dev --ignore-scripts --no-audit --no-fund && mkdir -p node_modules

FROM deps AS tested
RUN npm ci --ignore-scripts --no-audit --no-fund
COPY --chown=node:node app/ ./
RUN npm --ignore-scripts test && npm --ignore-scripts run build && test -s dist/server.mjs

FROM ${NODE_BASE}
WORKDIR /app
ENV NODE_ENV=production HOME=/tmp
COPY --from=production /home/node/app/node_modules/ ./node_modules/
COPY --from=tested /home/node/app/dist/ ./dist/
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/node", "/app/dist/server.mjs"]
