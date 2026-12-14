"""Command line entry point for all Bard modes."""
import argparse
import asyncio
import json
import os
from pathlib import Path
import signal
import sys

from .wire import LIMIT, Error, receive, send


async def client(path, request):
    reader, writer = await asyncio.open_unix_connection(path, limit=LIMIT)
    try:
        await send(writer, request)
        reply = await asyncio.wait_for(receive(reader), 20)
        if "error" in reply:
            raise Error(reply["error"])
        return reply["result"]
    finally:
        writer.close()


async def main():
    parser = argparse.ArgumentParser(prog="bard")
    parser.add_argument("--socket", default=os.getenv("BARD_SOCKET", "~/.bard/agent.sock"))
    commands = parser.add_subparsers(dest="op", required=True)
    for mode in ("server", "daemon"):
        commands.add_parser(mode).add_argument("config", type=Path)
    commands.add_parser("local", help="list published local snapshots")
    commands.add_parser("topology").add_argument("--since")
    read = commands.add_parser("read")
    read.add_argument("session", help="node/alias")
    read.add_argument("--version", required=True)
    read.add_argument("--start", type=int, default=0)
    read.add_argument("--size", type=int, default=8)
    args = vars(parser.parse_args())
    path = os.path.expanduser(args.pop("socket"))
    if "config" in args:
        from .daemon import Daemon
        from .server import serve
        config = json.loads(args["config"].read_text())
        asyncio.get_running_loop().add_signal_handler(signal.SIGTERM, asyncio.current_task().cancel)
        if args["op"] == "server":
            await serve(config)
        else:
            await Daemon(config).run(path)
    else:
        print(json.dumps(await client(path, args), ensure_ascii=False))


def run():
    try:
        asyncio.run(main())
    except (KeyboardInterrupt, asyncio.CancelledError):
        pass
    except (Error, OSError, ValueError, KeyError, EOFError, TypeError) as exc:
        print(json.dumps({"error": str(exc) or type(exc).__name__}), file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    run()
