# Contributing to Keelstead

[Roadmap](ROADMAP.md) · [Security](SECURITY.md)

Keelstead is in planning. The distribution license and public contribution process are provisional. No external contribution agreement has been adopted.

## Proposing a change

1. Identify the operator problem and the earliest relevant milestone. Cross-reference an existing decision when the change affects scope.
2. Describe what happens during interruption, retry and recovery. State which data can change and who can authorize the operation.
3. Add a reproducible acceptance test using fixtures on disposable infrastructure. Record the platform, release digests, expected behavior and actual result.
4. Update the relevant guide. Keep release scope and estimates in the [roadmap](ROADMAP.md), command semantics in the [CLI reference](CLI.md) and build responsibilities in the [CI/CD guide](CI-CD.md). Preserve original research in the archive.

## Review expectations

- Keep host privileges separate from application code and browser input. Do not include credentials, unredacted customer data or private diagnostic logs in contributions.
- For deployment changes, cover the shared engine once and include preset-specific checks for PHP, Go and Docker Image. Demonstrate a successful deployment, an unhealthy candidate and an interrupted operation. Check neighboring sites, live data and scheduler ownership where applicable.
- For CLI changes, test invalid type options, masked output, command failures and retained resources after deletion. For CI changes, demonstrate a failed build makes no deployment request and a rejected digest leaves the route intact.
- For Go, report the compiler, target platform, main package and readiness result. For PHP, include versions and extensions. For generic images, record the digest and service contract. For static releases, test an asset, a missing path and any fallback. For proxies, test a failed target and route rollback.
- For database changes, document compatibility with the previous release. List impacted sites for each runtime update.
- Separate measurements from targets. Include enough setup information for another operator to repeat the result.

## Before accepting outside contributions

Choose a distribution license, document third-party licensing obligations and decide whether any additional contributor terms are necessary. [AGPL-3.0](https://opensource.org/license/agpl-3.0) is a candidate discussed during planning. It has not been adopted. A free initial release does not settle this decision.

Publish support expectations and a monitored private security contact before public beta. Community support is the proposed starting model. Do not promise response times until support capacity is known.
