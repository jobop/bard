"""Serve local CLI requests and maintain one outbound tunnel."""
import asyncio
import os
from pathlib import Path
import ssl
import sys

from .sources import Library
from .wire import LIMIT, Error, Peer, receive, send


class Daemon:
    def __init__(self, config):
        self.config = config
        self.lib = Library(config)
        self.peer = None
        self.host = config.get("host", "127.0.0.1")
        self.ctx = None
        if "ca" in config:
            self.ctx = ssl.create_default_context(cafile=config["ca"])
        elif self.host not in ("127.0.0.1", "::1"):
            raise Error("configure ca for TLS outside loopback")

    async def provide(self, request):
        if request["op"] != "provide":
            raise Error("unsupported request")
        return self.lib.read(request["reader"], request)

    async def heartbeat(self, peer):
        try:
            while True:
                await asyncio.sleep(10)
                await peer.call({"op": "ping"})
        except (Error, OSError):
            peer.writer.close()

    async def connect(self):
        delay = 1
        while True:
            writer = beat = None
            try:
                reader, writer = await asyncio.wait_for(asyncio.open_connection(
                    self.host, self.config.get("port", 7400), ssl=self.ctx, limit=LIMIT), 8)
                await send(writer, dict(node=self.lib.node, token=self.config["token"],
                                        sessions=self.lib.catalog))
                if not (await asyncio.wait_for(receive(reader), 5)).get("ready"):
                    raise Error("registration rejected")
                self.peer = Peer(reader, writer, self.provide)
                beat = asyncio.create_task(self.heartbeat(self.peer))
                print("registered", self.lib.node, file=sys.stderr)
                delay = 1
                await self.peer.run()
            except (OSError, EOFError, ValueError, Error, KeyError, TypeError) as exc:
                print("tunnel unavailable:", type(exc).__name__, file=sys.stderr)
            finally:
                self.peer = None
                if beat:
                    beat.cancel()
                if writer:
                    writer.close()
            await asyncio.sleep(delay)
            delay = min(delay * 2, 15)

    async def dispatch(self, request):
        op = request["op"]
        if op == "local":
            return dict(online=self.peer is not None, sessions=self.lib.catalog)
        if op == "read" and request["session"] in self.lib.catalog:
            return self.lib.read(self.lib.node, request)
        if op not in ("read", "topology"):
            raise Error("unsupported request")
        if not self.peer:
            raise Error("offline")
        return await self.peer.call(request)

    async def local(self, reader, writer):
        try:
            try:
                request = await asyncio.wait_for(receive(reader), 5)
                await send(writer, {"result": await self.dispatch(request)})
            except Error as exc:
                await send(writer, {"error": str(exc)})
            except (KeyError, ValueError, TypeError):
                await send(writer, {"error": "invalid request"})
        except (OSError, EOFError, Error):
            pass
        finally:
            writer.close()

    async def run(self, path):
        directory = Path(path).absolute().parent
        directory.mkdir(mode=0o700, parents=True, exist_ok=True)
        if directory.stat().st_uid != os.getuid() or directory.stat().st_mode & 0o077:
            raise Error("socket directory must be private (0700)")
        if Path(path).exists():
            raise Error("socket exists, check for a running daemon or stale file")
        server = await asyncio.start_unix_server(self.local, path=path, limit=LIMIT)
        try:
            async with server:
                await self.connect()
        finally:
            Path(path).unlink(missing_ok=True)
