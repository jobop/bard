#!/usr/bin/env bash
set -euo pipefail
if (( $# > 1 )) || [[ $# == 1 && $1 != --sdk-direct ]]; then
  echo "usage: bash scripts/cluster-test.sh [--sdk-direct]" >&2
  exit 2
fi
if [[ ${1:-} == --sdk-direct ]]; then
  BARD_CLUSTER_AUTH=none
  BARD_TEST_COMPACT=0
fi
root=$PWD
tmp=$(mktemp -d)
go build -race -buildvcs=false -o "$tmp/bard" ./cmd/bard
cd "$tmp"
trap 'if [[ -n ${paused:-} ]]; then kill -CONT "$paused" 2>/dev/null || true; fi; jobs -pr | xargs -r kill 2>/dev/null || true; wait || true; rm -rf "$tmp"' EXIT
sh "$root/scripts/demo.sh"
cd .demo
sed -i "s/:1740/:1840/g" alice.json bob.json archive.json server.json
export GORACE="atexit_sleep_ms=0 halt_on_error=1"
until_ok(){
 for i in $(seq 1 100); do
   if "$@" 2>/dev/null; then return; fi
   sleep .2
 done
 echo "timeout: $*" >&2
 tail -n 5 ./*.log >&2
 exit 1
}
base=${MYSQL_BASE:-$(dirname "$(dirname "$(command -v mysqld)")")}
socket="$tmp/mysql.sock"
db=(mysqld --no-defaults --basedir="$base" --datadir="$tmp/data" --socket="$socket" --pid-file="$tmp/db.pid" --secure-file-priv=NULL --skip-networking --mysqlx=OFF --skip-log-bin --innodb-buffer-pool-size=64M)
sql(){ mysql --no-defaults --protocol=SOCKET --socket="$socket" -uroot "$@"; }
start_database(){
 "${db[@]}" >>mysql.log 2>&1 & dbpid=$!
 until_ok sql -e 'SELECT 1'
}
# The private temporary database never opens a TCP listener.
"${db[@]}" --initialize-insecure >mysql.log 2>&1 || { cat mysql.log; exit 1; }
start_database
sql -e "CREATE DATABASE bard; CREATE USER 'bard'@'localhost'; GRANT SELECT,INSERT,UPDATE ON bard.* TO 'bard'@'localhost'"
sql bard < "$root/deploy/mysql.sql"
# Verify an existing installation can apply the additive schema upgrade.
sql bard -e "ALTER TABLE bard_directory DROP INDEX beats,DROP COLUMN lease_revision; ALTER TABLE bard_clusters DROP COLUMN lease_revision"
sql bard < "$root/deploy/mysql-lease-upgrade.sql"
jq --arg socket "$socket" 'del(.catalog) | .topologyFilters=[{name:"set",options:{node:"bob",match:{role:"owner"},values:{namespace:"team"}}}] | .mysql={cluster:"test",generation:1,auditSeconds:4,socket:$socket,database:"bard",user:"bard"}' server.json > one.json
if [[ ${BARD_TEST_COMPACT:-0} == 1 ]]; then
 sql bard -e "GRANT DELETE ON bard.bard_directory TO 'bard'@'localhost'"
 jq '.mysql.tombstoneRevisions=2 | .maxArchivedSessions=3' one.json > compact.json
 mv compact.json one.json
fi
if [[ ${1:-} == --sdk-direct ]]; then
  jq 'del(.archives)' one.json > dynamic.json
  mv dynamic.json one.json
fi
jq '.listen="127.0.0.1:18404"' one.json > two.json
jq '.sessions.fix.metadata={role:"owner"}|.reportPlugins=[{name:"set",options:{harness:"dsh",values:{issue:"B-42"}}}]|.otlpListen="127.0.0.1:18431"|.sessions.fix.nativeId="fix"|.sessions.review.nativeId="review"|del(.server)|.servers=["127.0.0.1:18400","127.0.0.1:18404"]' alice.json > a.json
jq '.topologyPostprocessors=[{name:"set",options:{match:{namespace:"team"},values:{local:"yes"}}}]|.otlpListen="127.0.0.1:18432"|.sessions.check.nativeId="demo"|del(.server)|.servers=["127.0.0.1:18404","127.0.0.1:18400"]' bob.json > b.json
if [[ ${BARD_CLUSTER_AUTH:-mtls} == none ]];then
 for config in one.json two.json a.json b.json archive.json;do
   jq 'del(.cert,.key,.ca,.nodes) | .auth={mode:"none"} | if .sessions then .sessions |= map_values(del(.readers)) else . end' "$config" > trusted.json
   mv trusted.json "$config"
 done
fi
rpc(){
 if [[ ${BARD_CLUSTER_AUTH:-mtls} == none ]];then
   curl -fsS --max-time 5 --noproxy '*' -H 'Bard-Node: bob' -H 'Bard-Namespace: demo' "http://127.0.0.1:$1/$2" "${@:3}"
   return
 fi
 curl -fsS --max-time 5 --noproxy '*' --resolve "registry.bard:$1:127.0.0.1" --cacert ca.pem --cert bob.demo.pem --key bob.demo.key "https://registry.bard:$1/$2" "${@:3}"
}
degraded(){ [[ $(rpc "$1" syncz -o /dev/null -w '%{http_code}' || true) == 503 ]]; }
drained(){ rpc "$1" syncz | jq -e '.synchronized and .pending==0'; }
graph(){ rpc "$1" topology -d null | jq -e "$2" >/dev/null; }
cache(){ ../bard --socket bob.sock topology | jq -e "$1" >/dev/null; }
../bard server one.json >one.log 2>&1 & one=$!
../bard server two.json >two.log 2>&1 & two=$!
until_ok rpc 18400 readyz
until_ok rpc 18404 readyz
if [[ ${1:-} == --sdk-direct ]]; then
  ../bard store archive.json &
  store_up(){ curl -sS --max-time 2 --noproxy '*' http://127.0.0.1:18403/ -o /dev/null; }
  until_ok store_up
  sdk(){ python3 -B "$root/scripts/sdk-cluster-test.py" "$1"; }
  # Spread one caller across two isolated WALs, then verify convergence.
  kill "$dbpid"
  wait "$dbpid"
  until_ok degraded 18400
  until_ok degraded 18404
  python3 -B "$root/scripts/sdk-routing-test.py" send
  start_database
  until_ok drained 18400
  until_ok drained 18404
  python3 -B "$root/scripts/sdk-routing-test.py" verify
  sql bard -N -B --raw -e "SELECT payload FROM bard_directory WHERE entry_key LIKE 'nodes/demo/route%/e-%'" | jq -es '
    length==96 and all(.[]; (.observations|length)==1)'
  sdk seed
  until_ok drained 18400
  until_ok drained 18404
  kill -KILL "$one"
  wait "$one" || true
  sdk takeover & holder=$!
  until_ok test -f sdk-recovered
  kill "$dbpid"
  wait "$dbpid"
  until_ok degraded 18404
  touch sdk-offline
  wait "$holder"
  rpc 18404 syncz --no-fail | jq -e '.synchronized == false and .pending > 0'
  # The surviving replica must recover unflushed SDK events from its own WAL.
  kill -KILL "$two"
  wait "$two" || true
  ../bard server two.json >offline-restart.log 2>&1 & two=$!
  until_ok rpc 18404 readyz
  until_ok degraded 18404
  sdk restart
  start_database
  until_ok drained 18404
  # Leave only the original replica online. It never saw the offline writes.
  kill -KILL "$two"
  wait "$two" || true
  ../bard server one.json >restarted.log 2>&1 & one=$!
  until_ok drained 18400
  sdk verify
  exit 0
fi
jq '.maxSessionUploadBytes=100|.listen="127.0.0.1:18405"' two.json > conflict.json
if timeout 10 ../bard server conflict.json >conflict.log 2>&1;then exit 1;fi
grep -q 'cluster policy mismatch' conflict.log
if [[ ${BARD_TEST_COMPACT:-0} == 1 ]]; then
 # Pause one replica with a real registration in its local cache.
 sql bard -e "UPDATE bard_clusters SET revision=1 WHERE cluster_id='test';
 INSERT INTO bard_directory(cluster_id,entry_key,revision,payload,expires_at) VALUES ('test','nodes/demo/bob',1,'{}',UTC_TIMESTAMP(6)+INTERVAL 1 MINUTE)"
 until_ok graph 18404 '(.sessions|length)==0'
 paused=$two
 kill -STOP "$paused"
 revision(){ graph 18400 'true' && [[ $(sql bard -N -e "SELECT revision FROM bard_clusters WHERE cluster_id='test'") == "$1" ]]; }
 for i in 2 3 4; do
   if [[ $i == 2 ]]; then
     sql bard -e "UPDATE bard_directory SET expires_at=UTC_TIMESTAMP(6) WHERE entry_key='nodes/demo/bob'"
   else
     sql bard -e "INSERT INTO bard_directory(cluster_id,entry_key,revision,payload,expires_at) VALUES ('test','nodes/demo/old$i',1,'{}',UTC_TIMESTAMP(6))"
   fi
   until_ok revision "$i"
 done
 [[ $(sql bard -N -e "SELECT COUNT(*) FROM bard_directory WHERE entry_key='nodes/demo/bob'") == 0 ]]
 [[ $(sql bard -N -e "SELECT COUNT(*) FROM bard_directory WHERE payload IS NULL") == 2 ]]
 kill -CONT "$paused"
 paused=
 lost_registration(){ graph 18404 '(.sessions|length)==0'; }
 until_ok lost_registration
 echo "Compacted leases and offline replica full resync passed"
fi
../bard store archive.json &
../bard --socket alice.sock daemon a.json & alice=$!
../bard --socket bob.sock daemon b.json & bob=$!
until_ok cache '(.sessions|keys)==["bob/check"] and (.calls|length)==0'
node "$root/plugins/fixture.js" 18431 18432
until_ok cache '.sessions["alice/fix"].count==2 and (.calls|length)==1 and ([.calls[].prior[]?]==["alice/fix"])'
until_ok graph 18400 '.sessions["alice/fix"].count==2 and (.calls|length)==2 and ([.calls[].prior[]?]==["alice/fix"])'
until_ok graph 18404 '.sessions["alice/fix"].count==2 and (.calls|length)==2 and ([.calls[].prior[]?]==["alice/fix"])'
until_ok graph 18404 '.sessions["alice/fix"].metadata=={role:"owner",issue:"B-42",namespace:"team"}'
until_ok cache '.sessions["alice/fix"].metadata.local=="yes"'
sql bard -N -B --raw -e "SELECT payload FROM bard_directory WHERE entry_key='archives/demo/alice/fix'" | jq -e '.meta.metadata=={role:"owner",issue:"B-42"}'
# Inspect the actual registrations accepted by MySQL, including a fast return.
sql bard -N -B --raw -e "SELECT payload FROM bard_directory WHERE entry_key LIKE 'nodes/%' AND payload IS NOT NULL" | jq -es '
  all(.[]; (.observations|length)<=1) and
  ([.[].observations[]? | .kind] | sort) == ["dispatch","dispatch","open","open","open","receive","receive"]'
echo "300 ordinary shells, only 7 collaboration observations registered"
# Both views can contain the expected calls while newer observations are in flight.
# Require convergence on a common version and check the reverse direction too.
same_version(){
 local v
 v=$(rpc 18400 topology -d null | jq -er .version) || return 1
 rpc 18404 "topology?since=$v" -d null | jq -e .unchanged >/dev/null || return 1
 rpc 18400 "topology?since=$v" -d null | jq -e .unchanged >/dev/null
}
until_ok same_version
same_subscription(){
 local v
 v=$(rpc 18400 topology/related -d null | jq -er 'select((.calls|length)==1 and ([.calls[].prior[]?]==["alice/fix"]))|.version') || return 1
 rpc 18404 "topology/related?since=$v" -d null | jq -e .unchanged >/dev/null
}
until_ok same_subscription
echo 'Related topology converged across replicas'
rpc 18400 topology -d null >/dev/null
echo 'Shared revision without a publisher heartbeat passed'
kill -KILL "$one"
wait "$one" || true
echo '{"type":"user/message","data":{"content":"failover"}}' >> dsh.jsonl
until_ok cache '.sessions["alice/fix"].count==3 and .stale==false'
call=$(../bard --socket alice.sock topology | jq -er '.calls|to_entries[]|select(.value.prior==["alice/fix"])|.key')
../bard --socket alice.sock finalize alice/fix --call "$call" | jq -e '.confirmed'
until_ok graph 18404 '.sessions["alice/fix"].retrieval=="http"'
echo 'Registry failover and archive publication passed'
if [[ ${BARD_TEST_COMPACT:-0} == 1 ]]; then
  # Replay the existing key at capacity, then try to add a second one.
  row=$(sql bard -N -B --raw -e "SELECT payload FROM bard_directory WHERE entry_key='archives/demo/alice/fix'")
  pub=$(jq -c '{session:"alice/fix",meta:.meta}' <<<"$row")
  if [[ ${BARD_CLUSTER_AUTH:-mtls} == none ]];then
    post(){ curl -sS -H 'Bard-Node: alice' -H 'Bard-Namespace: demo' http://127.0.0.1:18404/publish -d "$1" -o /dev/null -w '%{http_code}'; }
  else
    post(){ curl -sS --noproxy '*' --resolve registry.bard:18404:127.0.0.1 --cacert ca.pem --cert alice.demo.pem --key alice.demo.key https://registry.bard:18404/publish -d "$1" -o /dev/null -w '%{http_code}'; }
  fi
  [[ $(post "$pub") == 200 ]]
  [[ $(post "$(jq -c '.session="alice/extra"' <<<"$pub")") == 507 ]]
  echo "Archive catalog quota and replacement passed"
fi
echo '{"type":"user/message","data":{"content":"new live version"}}' >> dsh.jsonl
until_ok cache '.sessions["alice/fix"].count==4 and .stale==false'
echo 'Changed source replaced the previous stored snapshot'
persisted(){ sql bard -N -B --raw -e "SELECT payload FROM bard_directory WHERE entry_key='archives/demo/alice/fix'" | jq -e '.meta.count==4'; }
until_ok persisted
kill "$alice" "$two"
wait "$alice";wait "$two"
../bard server one.json >restarted.log 2>&1 & one=$!
until_ok rpc 18400 readyz
until_ok cache '.sessions["alice/fix"].count==4 and .stale==false'
until_ok graph 18400 '.sessions["alice/fix"].count==4 and (.calls|length)==2'
echo 'Cold restart restored stored sessions after publisher shutdown'
until_ok cache '.sessions["alice/fix"].count==4 and .sessions["alice/fix"].retrieval=="http" and .stale==false'
until_ok cache '(.calls|length)==1 and ([.calls[].prior[]?]==["alice/fix"])'
file=$(../bard --socket bob.sock fetch alice/fix | jq -er .path)
grep -q 'new live version' "$file"
cache '.sessions["alice/fix"].metadata=={role:"owner",issue:"B-42",namespace:"team",local:"yes"}'
echo 'Cold store read returned the latest acknowledged update'

# Bring back the other replica and give both a common pre-outage view.
../bard server two.json >restarted-two.log 2>&1 & two=$!
until_ok graph 18404 '.sessions["alice/fix"].retrieval=="http"'
until_ok rpc 18400 syncz
until_ok rpc 18404 syncz
# Correct archived metadata without changing the SQL revision. The old ETag
# must miss on both replicas after their independent audit passes.
until_ok same_version
old=$(rpc 18400 topology -d null | jq -er .version)
sql bard -e "UPDATE bard_directory SET payload=JSON_SET(CAST(payload AS CHAR),
 '$.meta.description','repaired') WHERE entry_key='archives/demo/alice/fix'"
for port in 18400 18404; do
 until_ok graph "$port" '.sessions["alice/fix"].description=="repaired"'
 rpc "$port" "topology?since=$old" -d null | jq -e '.sessions["alice/fix"].description=="repaired"'
done
until_ok same_version
echo "Both replicas invalidated the repaired archive view"
kill "$dbpid"
wait "$dbpid"
for port in 18400 18404; do
 until_ok degraded "$port"
 rpc "$port" livez
 rpc "$port" readyz
 graph "$port" '.degraded and .sessions["alice/fix"].retrieval=="http"'
done
until_ok cache '.stale==false and .degraded'
../bard --socket bob.sock fetch alice/fix | jq -e .cached
# Only Bob is still online. Alice's old lease must not reappear.
echo '{"type":"message","id":"b","parentId":"a","message":{"role":"user","content":"offline update"}}' >> pi.jsonl
for port in 18400 18404; do
 until_ok graph "$port" '.degraded and .sessions["bob/check"].count==2'
done
if [[ ${BARD_TEST_LONG_OUTAGE:-0} == 1 ]]; then
 sleep 48
 for port in 18400 18404; do
  graph "$port" '.degraded and .sessions["bob/check"].count==2 and .sessions["alice/fix"].retrieval=="http"'
 done
 echo 'Cross-replica discovery survived a full lease interval without MySQL'
fi
alice_rpc(){
 if [[ ${BARD_CLUSTER_AUTH:-mtls} == none ]];then
  curl -fsS --max-time 2 --noproxy '*' -H 'Bard-Node: alice' -H 'Bard-Namespace: demo' "http://127.0.0.1:$1/$2" -d "$3"
 else
  curl -fsS --max-time 2 --noproxy '*' --resolve "registry.bard:$1:127.0.0.1" --cacert ca.pem --cert alice.demo.pem --key alice.demo.key "https://registry.bard:$1/$2" -d "$3"
 fi
}
register_offline(){
 local value
 value=$(jq -nc --argjson count "$2" --argjson stamp "$3" '{stamp:$stamp,sessions:{"alice/offline":{harness:"pi",provider:"pi",version:("f"*64),count:$count,readers:["bob"]}}}')
 alice_rpc "$1" register "$value"
 graph "$1" ".degraded and .sessions[\"alice/offline\"].count==$2"
}
stamp=$(date +%s%6N)
register_offline 18400 1 "$stamp"
register_offline 18404 2 "$((stamp+1))"
register_offline 18400 1 "$stamp"
kill -KILL "$two"; wait "$two" || true
../bard server two.json >offline-restart.log 2>&1 & two=$!
until_ok rpc 18404 readyz
alice_rpc 18404 topology null | jq -e '.degraded and .sessions["alice/offline"].count==2 and .sessions["alice/fix"].retrieval=="http"'

start_database
for port in 18400 18404; do
 until_ok drained "$port"
 until_ok graph "$port" '(.degraded!=true) and .sessions["alice/offline"].count==2'
done
sql bard -N -B --raw -e "SELECT payload FROM bard_directory WHERE entry_key='nodes/demo/alice'" | jq -e '.sessions["alice/offline"].count==2'
until_ok cache '.stale==false and (.degraded!=true) and .sessions["alice/fix"].retrieval=="http"'
echo 'MySQL outage, local writes, crash recovery, stale replay conflict and convergence passed'
if [[ ${BARD_TEST_COMPACT:-0} == 1 ]]; then
 # Force the archived deadline in the private test database.
 [[ $(sql bard -N -e "SELECT COUNT(*) FROM bard_directory WHERE entry_key='archives/demo/alice/fix' AND expires_at IS NOT NULL AND payload IS NOT NULL") == 1 ]]
 sql bard -e "UPDATE bard_directory SET expires_at=UTC_TIMESTAMP(6) WHERE entry_key='archives/demo/alice/fix'"
 until_ok graph 18400 '.sessions["alice/fix"].retrieval!="http"'
 cleared(){ [[ $(sql bard -N -e "SELECT COUNT(*) FROM bard_directory WHERE entry_key='archives/demo/alice/fix' AND payload IS NOT NULL") == 0 ]]; }
 until_ok cleared
 echo 'Expired archive removed from MySQL and replica view'
fi

# A reachable but read-only writer must not take the discovery service down.
sql -e "SET GLOBAL read_only=ON"
until_ok degraded 18400
rpc 18400 readyz
register_offline 18400 3 "$(date +%s%6N)"
sql -e "SET GLOBAL read_only=OFF"
until_ok drained 18400
until_ok graph 18404 '.sessions["alice/offline"].count==3'
echo "Read-only writer, local update and recovery passed"
# Simulate changes made by an upstream writer while the application user
# is read-only. The first transaction advances the cursor. The second is a
# deliberate silent data divergence, invisible to incremental polling.
sql -e "SET GLOBAL read_only=ON"
until_ok degraded 18400
until_ok degraded 18404
sql bard -e "START TRANSACTION;
 UPDATE bard_clusters SET revision=revision+1 WHERE cluster_id='test';
 UPDATE bard_directory SET revision=(SELECT revision FROM bard_clusters WHERE cluster_id='test'),
 payload=JSON_SET(CAST(payload AS CHAR), '$.sessions.\"alice/offline\".count', 4)
 WHERE entry_key='nodes/demo/alice'; COMMIT"
for port in 18400 18404; do
 until_ok graph "$port" '.degraded and .sessions["alice/offline"].count==4'
done
sql bard -e "UPDATE bard_directory SET payload=JSON_SET(CAST(payload AS CHAR),
 '$.sessions.\"alice/offline\".count', 5) WHERE entry_key='nodes/demo/alice'"
for port in 18400 18404; do
 until_ok graph "$port" '.degraded and .sessions["alice/offline"].count==5'
done
sql -e "SET GLOBAL read_only=OFF"
until_ok drained 18400
until_ok drained 18404
echo 'Both replicas pulled while read-only and repaired same-count silent divergence'

# Drop the ability to acquire the writer lock, without blocking snapshot reads.
sql bard -e "START TRANSACTION; SELECT revision FROM bard_clusters WHERE cluster_id='test' FOR UPDATE;
 SELECT GET_LOCK('held',2); SELECT SLEEP(6); COMMIT" >lock.log & locker=$!
locked(){ [[ $(sql -N -e "SELECT IS_USED_LOCK('held') IS NOT NULL") == 1 ]]; }
until_ok locked
alice_rpc 18400 register '{"sessions":{}}'
until_ok degraded 18400
rpc 18400 readyz
graph 18400 '.sessions["alice/offline"]==null'
wait "$locker"
until_ok drained 18400
until_ok graph 18404 '.sessions["alice/offline"]==null'
echo "Stalled MySQL writer did not block registration or local discovery"

# A reader requires no registration or heartbeat.
until_ok drained 18400
rev(){ sql bard -N -e "SELECT revision FROM bard_clusters WHERE cluster_id='test'"; }
prev=$(rev)
alice_rpc 18400 topology null >/dev/null
[[ $(rev) == "$prev" ]]
echo 'Read-only discovery left the revision unchanged'

if [[ ${BARD_CLUSTER_AUTH:-mtls} == none ]]; then
 # Accumulate more than two batches before allowing a single DB write.
 sql -e "SET GLOBAL read_only=ON"
 until_ok degraded 18400
 for i in {1..130}; do
   curl -fsS --noproxy '*' --max-time 2 -H "Bard-Node: burst$i" -H 'Bard-Namespace: demo' \
     http://127.0.0.1:18400/register -d '{"sessions":{}}' >/dev/null
 done
 rpc 18400 syncz -o /dev/null 2>/dev/null && exit 1
 [[ $(sql bard -N -e "SELECT COUNT(*) FROM bard_directory WHERE entry_key LIKE 'nodes/demo/burst%'") == 0 ]]
 sql -e "SET GLOBAL read_only=OFF"
 until_ok drained 18400
 summary=$(sql bard -N -e "SELECT COUNT(*),COUNT(DISTINCT revision) FROM bard_directory WHERE entry_key LIKE 'nodes/demo/burst%' AND payload IS NOT NULL")
 read -r count batches <<<"$summary"
 [[ $count == 130 && $batches == 3 ]]
 recovered(){ curl -fsS --noproxy '*' --max-time 2 -H 'Bard-Node: burst130' -H 'Bard-Namespace: demo' http://127.0.0.1:18404/topology -d null >/dev/null; }
 until_ok recovered
 echo "Recovered $count offline registrations in $batches MySQL batches"
fi

# Removing the observation checkpoint must not remove independent sessions.
sql bard -e "START TRANSACTION;
 UPDATE bard_clusters SET revision=revision+1 WHERE cluster_id='test';
 UPDATE bard_directory SET revision=(SELECT revision FROM bard_clusters WHERE cluster_id='test'),
 payload=NULL,expires_at=NULL WHERE entry_key LIKE 'nodes/demo/bob/%'; COMMIT"
until_ok graph 18400 '.sessions["bob/check"].count==2'
until_ok graph 18404 '.sessions["bob/check"].count==2'
echo "Published session survived observation checkpoint loss"

if [[ ${BARD_CLUSTER_AUTH:-mtls} == none ]]; then
 # Reuse Bob's ID on the other replica, with a different value in a new namespace.
 other_namespace(){
  curl -fsS --noproxy '*' --max-time 2 -H 'Bard-Node: bob' -H 'Bard-Namespace: other' "http://127.0.0.1:$1/$2" -d "$3"
 }
 other_namespace 18404 register "$(jq -nc '{sessions:{"bob/check":{harness:"pi",provider:"pi",version:("b"*64),count:77}}}')"
 isolated(){
  other_namespace "$1" topology null | jq -e '(.sessions|keys)==["bob/check"] and .sessions["bob/check"].count==77' >/dev/null
 }
 for port in 18400 18404; do
  until_ok isolated "$port"
  graph "$port" '.sessions["bob/check"].count==2'
  if [[ ${BARD_TEST_COMPACT:-0} != 1 ]]; then
   graph "$port" '.sessions["alice/fix"].retrieval=="http"'
  fi
 done
 echo "Both replicas kept same-name sessions and archive views isolated by namespace"
fi

# A known newer policy still fences the old replicas.
sql bard -e "UPDATE bard_clusters SET policy_generation=policy_generation+1"
fenced(){ [[ $(rpc "$1" readyz -o /dev/null -w '%{http_code}' || true) == 503 ]]; }
until_ok fenced 18400
until_ok fenced 18404
echo "Policy fence passed"
