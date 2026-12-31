# SPDX-License-Identifier: AGPL-3.0-only
# Keelstead's own Node.js image, for sites that deploy a finished build. It has
# no code of any site: Keelstead shows the files at /app, read-only. Built by
# build.sh.
ARG BASE
FROM ${BASE}
# Nothing is installed or built on the server, so no package manager stays. A
# site could start one only by accident. OpenSSL is there for Prisma, which asks
# it for its version, and the certificates for programs that bring no own ones.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates openssl \
 && rm -rf /var/lib/apt/lists/* /var/log/apt /var/log/dpkg.log /var/cache/ldconfig/aux-cache \
    /usr/local/lib/node_modules /opt/yarn-* /usr/local/include/node \
    /usr/local/bin/npm /usr/local/bin/npx /usr/local/bin/yarn /usr/local/bin/yarnpkg /usr/local/bin/corepack \
    /usr/local/bin/docker-entrypoint.sh
# A site can set its own NODE_ENV. npm is gone, but some programs still look for
# a home folder that they can write in.
ENV NODE_ENV=production HOME=/tmp
WORKDIR /app
USER 65532:65532
ENTRYPOINT []
CMD ["node"]
