"""Loopback-only, prefix-stripping gateway for the SDK interoperability test."""
from http.client import HTTPConnection
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import ssl
import subprocess
from threading import Thread
from unittest.mock import patch
from urllib.parse import urlsplit, parse_qs


def gateway(stack, scheme, registry, store, second):
    routes = {"/bard/Registry": registry, "/bard/Store": store, "/worker/api": store, "/bard/other": second}
    seen = []
    hop = {"host", "connection", "transfer-encoding", "content-length"}

    class Proxy(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def forward(self):
            seen.append(self.path)
            prefix = next((k for k in routes if self.path.startswith(k + "/")), None)
            if not prefix:
                self.send_error(404)
                return
            headers = {k: v for k, v in self.headers.items() if k.lower() not in hop}
            body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
            target = HTTPConnection(routes[prefix], timeout=10)
            try:
                target.request(self.command, self.path[len(prefix):], body, headers)
                reply = target.getresponse()
                data = reply.read()
                self.send_response(reply.status)
                for key, value in reply.getheaders():
                    if key.lower() not in hop:
                        self.send_header(key, value)
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)
            finally:
                target.close()

        do_GET = do_POST = do_PUT = forward

    httpd = ThreadingHTTPServer(("127.0.0.1", 0), Proxy)
    stack.callback(httpd.server_close)
    if scheme == "https":
        # Disposable test trust root only. Verify the IP SAN in all three clients.
        pem = str(Path("gateway.pem").resolve())
        subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
                        "-keyout", "gateway.key", "-out", pem, "-days", "1",
                        "-subj", "/CN=localhost", "-addext", "subjectAltName=IP:127.0.0.1"],
                       check=True, stderr=subprocess.PIPE)
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(pem, "gateway.key")
        httpd.socket = context.wrap_socket(httpd.socket, server_side=True)
        stack.enter_context(patch.dict(os.environ, SSL_CERT_FILE=pem, NODE_EXTRA_CA_CERTS=pem))
    Thread(target=httpd.serve_forever, daemon=True).start()
    stack.callback(httpd.shutdown)
    base = f"{scheme}://127.0.0.1:{httpd.server_port}"

    def check():
        requests = [(urlsplit(p).path, parse_qs(urlsplit(p).query)) for p in seen]
        assert all(p.startswith(tuple(k + "/" for k in routes)) for p, _ in requests)
        for route, key in [("/bard/Registry/register", "stream"),
                           ("/bard/Registry/topology/related", "since"),
                           ("/bard/Store/v2/sessions/host/root", "version"),
                           ("/worker/api/v2/sessions/team/job", "version"),
                           ("/bard/Store/v2/sessions/legacy/native", "version")]:
            assert any(p == route and q.get(key) for p, q in requests), (route, key, requests)
        assert any(p == "/bard/Registry/archive-check" for p, _ in requests)
        print(scheme, "gateway: registry, Store prefix isolation, stream, since, version and finalize passed")

    return base, check
