#!/usr/bin/env bash
set -euo pipefail
root=$PWD
tmp=$(mktemp -d)
go build -race -buildvcs=false -o "$tmp/bard" ./cmd/bard
cd "$tmp"
trap 'jobs -pr | xargs -r kill 2>/dev/null || true; wait || true; rm -rf "$tmp"' EXIT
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
jq --arg socket "$socket" 'del(.catalog) | .topologyFilters=[{name:"set",options:{node:"bob",match:{role:"owner"},values:{scope:"team"}}}] | .mysql={cluster:"test",generation:1,socket:$socket,database:"bard",user:"bard"}' server.json > one.json
jq '.listen="127.0.0.1:18404"' one.json > two.json
jq '.sessions.fix.metadata={role:"owner"}|.reportPlugins=[{name:"set",options:{harness:"dsh",values:{issue:"B-42"}}}]|.otlpListen="127.0.0.1:18431"|.sessions.fix.nativeId="fix"|.sessions.review.nativeId="review"|del(.server)|.servers=["127.0.0.1:18400","127.0.0.1:18404"]' alice.json > a.json
jq '.topologyPostprocessors=[{name:"set",options:{match:{scope:"team"},values:{local:"yes"}}}]|.otlpListen="127.0.0.1:18432"|.sessions.check.nativeId="demo"|del(.server)|.servers=["127.0.0.1:18404","127.0.0.1:18400"]' bob.json > b.json
if [[ ${BARD_CLUSTER_AUTH:-mtls} == none ]];then
 for config in one.json two.json a.json b.json archive.json;do
   jq 'del(.cert,.key,.ca,.nodes) | .auth={mode:"none"} | if .sessions then .sessions |= map_values(del(.readers)) else . end' "$config" > trusted.json
   mv trusted.json "$config"
 done
fi
rpc(){
 if [[ ${BARD_CLUSTER_AUTH:-mtls} == none ]];then
   curl -fsS --max-time 5 --noproxy '*' -H 'Bard-Node: bob' -H 'Bard-Topic: demo' "http://127.0.0.1:$1/$2" "${@:3}"
   return
 fi
 curl -fsS --max-time 5 --noproxy '*' --resolve "registry.bard:$1:127.0.0.1" --cacert ca.pem --cert bob.demo.pem --key bob.demo.key "https://registry.bard:$1/$2" "${@:3}"
}
graph(){ rpc "$1" topology -d null | jq -e "$2" >/dev/null; }
cache(){ ../bard --socket bob.sock topology | jq -e "$1" >/dev/null; }
../bard server one.json >one.log 2>&1 & one=$!
../bard server two.json >two.log 2>&1 & two=$!
until_ok rpc 18400 readyz
until_ok rpc 18404 readyz
jq '.maxSessionUploadBytes=100|.listen="127.0.0.1:18405"' two.json > conflict.json
if timeout 10 ../bard server conflict.json >conflict.log 2>&1;then exit 1;fi
grep -q 'cluster policy mismatch' conflict.log
../bard archive archive.json &
../bard --socket alice.sock daemon a.json & alice=$!
../bard --socket bob.sock daemon b.json & bob=$!
until_ok cache '(.sessions|length)==3 and (.calls|length)==0'
node "$root/plugins/fixture.js" 18431 18432
until_ok cache '.sessions["alice/fix"].count==2 and (.calls|length)==2 and ([.calls[].prior[]?]==["alice/fix"])'
until_ok graph 18400 '.sessions["alice/fix"].count==2 and (.calls|length)==2 and ([.calls[].prior[]?]==["alice/fix"])'
until_ok graph 18404 '.sessions["alice/fix"].count==2 and (.calls|length)==2 and ([.calls[].prior[]?]==["alice/fix"])'
until_ok graph 18404 '.sessions["alice/fix"].metadata=={role:"owner",issue:"B-42",scope:"team"}'
until_ok cache '.sessions["alice/fix"].metadata.local=="yes"'
sql bard -N -B --raw -e "SELECT payload FROM bard_directory WHERE entry_key='nodes/demo/alice'" | jq -e '.sessions["alice/fix"].metadata=={role:"owner",issue:"B-42"}'
# Inspect the actual registrations accepted by MySQL, including a fast return.
sql bard -N -B --raw -e "SELECT payload FROM bard_directory WHERE entry_key LIKE 'nodes/%'" | jq -es '
  [.[].observations[] | .kind] | sort == ["dispatch","dispatch","open","open","open","receive","receive"]'
echo "300 ordinary shells, only 7 collaboration observations registered"
v=$(rpc 18400 topology -d null | jq -r .version)
rpc 18404 "topology?since=$v" -d null | jq -e .unchanged
rpc 18400 renew -d null
echo 'Shared revision and cross-replica lease renewal passed'
kill -KILL "$one"
wait "$one" || true
echo '{"type":"user/message","data":{"content":"failover"}}' >> dsh.jsonl
until_ok cache '.sessions["alice/fix"].count==3 and .stale==false'
call=$(../bard --socket alice.sock topology | jq -er '.calls|to_entries[]|select(.value.prior==["alice/fix"])|.key')
../bard --socket alice.sock finalize alice/fix --call "$call" | jq -e '.confirmed'
until_ok graph 18404 '.sessions["alice/fix"].retrieval=="http"'
echo 'Registry failover and archive publication passed'
echo '{"type":"user/message","data":{"content":"new live version"}}' >> dsh.jsonl
until_ok cache '.sessions["alice/fix"].count==4 and .stale==false'
echo 'Live version superseded the archive'
kill "$alice" "$two"
wait "$alice";wait "$two"
../bard server one.json >restarted.log 2>&1 &
until_ok rpc 18400 readyz
until_ok cache '.sessions["alice/fix"].count==4 and .stale==false'
until_ok graph 18400 '.sessions["alice/fix"].count==4 and (.calls|length)==2'
echo 'Cold restart restored live lease'
for i in $(seq 1 65);do
 if cache '.sessions["alice/fix"].count==3 and .sessions["alice/fix"].retrieval=="http" and .stale==false'; then break;fi
 sleep 1
done
cache '.sessions["alice/fix"].retrieval=="http" and .stale==false'
until_ok cache '(.calls|length)==2 and ([.calls[].prior[]?]==["alice/fix"])'
file=$(../bard --socket bob.sock fetch alice/fix | jq -er .path)
grep -q failover "$file"
cache '.sessions["alice/fix"].metadata=={role:"owner",issue:"B-42",scope:"team",local:"yes"}'
echo 'Expired live lease fell back to persistent archive'

kill "$dbpid"
wait "$dbpid"
unready(){ ! rpc 18400 readyz >/dev/null; }
until_ok unready
rpc 18400 livez
until_ok cache '.stale==true'
../bard --socket bob.sock fetch alice/fix | jq -e .cached
start_database
until_ok rpc 18400 readyz
until_ok cache '.stale==false and .sessions["alice/fix"].retrieval=="http"'
echo 'MySQL outage, cached discovery and recovery passed'
