import socket
import subprocess
import tempfile
import time
from contextlib import ExitStack, contextmanager


@contextmanager
def services(binary):
    with tempfile.TemporaryDirectory() as folder, ExitStack() as stack:

        def start(kind, *args):
            with socket.socket() as sock:
                sock.bind(("127.0.0.1", 0))
                addr = sock.getsockname()
            endpoint = "{}:{}".format(*addr)
            proc = subprocess.Popen(
                [binary, kind, "--listen", endpoint, *args], cwd=folder, stdout=subprocess.DEVNULL
            )

            def stop():
                proc.terminate()
                proc.wait(timeout=8)

            stack.callback(stop)
            for _ in range(100):
                if proc.poll() is not None:
                    break
                try:
                    socket.create_connection(addr, timeout=0.2).close()
                    return "http://" + endpoint
                except OSError:
                    time.sleep(0.05)
            raise RuntimeError(kind + " startup failed")

        yield (
            start("server", "--catalog", "./state"),
            start("store", "--storage", "file", "--path", "data"),
        )
