#!/bin/sh
set -eu
umask 077
mkdir .demo
cd .demo
cat > server.json <<JSON
{"listen":"127.0.0.1:17400",
 "archives":{"demo":"127.0.0.1:17403"},"catalog":"catalog.json"}
JSON
cat > alice.json <<JSON
{"publisher":"alice","namespace":"demo","server":"127.0.0.1:17400",
 "storage":{"type":"http","endpoint":"127.0.0.1:17403"},"syncSeconds":2,
 "sessions":{"fix":{"harness":"dsh","native":true,"path":"dsh.jsonl"},"review":{"harness":"opencode","path":"export.json"}}}
JSON
cat > bob.json <<JSON
{"publisher":"bob","namespace":"demo","server":"127.0.0.1:17400",
 "storage":{"type":"http","endpoint":"127.0.0.1:17403"},"syncSeconds":2,
 "sessions":{"check":{"provider":"pi","path":"pi.jsonl"}}}
JSON
cat > dsh.jsonl <<'JSON'
{"type":"user/message","data":{"role":"user","content":"Check failing tests"}}
{"type":"assistant/message","data":{"message":{"role":"assistant","content":[{"type":"text","text":"Check staging config"}]}}}
JSON
cat > pi.jsonl <<'JSON'
{"type":"session","id":"demo","version":3}
{"type":"message","id":"a","parentId":null,"message":{"role":"user","content":"Verify fix"}}
JSON
echo '{"messages":[{"info":{"role":"assistant"},"parts":[{"type":"text","text":"Reviewed"}]}]}' > export.json
cat > archive.json <<JSON
{"namespace":"demo","listen":"127.0.0.1:17403","storage":{"type":"memory"}}
JSON
