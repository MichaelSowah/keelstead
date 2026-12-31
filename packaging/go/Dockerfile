# SPDX-License-Identifier: AGPL-3.0-only
# Keelstead's own image for finished programs, such as those of Go. It has no
# code of any site and no Go: Keelstead shows the files at /app, read-only. Built
# by build.sh.
ARG BASE
FROM ${BASE}
ARG DEBIAN
# The certificates are for connections to other services, the time zones for
# programs that ask the system. Programs that use C find its library here.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates tzdata \
 && rm -rf /var/lib/apt/lists/* /var/log/apt /var/log/dpkg.log /var/cache/ldconfig/aux-cache
ENV HOME=/tmp DEBIAN_VERSION=${DEBIAN}
WORKDIR /app
USER 65532:65532
ENTRYPOINT []
CMD ["/app/app"]
