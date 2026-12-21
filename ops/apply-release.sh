#!/bin/sh
# Run as root with an already staged release and the existing PM2 app name.
set -eu
rel=$(cd "$1" && pwd)
name=$2
config=$3
expected=$4
cd "$rel"
echo "$expected  gatekeeper.go1" | sha256sum -c -
test -f .env
test ! -e previous.config.json
pm() { sudo -u appsvc env HOME=/var/lib/appsvc PM2_HOME=/var/lib/appsvc/.pm2 /usr/local/bin/pm2 "$@"; }
run() { sudo -u appsvc env HOME=/var/lib/appsvc ./gatekeeper "$@"; }
install -m 755 gatekeeper.go1 gatekeeper.next
mv gatekeeper.next gatekeeper
run check
port=$(sed -n 's/^WEBHOOK_PORT=//p' .env | tr -d '"\r')
test -n "$port"
node - "$config" "$name" "$rel" <<'JS'
const fs = require('node:fs')
const [config,name,cwd]=process.argv.slice(2)
const apps=JSON.parse(fs.readFileSync(config)).apps.filter(a=>a.name===name)
if(apps.length!==1||!cwd.startsWith(apps[0].cwd+'/releases/')) throw Error("wrong PM2 app")
fs.writeFileSync('previous.config.json',JSON.stringify({apps},null,2))
const app={...apps[0],script:cwd+'/gatekeeper',args:[],cwd,interpreter:'none',instances:1,exec_mode:'fork',kill_timeout:15000}
fs.writeFileSync('ecosystem.config.json',JSON.stringify({apps:[app]},null,2))
JS
pm describe "$name" >/dev/null
rollback(){
 trap - EXIT HUP TERM INT
 pm delete "$name" >/dev/null 2>&1 || true
 pm start "$rel/previous.config.json" --only "$name" >/dev/null
 pm save >/dev/null
 echo "Restored prior process" >&2
 exit 1
}
pm stop "$name" >/dev/null
trap rollback EXIT HUP INT TERM
run backup "$rel/snapshot"
run check
pm delete "$name" >/dev/null
pm start "$rel/ecosystem.config.json" --only "$name" >/dev/null
ready=0
for attempt in 1 2 3 4 5 6 7 8 9 10; do
 sleep 2
 pid=$(pm pid "$name")
 if test "$(readlink "/proc/$pid/exe")" = "$rel/gatekeeper" && curl -fsS --max-time 3 "http://127.0.0.1:$port/guard/verify" | grep -q '<title>XM Gatekeeper</title>'; then
   sleep 3
   if test "$(pm pid "$name")" = "$pid"; then ready=1; break; fi
 fi
done
test "$ready" = 1
node --env-file=.env --input-type=module <<'JS'
const {BOT_TOKEN,WEBHOOK_URL,WEBHOOK_PORT,CAP_PUBLIC_URL}=process.env
try{
 const {result}=await (await fetch('https://api.telegram.org/bot'+BOT_TOKEN+'/getWebhookInfo',{signal:AbortSignal.timeout(8000)})).json()
 if(result?.url!==WEBHOOK_URL)process.exit(1)
 console.log("Webhook matched, pending",result.pending_update_count)
 const base='http://127.0.0.1:'+WEBHOOK_PORT
 const hook=await fetch(base+new URL(WEBHOOK_URL).pathname,{method:'POST',body:'{}'})
 if(hook.status!==403)process.exit(1)
 for(const path of ['', '/widget.js','/emblem-0.png','/emblem-1.png','/pako.js','/hashwx.wasm']){
   const res=await fetch(base+new URL(CAP_PUBLIC_URL).pathname+path)
   if(!res.ok||(await res.arrayBuffer()).byteLength<100)process.exit(1)
 }
 console.log('Cap assets and webhook authentication passed')
}catch{console.error('Webhook or Cap health check failed');process.exit(1)}
JS
pm save >/dev/null
trap - EXIT HUP TERM INT
echo "Verified $name pid=$pid"
