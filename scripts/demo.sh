#!/bin/sh
set -eu
umask 077
mkdir .demo
cd .demo
if [ "${1:-}" != "--no-auth" ]; then
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -subj /CN=BardDemo -keyout ca.key -out ca.pem -days 7 -addext basicConstraints=critical,CA:TRUE
  for id in registry alice.demo bob.demo archive.demo; do
    openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -keyout "$id.key" -out "$id.csr" -subj "/CN=$id"
    printf 'subjectAltName=DNS:%s.bard\n' "$id" > "$id.ext"
    openssl x509 -req -in "$id.csr" -CA ca.pem -CAkey ca.key -CAcreateserial -days 5 -extfile "$id.ext" -out "$id.pem"
  done
fi
cat > server.json <<JSON
{"listen":"127.0.0.1:17400","cert":"registry.pem","key":"registry.key","ca":"ca.pem",
 "archives":{"demo":"127.0.0.1:17403"},"catalog":"catalog.json","nodes":{"alice":"demo","bob":"demo"}}
JSON
cat > alice.json <<JSON
{"publisher":"alice","namespace":"demo","server":"127.0.0.1:17400",
 "storage":{"type":"http","endpoint":"127.0.0.1:17403"},"syncSeconds":2,"cert":"alice.demo.pem","key":"alice.demo.key","ca":"ca.pem",
 "sessions":{"fix":{"harness":"dsh","native":true,"path":"dsh.jsonl","readers":["bob"]},"review":{"harness":"opencode","path":"export.json","readers":[]}}}
JSON
cat > bob.json <<JSON
{"publisher":"bob","namespace":"demo","server":"127.0.0.1:17400",
 "storage":{"type":"http","endpoint":"127.0.0.1:17403"},"syncSeconds":2,"cert":"bob.demo.pem","key":"bob.demo.key","ca":"ca.pem",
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
{"namespace":"demo","listen":"127.0.0.1:17403","ca":"ca.pem","cert":"archive.demo.pem","key":"archive.demo.key","storage":{"type":"memory"}}
JSON

if [ "${1:-}" = "--no-auth" ]; then
  for config in server.json alice.json bob.json archive.json; do
    jq 'del(.cert,.key,.ca,.nodes) | if .sessions then .sessions |= map_values(del(.readers)) else . end' "$config" > trusted.json
    mv trusted.json "$config"
  done
fi
