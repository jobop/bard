"""Direct S3 transport. No bucket credentials or endpoints travel via Bard."""
import base64
import hashlib
import ipaddress
import json
import re
import time
from urllib.parse import urlsplit


def _sha(data):
    return hashlib.sha256(data).hexdigest()


def _event(meta, event, previous, prefix):
    # Preserve previous JSON bytes, including large integers written by another SDK.
    seq = meta["revision"]
    start = b'{"schema":"bard.events.v1","harness":' + json.dumps(meta["harness"]).encode() + b',"events":['
    event = re.sub(r"[<>&\u2028\u2029]", lambda m: "\\u%04x" % ord(m[0]), event.decode()).encode()
    if seq == 1:
        return start + event + b"]}"
    if not prefix or not prefix.startswith(start) or not prefix.endswith(b"]}"):
        raise RuntimeError("409: invalid event prefix")
    events = json.loads(prefix)["events"]
    rev = previous["revision"]
    if not isinstance(events, list) or len(events) != rev or rev not in (seq - 1, seq):
        raise RuntimeError("409: event sequence mismatch")
    if rev == seq:
        if not prefix.endswith(b"," + event + b"]}"):
            raise RuntimeError("409: conflicting event retry")
        return prefix
    return prefix[:-2] + b"," + event + b"]}"


class S3:
    def __init__(self, config, namespace, publisher, timeout):
        endpoint = config.get("endpoint", "").lower()
        self.bucket = config.get("bucket", "")
        insecure = config.get("insecure", False)
        if (config.get("type") != "s3" or not isinstance(insecure, bool)
                or set(config) - {"type", "endpoint", "bucket", "region", "insecure"}
                or not re.fullmatch(r"[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]", self.bucket)
                or ".." in self.bucket or re.search(r"[/@?#%\\\s]", endpoint)):
            raise ValueError("invalid S3 configuration")
        u = urlsplit(("http://" if insecure else "https://") + endpoint)
        if not u.hostname or u.port == 0 or endpoint.endswith(":"):
            raise ValueError("expected S3 host[:port]")
        if insecure and not ipaddress.ip_address(u.hostname).is_loopback:
            raise ValueError("plaintext S3 only allowed on loopback")
        self.namespace, self.publisher = namespace, publisher
        self.address = "s3:" + _sha(f"{str(insecure).lower()}\0{endpoint}\0{self.bucket}".encode())
        self.options = dict(endpoint_url=u.geturl(), region_name=config.get("region") or "us-east-1")
        self.timeout, self.client = timeout, None

    def _client(self):
        if self.client is None:
            try:
                import boto3
                from botocore.config import Config
            except ImportError as exc:
                raise RuntimeError("install bard-session-sdk[s3] to use S3") from exc
            config = Config(signature_version="s3v4", s3={"addressing_style": "path"},
                            connect_timeout=self.timeout, read_timeout=self.timeout,
                            retries={"total_max_attempts": 1}, request_checksum_calculation="when_required")
            self.client = boto3.client("s3", config=config, **self.options)
        return self.client

    def close(self):
        if self.client:
            self.client.close()
            self.client = None

    def _key(self, session, meta, opened):
        if (not isinstance(opened, bool) or meta.get("retrieval") != "s3"
                or meta.get("address") != self.address or meta.get("expires_at", 0) <= time.time()
                or not re.fullmatch(r"[0-9a-f]{64}", meta["version"])
                or not 0 < meta["size"] <= 64 << 20):
            raise RuntimeError("untrusted or expired S3 descriptor")
        root = "bard/none/" if opened else "bard/"
        if not meta.get("s3_blob"):
            return f"{root}v1/{self.namespace}/{session}.json"
        revision = meta["revision"]
        if type(revision) is not int or not 0 < revision < 2**53:
            raise RuntimeError("invalid S3 revision")
        return f"{root}v2/{self.namespace}/{session}/{revision}-{meta['version']}.json"

    def read(self, session, meta, opened):
        key = self._key(session, meta, opened)
        limit = meta["size"] if meta.get("s3_blob") else 96 << 20
        response = self._client().get_object(Bucket=self.bucket, Key=key)
        stream = response["Body"]
        try:
            data = stream.read(limit + 1)
        finally:
            stream.close()
        if len(data) > limit:
            raise RuntimeError("oversized S3 response")
        if not meta.get("s3_blob"):
            # Native daemon snapshots carry an independent, mutable read policy.
            doc = json.loads(data)
            m = doc["meta"]
            if (doc["session"] != session or m["version"] != meta["version"]
                    or m["expires_at"] <= time.time() or (not opened and not session.startswith(self.publisher + "/")
                    and self.publisher not in m.get("readers", []))):
                raise RuntimeError("stale or denied S3 snapshot")
            data = base64.b64decode(doc["data"], validate=True)
        if len(data) != meta["size"] or _sha(data) != meta["version"]:
            raise RuntimeError("S3 snapshot digest or size mismatch")
        return data

    def write(self, ticket, data, append):
        session, meta, previous = ticket["session"], ticket["meta"], ticket.get("previous")
        opened = ticket["s3_open"]
        if not meta.get("s3_blob"):
            raise RuntimeError("invalid S3 upload descriptor")
        if append:
            prefix = None
            if meta["revision"] > 1:
                if not previous or previous["revision"] not in (meta["revision"] - 1, meta["revision"]):
                    raise RuntimeError("409: event sequence mismatch")
                prefix = self.read(session, previous, opened)
            data = _event(meta, data, previous, prefix)
            meta.update(size=len(data), count=meta["revision"], version=_sha(data))
        if not 0 < len(data) == meta["size"] <= ticket["max_bytes"]:
            raise RuntimeError("413: snapshot exceeds upload limit")
        key = self._key(session, meta, opened)
        if previous and previous["revision"] == meta["revision"] and previous["version"] != meta["version"]:
            raise RuntimeError("409: conflicting revision")
        self._client().put_object(Bucket=self.bucket, Key=key, Body=data, ContentType="application/json")
        return meta
