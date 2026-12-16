# SPDX-License-Identifier: AGPL-3.0-only
FROM scratch
COPY service /service
COPY ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
USER 65532:65532
ENTRYPOINT ["/service"]
