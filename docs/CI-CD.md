# CI/CD for deployments to Keelstead

[CLI](CLI.md) · [Runtime management](RUNTIME-MANAGEMENT.md) · [Deployment](DEPLOYMENT.md) · [v0.1 checklist](milestones/v0.1.md)

**v0.1 design.** A repository workflow starts the build. The registry holds the finished image. A separate deployment job requests activation over SSH. Keelstead has no source checkout, build runner, Git webhook or CI polling service in this milestone.

The [v0.1.4 CLI](CLI.md#routing-and-rollback) supports operator-driven preview, private preparation, HTTPS activation and rollback for all five application types. The restricted CI handoff below remains planned.

```text
Build job   → test → build → publish → record registry digest
                                              ↓
Deploy job  → submit approved site and digest over SSH
                                              ↓
Host CLI    → pull by digest → readiness → Caddy switch → result
```

## Responsibilities

| Stage | Owner | Output |
|---|---|---|
| Prepare once | Operator | A site, permitted registry repository, target architecture, private HTTP port, readiness path and environment settings |
| Test and build | Repository CI | One image for the target Linux platform plus source revision, build metadata and test results |
| Publish | Registry publish job | A pullable reference of the form `registry.example.com/team/api@sha256:<64 hex digits>` |
| Request deployment | Authorized CI deploy job | Site and immutable reference sent to the server. No source code or production application secrets travel in the request. |
| Activate | Keelstead on the target host | Verified digest, deployment revision, job result and active route |

## Templates planned for v0.1.5

Use the application's own Go module and image repository in these templates. The [Keelstead module and registry namespace](CONVENTIONS.md#source-and-images) identify the platform and its published components. The example `registry.example.com/team/api` stands for a repository controlled by the application publisher.

**PHP and FrankenPHP.** Select PHP 8.4 or 8.5 in the build template. Install locked dependencies, verify required extensions and run application tests against the selected build. Include `pdo_pgsql` where required. Record PHP version, extensions, parent image digest and platform. Provide a real readiness handler and document its path and port. Generate environment-specific caches only after deployment settings are available.

**Go.** Set the module directory and main package in CI. Resolve the compiler from `go.mod` and the supported toolchain policy. Test the module, compile for the target OS and architecture, and package the binary with its runtime dependencies. Record the compiler, source revision and target platform. Exercise the configured readiness path in the built image.

**Generic Docker Image.** A publisher can supply a compatible HTTP service directly. Require an approved repository and digest. Do not infer language or compiler metadata from a tag.

The [implementation plan](milestones/v0.1.md) schedules both templates for the last internal checkpoint of v0.1. The examples describe their proposed behavior.

## Handoff from CI to the host

For a Go service named `api.example.com`, the operator first creates the site on the host.

```bash
keelstead site create api.example.com --type=go --port=8080 --health=/health
```

The publish job passes its exact platform digest to the deployment job. Once authenticated over the approved SSH channel, the requested server operation is equivalent to the following command. Here `API_IMAGE` represents the complete reference supplied in the request. The host does not depend on forwarding runner environment variables.

```bash
keelstead site deploy api.example.com --image="$API_IMAGE"
```

The server accepts only the authorized site, approved repository and digest. It checks the target platform and type-specific requirements, records the candidate and runs the [shared container deployment](DEPLOYMENT.md). A digest identifies content. Authorization to publish and deploy that content is a separate check.

The SSH identity is limited to deployment for the intended site and environment. It cannot request an interactive shell, run application commands, edit settings, delete sites or access Docker directly. Verify the host identity and separate registry publishing, deployment and host pull permissions. Keep privileged deployment access out of untrusted build jobs. See [GitHub Actions guidance on least privilege](https://docs.github.com/en/actions/reference/security/secure-use) and the [Keelstead security model](SECURITY.md).

## Failure and retry rules

| Failure | Expected result |
|---|---|
| Build or tests fail | Do not request deployment. The live site keeps its current revision. |
| Registry publish fails or returns no digest | Stop the workflow. Never fall back to a floating tag. |
| Wrong target, incompatible image or missing extension | Reject the request before changing the route. |
| Candidate fails readiness | Return failure to CI and keep the previous release serving. On a first deployment, leave the route inactive. |
| SSH disconnects before a result | Treat the outcome as unknown. Inspect the recorded job and active digest before retrying. Never replay a migration. |
| A newer deployment is already active | Reconcile the intended revision before another deployment. Serialize jobs per environment and cancel obsolete queued work. |

A completed deploy returns success only after the route and active revision agree. Keep an audit record of the site, digest, revision, actor, job and result. Use the digest for rollback and for v0.2 staging promotion. See [Docker image pulls by digest](https://docs.docker.com/reference/cli/docker/image/pull/).

## Other application types

For Static Website, place the completed build directory on the target host and prepare a candidate with `--dir=./dist --private`. For Reverse Proxy, authorize the origin on the server and prepare the candidate with `--upstream="$ORIGIN" --private`. Review the candidate and activate it separately. See [static and proxy commands](CLI.md#static-and-proxy-candidates).
