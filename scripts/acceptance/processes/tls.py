# SPDX-License-Identifier: AGPL-3.0-only
"""Compare new, partially opened and established TLS connections across reloads."""
import collections
import datetime
import http.client
import os
import socket
import ssl
import statistics
import subprocess
import threading
import time
from pathlib import Path

assert Path('/run/.containerenv').exists() and os.listdir('/sys/class/net') == ['lo']
tls = ssl.create_default_context(cafile='/etc/caddy/cert')
config = Path('/etc/caddy/Caddyfile')
stable = """{
    auto_https off
}
https://stable.test:8443 {
    tls /etc/caddy/cert /etc/caddy/key
    respond "stable"
}
"""
other = stable.replace('stable.test', 'other.test').split('}\n', 1)[1]
address = ('127.0.0.1', 8443)


def service(action):
    subprocess.run(['systemctl', action, 'caddy'], check=True)


def connect():
    return tls.wrap_socket(socket.create_connection(address, 2),
                           server_hostname='stable.test')


def read(sock):
    sock.sendall(b'GET / HTTP/1.1\r\nHost: stable.test:8443\r\n\r\n')
    response = http.client.HTTPResponse(sock)
    response.begin()
    assert response.status == 200 and response.read() == b'stable'


def run(case, change):
    done = threading.Event()
    counts = collections.Counter()
    times, latencies = [], []
    offsets = (-30, -15, -5, 0, 5, 10, 15, 20, 25, 30, 40, 50, 70, 100)
    def fresh(label):
        phase = 'tcp'
        try:
            with socket.create_connection(address, 2) as raw:
                phase = 'tls'
                with tls.wrap_socket(raw, server_hostname='stable.test') as sock:
                    phase = 'http'
                    read(sock)
                    phase = 'keepalive'
                    read(sock)
            counts[label+'-ok'] += 1
        except (OSError, EOFError, http.client.HTTPException) as err:
            counts[label+'-'+phase+'-'+type(err).__name__] += 1
            print('failure', case, label, phase, type(err).__name__, time.time_ns(), flush=True)

    def timed(offset, base):
        time.sleep(max(0, base+offset/1000-time.monotonic()))
        fresh('offset')

    def sample():
        while not done.is_set():
            times.append(time.monotonic())
            fresh('fresh')
            latencies.append(time.monotonic() - times[-1])
            done.wait(.005)

    t = threading.Thread(target=sample)
    # Split a real ClientHello across the reload, leaving Caddy waiting
    # on the end of the first TLS record. No application data is sent.
    with socket.create_connection(address, 2) as partial, connect() as live:
        incoming, outgoing = ssl.MemoryBIO(), ssl.MemoryBIO()
        client = tls.wrap_bio(incoming, outgoing, server_hostname='stable.test')
        try:
            client.do_handshake()
        except ssl.SSLWantReadError:
            hello = outgoing.read()
        partial.sendall(hello[:-1])
        read(live)
        t.start()
        try:
            base = time.monotonic()+.12
            group = [threading.Thread(target=timed,args=(off,base)) for off in offsets]
            for th in group:
                th.start()
            time.sleep(max(0,base-time.monotonic()))
            start = time.time()
            change()
            end = time.time()
            for kind, sock in [('inflight', partial), ('reuse', live)]:
                try:
                    if kind == 'inflight':
                        sock.sendall(hello[-1:])
                        while True:
                            try:
                                client.do_handshake()
                                sock.sendall(outgoing.read())
                                break
                            except ssl.SSLWantReadError:
                                sock.sendall(outgoing.read())
                                data = sock.recv(16384)
                                if not data:
                                    raise EOFError()
                                incoming.write(data)
                    else:
                        read(sock)
                    counts[kind+'-ok'] += 1
                except (OSError, EOFError, http.client.HTTPException) as err:
                    counts[kind+'-'+type(err).__name__] += 1
            for th in group:
                th.join()
            time.sleep(.05)
        finally:
            done.set()
            t.join()
    assert sum(n for k,n in counts.items() if k.startswith('offset-')) == len(offsets)
    print(case, datetime.datetime.fromtimestamp(start,datetime.timezone.utc).isoformat(), round(end-start, 4), dict(counts),
          'median_ms', round(statistics.median(latencies)*1000, 2),
          'gap_ms', round(max(b-a for a,b in zip(times, times[1:]))*1000, 2), flush=True)


config.write_text(stable)
service('start')
time.sleep(1)
for i in range(5):
    run('control', lambda: time.sleep(.05))
    for name, text in [('add', stable+other), ('remove', stable)]:
        config.write_text(text)
        run(name, lambda: service('reload'))
    run('unchanged', lambda: service('reload'))
    run('forced recovery reload', lambda: subprocess.run(
        ['caddy', 'reload', '--force', '--config', str(config)], check=True))
