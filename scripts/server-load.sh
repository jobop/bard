#!/usr/bin/env bash
# Disposable local-only benchmark. Keep separate from race-enabled tests.
set -euo pipefail
cd "$(dirname "$0")/.."
if (( $# > 1 )) || [[ $# == 1 && $1 != --chaos ]]; then
  echo "usage: bash scripts/server-load.sh [--chaos]" >&2
  exit 2
fi
root=$PWD
tmp=$(mktemp -d)
go build -buildvcs=false -o "$tmp/bard" ./cmd/bard
if [[ $# == 0 ]]; then go build -buildvcs=false -o "$tmp/load" ./scripts/loadtest; fi
cd "$tmp"
cleanup(){
  rc=$?
  if ((rc)); then tail -n 10 ./*.log >&2 || true; fi
  jobs -pr | xargs -r kill 2>/dev/null || true
  wait || true
  rm -rf "$tmp"
}
trap cleanup EXIT
unset BARD_WEB_ENABLED BARD_SOCKET
base=${MYSQL_BASE:-$(dirname "$(dirname "$(command -v mysqld)")")}
socket="$tmp/mysql.sock"
db=(mysqld --no-defaults --basedir="$base" --datadir="$tmp/data" --socket="$socket" --pid-file="$tmp/db.pid" --secure-file-priv=NULL --skip-networking --mysqlx=OFF --skip-log-bin --innodb-buffer-pool-size=64M)
sql(){ mysql --no-defaults --protocol=SOCKET --socket="$socket" -uroot "$@"; }
wait_for(){
 for _ in {1..150};do
   if "$@" >/dev/null 2>&1;then return;fi
   sleep .2
 done
 return 1
}
"${db[@]}" --initialize-insecure >mysql.log 2>&1
"${db[@]}" >>mysql.log 2>&1 &
wait_for sql -e "SELECT 1"
sql -e "CREATE DATABASE bard; CREATE USER 'bard'@'localhost'; GRANT SELECT,INSERT,UPDATE ON bard.* TO 'bard'@'localhost'"
sql bard < "$root/deploy/mysql.sql"
pids=()
for port in 28600 28604;do
 jq -n --arg addr "127.0.0.1:$port" --arg sock "$socket" '{listen:$addr,archives:{chaos:"127.0.0.1:28608"},auth:{mode:"none"},mysql:{cluster:"bench",generation:1,socket:$sock,database:"bard",user:"bard"}}' > "$port.json"
 if [[ ${1:-} == --chaos ]]; then continue; fi
 ./bard server "$port.json" >"$port.log" 2>&1 & pid=$!
 pids+=("$pid")
 wait_for curl --noproxy '*' -fsS "http://127.0.0.1:$port/syncz"
 kill -0 "$pid"
done
if [[ ${1:-} == --chaos ]]; then
 ./bard store --auth none --namespace chaos --listen 127.0.0.1:28608 --storage memory >store.log 2>&1 &
 pid=$!
 wait_for curl --noproxy '*' -sS "http://127.0.0.1:28608/"
 kill -0 "$pid"
 python3 "$root/scripts/registration-chaos.py"
 kill "$pid"
else
 for workers in ${WORKERS:-8 32};do
  ./load -workers "$workers" -nodes "${NODES:-128}" -duration "${DURATION:-6s}" -phases "${PHASES:-register,delta,full,cached,related,probe,mixed}"
 done
 # Verify durable replica contents after *unclean* shutdown, not just HTTP views.
 # No publishers are running at this point. Allow the next lease poll to finish.
 sleep 2
 kill -KILL "${pids[@]}"
 for pid in "${pids[@]}"; do wait "$pid" 2>/dev/null || true; done
fi
sql bard -N -B -e "SELECT entry_key,revision,SHA2(payload,256),TIMESTAMPDIFF(MICROSECOND,'1970-01-01',expires_at)
 FROM bard_directory WHERE cluster_id='bench' AND payload IS NOT NULL ORDER BY entry_key" >expected.tsv
python3 - "${NODES:-128}" <<'PY'
import glob,hashlib,json,os,sqlite3,sys
with open("expected.tsv") as f:
    expected=[line.strip().split("\t") for line in f]
paths=glob.glob(".bard-registry/*.sqlite")
acks = None
if os.path.exists("acks.json"):
    with open("acks.json") as f:
        acks=json.load(f)
count = len(acks) if acks is not None else int(sys.argv[1])
if len(expected)!=count or len(paths)!=2:
    raise SystemExit("unexpected MySQL or replica count")
for path in paths:
    db=sqlite3.connect(path)
    if db.execute("PRAGMA integrity_check").fetchall()!=[("ok",)]:
        raise SystemExit("SQLite integrity failure")
    if db.execute("SELECT COUNT(*) FROM pending").fetchone()[0]:
        raise SystemExit("outbox not drained")
    actual=[[key,str(rev),hashlib.sha256(data).hexdigest(),str(until)] for key,rev,data,until in
            db.execute("SELECT k,rev,payload,until_us FROM directory ORDER BY k")]
    if actual!=expected:
        raise SystemExit("durable directory diverged from MySQL")
    if acks is not None:
        stored={}
        for key,data in db.execute("SELECT k,payload FROM directory"):
            sid=key.split("/",2)[2]
            meta=json.loads(data)["meta"]
            stored[sid]=[meta["version"],meta["count"]]
        if stored!=acks:
            raise SystemExit("acknowledged registrations differ from durable storage")
    db.close()
print(f"Two SQLite replicas after SIGKILL: integrity OK, empty outboxes, {len(expected)} rows each match MySQL including payload hashes, revisions and deadlines",file=sys.stderr)
PY
