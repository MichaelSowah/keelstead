# SPDX-License-Identifier: AGPL-3.0-only
ARG PHP_BASE
FROM docker.io/library/composer@sha256:4c28df625de3530e432f037b38e9009bf080ac2a35686fd8edf0984b15dd9cfd AS composer
FROM ${PHP_BASE} AS runtime
RUN setcap -r /usr/local/bin/frankenphp && install-php-extensions pdo_pgsql
ENV SERVER_NAME=:8080 XDG_DATA_HOME=/tmp/data XDG_CONFIG_HOME=/tmp/config HOME=/tmp FRANKENPHP_CONFIG="num_threads 2"
WORKDIR /app

FROM runtime AS tested
COPY --from=composer /usr/bin/composer /usr/local/bin/composer
COPY app/ ./
RUN test -s composer.lock && composer validate --no-check-publish --no-interaction \
 && composer install --no-interaction --prefer-dist --no-progress \
 && composer run-script test

# Install the production dependencies from a fresh checkout. The tested
# stage must finish, but files created by the test suite stay behind.
FROM runtime AS packaged
COPY --from=tested /usr/local/bin/composer /usr/local/bin/composer
COPY app/ ./
RUN composer install --no-dev --no-interaction --prefer-dist --no-progress --optimize-autoloader \
 && composer check-platform-reqs --no-dev

FROM runtime
# Two requests share the default 256 MiB container with FrankenPHP and tmpfs.
RUN echo "memory_limit=64M" > "$PHP_INI_DIR/conf.d/zz-keelstead.ini"
COPY --from=packaged /app/ /app/
USER 65532:65532
EXPOSE 8080
