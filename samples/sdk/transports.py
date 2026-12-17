"""Exercise gRPC request metadata and a delayed Kafka result on loopback."""
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
import json
from pathlib import Path
import time
import uuid

import grpc
from kafka import KafkaConsumer, KafkaProducer, TopicPartition
from kafka.admin import KafkaAdminClient, NewTopic

from team import Bard, wait
from bard_sdk import grpc_metadata, kafka_headers, extract_headers


def exercise_transports(binary, caller, replica, endpoint):
    if not endpoint.startswith("127.0.0.1:") or not endpoint[10:].isdigit():
        raise ValueError("use a disposable loopback Kafka listener")
    sender = Bard("x-requests", binary=binary, socket=caller)
    worker = Bard("x-fulfill", binary=binary, socket=replica)
    review = Bard("x-verify", binary=binary, socket=caller)
    topic = "bard-sdk-" + uuid.uuid4().hex
    with ExitStack() as resources:
        for attempt in range(25):
            try:
                admin = KafkaAdminClient(bootstrap_servers=endpoint, api_version_auto_timeout_ms=2000)
                break
            except Exception:
                if attempt == 24:
                    raise
                time.sleep(1)
        resources.callback(admin.close)
        admin.create_topics([NewTopic(topic, num_partitions=1, replication_factor=1)])
        resources.callback(admin.delete_topics, [topic])
        producer = KafkaProducer(bootstrap_servers=endpoint, max_block_ms=10000)
        resources.callback(producer.close)
        consumer = KafkaConsumer(bootstrap_servers=endpoint, group_id=None,
                                 enable_auto_commit=False, consumer_timeout_ms=8000)
        resources.callback(consumer.close)
        partition = TopicPartition(topic, 0)
        consumer.assign([partition])
        consumer.seek(partition, 0)
        producer.send(topic, b"ready").get(timeout=8)
        assert next(consumer).value == b"ready"

        def accept(request, context):
            active = worker.open("fulfill", context.invocation_metadata())
            worker.publish("fulfill", 1, {"order": request.decode(), "approved": True})
            worker.finish("fulfill", active)
            # The RPC accepts work. Only the queue result below is a receipt.
            key = extract_headers(context.invocation_metadata())["traceparent"].encode("ascii")
            producer.send(topic, b"done", key=key, headers=kafka_headers(active)).get(timeout=5)
            return b"accepted"

        pool = resources.enter_context(ThreadPoolExecutor(max_workers=2))
        server = grpc.server(pool)
        server.add_generic_rpc_handlers((grpc.method_handlers_generic_handler(
            "Orders", {"Submit": grpc.unary_unary_rpc_method_handler(accept)}),))
        port = server.add_insecure_port("127.0.0.1:0")
        server.start()
        resources.callback(server.stop, 0)
        channel = resources.enter_context(grpc.insecure_channel(f"127.0.0.1:{port}"))
        grpc.channel_ready_future(channel).result(timeout=10)
        root = sender.open("request")
        job = sender.dispatch("request", root)
        call = channel.unary_unary("/Orders/Submit")
        assert call(b"order42", metadata=grpc_metadata(job), timeout=7) == b"accepted"
        before = review.open("pending", sender.dispatch("request", root)["headers"])
        message = next(consumer)
        assert message.value == b"done" and message.key == job["headers"]["traceparent"].encode("ascii")
        headers = extract_headers(message.headers)
        assert headers["traceparent"].split("-")[1] == job["span"].split("/")[0]
        receipt = sender.receive("request", job)
        consumer.seek(partition, message.offset)
        replay = next(consumer)
        assert replay.headers == message.headers and sender.receive("request", job) == receipt
        after = review.open("result", sender.dispatch("request", root)["headers"])
        target = "team/fulfill"
        wait(lambda: target in (review.upstream(after).get("sessions") or {}))
        assert target not in (review.upstream(before).get("sessions") or {})
        path = Path(review.fetch(after, target)["path"])
        assert json.loads(path.read_bytes()) == {"order": "order42", "approved": True}
        print("gRPC request, delayed Kafka result, redelivery and receipt ordering passed")
