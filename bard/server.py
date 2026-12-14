"""Accept authenticated outbound daemon tunnels."""
import asyncio
import ssl

from .protocol import catalog, name
from .registry import Registry
from .wire import LIMIT, Error, Peer, receive, send


async def accept(registry, reader, writer):
    node = peer = None
    try:
        hello = await asyncio.wait_for(receive(reader), 5)
        node = name(hello["node"])
        registry.authenticate(node, hello["token"])
        entries = catalog(node, hello["sessions"])
        peer = Peer(reader, writer, lambda request: registry.handle(node, request))
        if node in registry.online:
            registry.online[node][0].writer.close()
        registry.online[node] = (peer, entries)
        await send(writer, {"ready": True})
        await peer.run()
    except (OSError, EOFError, Error, ValueError, KeyError, TypeError):
        pass
    finally:
        if peer and registry.online.get(node, (None,))[0] is peer:
            del registry.online[node]
        writer.close()


async def serve(config):
    registry = Registry(config)
    host = config.get("host", "127.0.0.1")
    ctx = None
    if "cert" in config:
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        ctx.load_cert_chain(config["cert"], config["key"])
    elif host not in ("127.0.0.1", "::1"):
        raise Error("TLS required outside loopback")
    server = await asyncio.start_server(
        lambda r, w: accept(registry, r, w), host, config.get("port", 7400),
        ssl=ctx, limit=LIMIT)
    try:
        await asyncio.Future()
    finally:
        server.close()
        for peer, _ in registry.online.values():
            peer.writer.close()
        await server.wait_closed()
