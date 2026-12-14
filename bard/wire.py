"""Bounded, newline framed JSON RPC over a bidirectional stream."""
import asyncio
import json
import secrets

LIMIT = 1024 * 1024


class Error(Exception):
    pass


async def receive(reader):
    line = await reader.readline()
    if not line:
        raise EOFError
    obj = json.loads(line)
    if not isinstance(obj, dict):
        raise Error("expected object")
    return obj


async def send(writer, obj):
    frame = json.dumps(obj).encode() + b"\n"
    if len(frame) > LIMIT:
        raise Error("frame too large")
    writer.write(frame)
    await asyncio.wait_for(writer.drain(), 5)


class Peer:
    def __init__(self, reader, writer, handler):
        self.reader = reader
        self.writer = writer
        self.handler = handler
        self.pending = {}
        self.tasks = set()

    async def call(self, request):
        if len(self.pending) >= 32:
            raise Error("busy")
        key = secrets.token_hex(16)
        future = asyncio.get_running_loop().create_future()
        self.pending[key] = future
        try:
            await send(self.writer, dict(id=key, request=request))
            reply = await asyncio.wait_for(future, 12)
            if "error" in reply:
                raise Error(reply["error"])
            return reply["result"]
        finally:
            self.pending.pop(key, None)

    async def answer(self, key, request):
        try:
            try:
                result = await self.handler(request)
                await send(self.writer, dict(id=key, result=result))
            except Error as exc:
                await send(self.writer, dict(id=key, error=str(exc)))
            except (KeyError, ValueError, TypeError):
                await send(self.writer, dict(id=key, error="invalid request"))
        except (OSError, TimeoutError, Error):
            self.writer.close()

    async def run(self):
        try:
            while True:
                msg = await asyncio.wait_for(receive(self.reader), 45)
                key = msg["id"]
                if not isinstance(key, str) or len(key) > 64:
                    raise Error("invalid id")
                if "request" in msg:
                    if len(self.tasks) >= 32 or not isinstance(msg["request"], dict):
                        raise Error("invalid request or busy")
                    task = asyncio.create_task(self.answer(key, msg["request"]))
                    self.tasks.add(task)
                    task.add_done_callback(self.tasks.discard)
                else:
                    future = self.pending.get(key)
                    if future and not future.done():
                        future.set_result(msg)
        finally:
            self.writer.close()
            for future in self.pending.values():
                if not future.done():
                    future.set_exception(Error("disconnected"))
            for task in self.tasks:
                task.cancel()
