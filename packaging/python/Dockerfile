# SPDX-License-Identifier: AGPL-3.0-only
# Keelstead's own Python image, for sites that deploy their files. It has no code
# of any site: Keelstead shows the files at /app, read-only, with the packages in
# /app/python_packages. Built by build.sh.
ARG BASE
FROM ${BASE}
# No package manager stays, because Keelstead installs the packages. The two
# libraries are for packages that were compiled in CI, such as psycopg2 and
# mysqlclient. The headers of Python stay for the same reason.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates libmariadb3 libpq5 \
 && rm -rf /var/lib/apt/lists/* /var/log/apt /var/log/dpkg.log /var/cache/ldconfig/aux-cache \
    /usr/local/bin/pip* /usr/local/bin/idle* /usr/local/lib/python3.*/site-packages/pip* \
    /usr/local/lib/python3.*/ensurepip /usr/local/lib/python3.*/idlelib
COPY packaging/python/sitecustomize.py /tmp/sitecustomize.py
RUN python3 -c "import shutil, site; shutil.move('/tmp/sitecustomize.py', site.getsitepackages()[0])" \
 && chmod 0644 /usr/local/lib/python3.*/site-packages/sitecustomize.py \
 && python3 -m compileall -q /usr/local/lib/python3.*/site-packages
# Logs appear at once, and Python does not try to write beside the code. A site
# can set its own value for these two. Programs of packages, such as gunicorn, are
# found by their name.
ENV PYTHONUNBUFFERED=1 PYTHONDONTWRITEBYTECODE=1 PYTHONNOUSERSITE=1 HOME=/tmp \
    PATH=/app/python_packages/bin:/usr/local/bin:/usr/local/sbin:/usr/sbin:/usr/bin:/sbin:/bin
WORKDIR /app
USER 65532:65532
ENTRYPOINT []
CMD ["python3"]
