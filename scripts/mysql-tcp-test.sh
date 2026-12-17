#!/usr/bin/env bash
# Exercise the registry's actual driver and inspect the negotiated MySQL cipher.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
tmp=$(mktemp -d)
cleanup() {
  rc=$?
  if ((rc)); then
    for f in "$tmp"/store-*.log; do
      if [[ -f $f ]]; then tail -n 3 "$f" >&2; fi
    done
  fi
  if [[ -n ${registry:-} ]]; then
    kill "$registry" 2>/dev/null || true
    wait "$registry" || true
    if ((rc)); then tail -n 12 "$tmp/registry.log" >&2; fi
  fi
  if [[ -n ${pid:-} ]]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" || true
  fi
  if ((rc)); then tail -n 12 "$tmp/mysql.log" >&2 || true; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
base=${MYSQL_BASE:-$(dirname "$(dirname "$(command -v mysqld)")")}
db=(mysqld --no-defaults --basedir="$base" --datadir="$tmp/data" --socket="$tmp/mysql.sock"
    --pid-file="$tmp/mysql.pid" --secure-file-priv=NULL --mysqlx=OFF --skip-log-bin
    --innodb-buffer-pool-size=64M --skip-name-resolve)
if [[ -n ${BARD_INDEX_BENCH:-} && -n ${BARD_REDO_MIB:-} ]]; then
  [[ $BARD_REDO_MIB =~ ^[1-9][0-9]*$ ]] || exit 2
  db+=("--innodb-redo-log-capacity=${BARD_REDO_MIB}M")
fi
sql() { mysql --defaults-file="$tmp/client.cnf" --protocol=SOCKET --socket="$tmp/mysql.sock" -uroot "$@"; }
start() {
  "${db[@]}" "$@" >>"$tmp/mysql.log" 2>&1 &
  pid=$!
  for _ in {1..150}; do
    if sql -e 'SELECT 1' >/dev/null 2>&1; then return; fi
    kill -0 "$pid" || return 1
    sleep .2
  done
  return 1
}

# Provision users over a private socket before opening the loopback listener.
"${db[@]}" --initialize-insecure >"$tmp/mysql.log" 2>&1
printf '[client]\n' > "$tmp/client.cnf"
start --skip-networking
BARD_TEST_DB_PASSWORD=$(openssl rand -hex 24)
sql <<SQL
CREATE DATABASE bard;
CREATE USER 'bard'@'127.0.0.1' IDENTIFIED BY '$BARD_TEST_DB_PASSWORD';
GRANT SELECT,INSERT,UPDATE ON bard.* TO 'bard'@'127.0.0.1';
SQL
sql bard < deploy/mysql.sql
if [[ ${1:-} == --store ]]; then
  BARD_INDEX_PASSWORD=$(openssl rand -hex 24)
  export BARD_INDEX_PASSWORD
  sql <<SQL
CREATE DATABASE bard_index;
CREATE USER 'idx'@'127.0.0.1' IDENTIFIED BY '$BARD_INDEX_PASSWORD' REQUIRE SSL;
CREATE USER 'plain'@'127.0.0.1' IDENTIFIED BY '$BARD_INDEX_PASSWORD';
GRANT SELECT,INSERT,UPDATE,DELETE ON bard_index.* TO 'idx'@'127.0.0.1','plain'@'127.0.0.1';
SQL
  sql bard_index < deploy/store-mysql.sql
  if [[ -n ${BARD_INDEX_BINARY:-} && -n ${BARD_INDEX_BENCH:-} ]]; then
    sql bard_index -e 'ALTER TABLE bard_store_objects ALTER COLUMN next_work SET DEFAULT 0, ADD INDEX expiry(bucket,cleanup_at)'
  fi
fi
root_password=$(openssl rand -hex 24)
sql <<<"ALTER USER 'root'@'localhost' IDENTIFIED BY '$root_password';"
printf 'password=%s\n' "$root_password" >> "$tmp/client.cnf"
kill "$pid"
wait "$pid"
pid=

openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=bard-test-ca \
  -keyout "$tmp/ca.key" -out "$tmp/ca.pem" 2>/dev/null
openssl req -new -newkey rsa:2048 -nodes -subj /CN=localhost \
  -keyout "$tmp/server.key" -out "$tmp/server.csr" 2>/dev/null
openssl x509 -req -in "$tmp/server.csr" -CA "$tmp/ca.pem" -CAkey "$tmp/ca.key" \
  -CAcreateserial -days 1 -extfile <(echo 'subjectAltName=IP:127.0.0.1') -out "$tmp/server.pem"
port=$(python3 -c 'import socket
with socket.socket() as s:
    s.bind(("127.0.0.1", 0))
    print(s.getsockname()[1])')
start --bind-address=127.0.0.1 --port="$port" --ssl-ca="$tmp/ca.pem" \
  --ssl-cert="$tmp/server.pem" --ssl-key="$tmp/server.key"
BARD_TEST_MYSQL_ADDR="127.0.0.1:$port" BARD_TEST_MYSQL_CA="$tmp/ca.pem" \
  BARD_TEST_DB_PASSWORD="$BARD_TEST_DB_PASSWORD" \
  go test -race -count=1 -v -run '^TestMySQL(TransportPolicy|TCP)$' ./internal/server

# Start only the registry from YAML and verify that it actually joins MySQL.
if [[ -n ${BARD_INDEX_BINARY:-} && -n ${BARD_INDEX_BENCH:-} ]]; then
  cp "$BARD_INDEX_BINARY" "$tmp/bard"
else
  go build -o "$tmp/bard" ./cmd/bard
fi
cat > "$tmp/server.yaml" <<YAML
registry:
  listen: 127.0.0.1:0
  mysql:
    address: 127.0.0.1:$port
    database: bard
    user: bard
    passwordEnv: BARD_TEST_DB_PASSWORD
    tls: false
YAML
(cd "$tmp" && BARD_TEST_DB_PASSWORD="$BARD_TEST_DB_PASSWORD" exec ./bard server server.yaml) >"$tmp/registry.log" 2>&1 &
registry=$!
for _ in {1..100}; do
  kill -0 "$registry"
  addr=$(awk '/server listening on/ {print $NF}' "$tmp/registry.log")
  if [[ -n $addr ]] && curl -fsS --max-time 2 "http://$addr/syncz" | grep -q '"directory_revision"'; then
    [[ $(sql -N bard -e "SELECT COUNT(*) FROM bard_registry WHERE id=1 AND policy_hash IS NOT NULL") == 1 ]]
    echo "YAML registry synchronized with MySQL"
    if [[ ${1:-} == --store ]]; then
      # The combined YAML test restarts the same registry in this directory.
      kill "$registry"
      wait "$registry" || true
      registry=
      BARD_TEST_DB_PASSWORD="$BARD_TEST_DB_PASSWORD" python3 -B scripts/store/mysql.py "$tmp" "$port"
    fi
    exit 0
  fi
  sleep .2
done
exit 1
