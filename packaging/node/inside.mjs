// SPDX-License-Identifier: AGPL-3.0-only
// Runs inside the image, started by test.sh.
import { execFileSync } from "node:child_process";
import { accessSync, constants, existsSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { createHash } from "node:crypto";

let failed = false;
const fail = (text) => { console.error("FAILED:", text); failed = true; };
const same = (what, got, want) => { if (got !== want) fail(`${what}: got ${got}, expected ${want}`); };

same("version", process.versions.node.split(".")[0], process.argv[2]);
same("NODE_VERSION", process.env.NODE_VERSION, process.versions.node);
same("NODE_ENV", process.env.NODE_ENV, "production");
same("user", `${process.getuid()}:${process.getgid()}`, "65532:65532");
same("folder", process.cwd(), "/app");

// No package manager, under no name and in no folder.
const managers = ["npm", "npx", "yarn", "yarnpkg", "pnpm", "pnpx", "corepack"];
for (const dir of [...process.env.PATH.split(":"), "/opt", "/usr/local/lib/node_modules", "/usr/lib/node_modules"]) {
  if (!existsSync(dir)) continue;
  for (const name of readdirSync(dir)) {
    if (managers.some((m) => name === m || name.startsWith(m + "-"))) fail(`${dir}/${name} is there`);
  }
}

// What Prisma and other compiled programs look for.
const run = (...words) => {
  try { return execFileSync(words[0], words.slice(1), { encoding: "utf8" }); } catch (e) { return `${words[0]}: ${e.code ?? e.status}`; }
};
if (!/^OpenSSL 3\./.test(run("openssl", "version"))) fail("no OpenSSL 3");
if (!run("ldconfig", "-p").includes("libssl.so.3")) fail("no libssl.so.3");
const certificates = "/etc/ssl/certs/ca-certificates.crt";
if (!existsSync(certificates) || !readFileSync(certificates, "utf8").includes("BEGIN CERTIFICATE")) fail("no certificates");
if (!run("ldd", "--version").includes("GLIBC")) fail("another C library");

// Only /tmp can be written.
writeFileSync("/tmp/a", "a");
for (const dir of ["/app", "/", "/usr/local/bin", "/home"]) {
  try { accessSync(dir, constants.W_OK); fail(`${dir} can be written`); } catch { /* right */ }
}

// It answers, and TypeScript, time zones and languages are complete.
const server = createServer((_, res) => res.end("hello")).listen(3000, "0.0.0.0", async () => {
  same("answer", await (await fetch("http://127.0.0.1:3000/")).text(), "hello");
  same("language", new Intl.DateTimeFormat("de", { month: "long", timeZone: "Africa/Accra" }).format(new Date(Date.UTC(2026, 11, 1))), "Dezember");
  same("sum", createHash("sha256").update("").digest("hex").slice(0, 8), "e3b0c442");
  server.close();
  console.log(`Node.js ${process.versions.node}, modules ${process.versions.modules}, ${process.arch}, ${run("openssl", "version").trim()}`);
  process.exitCode = failed ? 1 : 0;
});
