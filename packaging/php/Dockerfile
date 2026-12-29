# SPDX-License-Identifier: AGPL-3.0-only
# Keelstead's own PHP image, for sites that deploy files. It has no code of any
# site: Keelstead shows the files at /app, read-only. Built by build.sh.
ARG BASE
FROM ${BASE}
ARG EXTENSIONS
# The program needs no right to open port 80, and with that right it would not
# start in a container without privileges.
RUN setcap -r /usr/local/bin/frankenphp \
 && install-php-extensions ${EXTENSIONS} \
 && cp "$PHP_INI_DIR/php.ini-production" "$PHP_INI_DIR/php.ini"
COPY packaging/php/keelstead.ini /usr/local/etc/php/conf.d/zz-keelstead.ini
# The engine accepts this exact text only (internal/engine/folder.go).
COPY internal/engine/keelstead-php.txt /etc/frankenphp/Caddyfile
# With PHPRC, a php.ini in the project's folder does not replace the image's.
ENV PHPRC=/usr/local/etc/php SERVER_NAME=:8080 XDG_DATA_HOME=/tmp/data XDG_CONFIG_HOME=/tmp/config HOME=/tmp FRANKENPHP_CONFIG="num_threads 2"
WORKDIR /app
USER 65532:65532
EXPOSE 8080
