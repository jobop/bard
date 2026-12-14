#!/bin/sh
set -eu
umask 077
mkdir .demo
cd .demo
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -subj /CN=BardDemo -keyout ca.key -out ca.pem -days 7 -addext basicConstraints=critical,CA:TRUE
for id in registry alice.demo bob.demo archive.demo; do
  openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -keyout "$id.key" -out "$id.csr" -subj "/CN=$id"
  printf 'subjectAltName=DNS:%s.bard\n' "$id" > "$id.ext"
  openssl x509 -req -in "$id.csr" -CA ca.pem -CAkey ca.key -CAcreateserial -days 5 -extfile "$id.ext" -out "$id.pem"
done
cat > server.json <<JSON
{"listen":"127.0.0.1:17400","cert":"registry.pem","key":"registry.key","ca":"ca.pem",
 "archives":{"demo":"127.0.0.1:17403"},"catalog":"catalog.json","nodes":{"alice":"demo","bob":"demo"},
 "edges":[["alice/fix","hands_off","bob/check"],["bob/check","depends_on","alice/review"]]}
JSON
cat > alice.json <<JSON
{"node":"alice","topic":"demo","listen":"127.0.0.1:17401","advertise":"127.0.0.1:17401","server":"127.0.0.1:17400",
 "archive":"127.0.0.1:17403","syncSeconds":2,"cert":"alice.demo.pem","key":"alice.demo.key","ca":"ca.pem",
 "sessions":{"fix":{"provider":"dsh","native":true,"path":"dsh.jsonl","readers":["bob"]},"review":{"provider":"opencode","path":"export.json","readers":[]}}}
JSON
cat > bob.json <<JSON
{"node":"bob","topic":"demo","listen":"127.0.0.1:17402","advertise":"127.0.0.1:17402","server":"127.0.0.1:17400",
 "archive":"127.0.0.1:17403","syncSeconds":2,"cert":"bob.demo.pem","key":"bob.demo.key","ca":"ca.pem",
 "sessions":{"check":{"provider":"pi","path":"pi.jsonl","readers":["alice"]}}}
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
{"topic":"demo","listen":"127.0.0.1:17403","ca":"ca.pem","cert":"archive.demo.pem","key":"archive.demo.key","storage":{"type":"memory"}}
JSON
