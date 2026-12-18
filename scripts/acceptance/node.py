#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Exercise locally built Keelstead Node.js examples without publishing them."""
import argparse
from http.client import HTTPConnection, HTTPResponse, HTTPException
import re
import socket
import subprocess
import time


def check(engine, image, version, arch, init):
    def run(*args, timeout=30):
        return subprocess.check_output([engine, *args], text=True, timeout=timeout).strip()

    cid = run("run", "--pull=never", "--platform", "linux/" + arch, "-d",
              "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
              "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=32m", "--memory", "256m",
              "--pids-limit", "128", "-p", "127.0.0.1::8080", *(["--init"] if init else []), image)
    try:
        binding = run("port", cid, "8080/tcp")
        if not re.fullmatch(r"127\.0\.0\.1:[0-9]+", binding):
            raise RuntimeError("unexpected web binding " + binding)
        addr = ("127.0.0.1", int(binding.split(":")[1]))

        def get(path):
            client = HTTPConnection(*addr, timeout=2)
            try:
                client.request("GET", path)
                response = client.getresponse()
                return response.status, response.read()
            finally:
                client.close()

        for _ in range(60):
            try:
                if get("/health") == (200, b"ok\n"):
                    break
            except (OSError, HTTPException):
                pass
            time.sleep(0.25)
        else:
            raise RuntimeError("example did not become healthy")
        status, page = get("/")
        if status != 200 or ("Node.js v" + version + ".").encode() not in page:
            raise RuntimeError("unexpected server-rendered page")
        # HTTP 100 confirms the server is handling this POST before SIGTERM.
        with socket.create_connection(addr, timeout=5) as sock:
            body = b"name=Ada"
            sock.sendall(b"POST / HTTP/1.1\r\nHost: app.test\r\nConnection: close\r\n"
                         b"Content-Type: application/x-www-form-urlencoded\r\n"
                         b"Expect: 100-continue\r\nContent-Length: %d\r\n\r\n" % len(body))
            with sock.makefile("rb") as stream:
                if stream.readline() != b"HTTP/1.1 100 Continue\r\n" or stream.readline() != b"\r\n":
                    raise RuntimeError("POST did not start")
            run("kill", "--signal=TERM", cid)
            sock.sendall(body)
            with HTTPResponse(sock) as response:
                response.begin()
                if response.status != 200 or b"Hello, Ada!" not in response.read():
                    raise RuntimeError("in-flight POST lost")
        if run("wait", cid, timeout=15) != "0":
            raise RuntimeError("unclean exit")
        print(f"{image} linux/{arch} init={init} passed health, rendering and SIGTERM")
    finally:
        run("rm", "-f", cid)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("image")
    parser.add_argument("version", help="exact Node.js version without the v")
    parser.add_argument("--engine", choices=["docker", "podman"], default="docker")
    parser.add_argument("--arch", choices=["amd64", "arm64"], required=True)
    args = parser.parse_args()
    for with_init in (False, True):
        check(args.engine, args.image, args.version, args.arch, with_init)
