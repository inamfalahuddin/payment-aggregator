#!/usr/bin/env bash
# Memory leak, latency and spike check of the API and worker.
#
#   test/perf/perf_check.sh          spike test (load phase about 1 minute)
#   test/perf/perf_check.sh soak 15  constant load for 15 minutes, for slow leaks
#
# Runs a throwaway stack on an internal Docker network against the DOKU mock: no host
# ports, no internet, and the development containers and database are never touched.
# Environment: PEAK_VUS (150), KEEP=1 keeps artefacts, SKIP_RACE=1 skips go test -race.
# Exit code: 0 PASS or WARN, 1 FAIL, 2 the check itself could not run.
set -uo pipefail
cd "$(dirname "$0")/../.."

MODE=${1:-spike}; SOAK_MINUTES=${2:-10}; PEAK_VUS=${PEAK_VUS:-150}
[[ $MODE == spike || $MODE == soak ]] || { echo "usage: $0 [spike | soak MINUTES]" >&2; exit 2; }
[[ $SOAK_MINUTES =~ ^[0-9]+$ && $PEAK_VUS =~ ^[0-9]+$ ]] || { echo "minutes and PEAK_VUS must be numbers" >&2; exit 2; }
for t in docker jq openssl; do command -v $t >/dev/null || { echo "missing tool: $t" >&2; exit 2; }; done

ID=pa-perf-$$; OUT=/tmp/perf-check/$ID; K6=${K6_IMAGE:-grafana/k6:latest}
# Go runs in a container: go.mod needs 1.23 and -race needs gcc, whatever the host has.
# The pa-perf-gocache volume keeps modules and builds, so later runs are fast.
GO_IMAGE=${GO_IMAGE:-golang:1.23-bookworm}
# fasthttp drops idle workers after 10-20s and vendor connections close after 30s idle
# (provider.IdleConnTimeout). A shorter wait counts them as a leak.
SETTLE=35
MEM_LIMIT_MB=1024
mkdir -p "$OUT/keys"
STATS_PID=
cleanup() {
  [[ -n $STATS_PID ]] && kill "$STATS_PID" 2>/dev/null
  docker rm -fv $ID-{pg,redis,nats,doku,api,worker,k6,race} >/dev/null 2>&1
  docker network rm $ID >/dev/null 2>&1
  docker rmi $ID-{api,worker,tools,mock-doku} >/dev/null 2>&1
  if [[ ${KEEP:-0} == 1 ]]; then echo "Artefak: $OUT"; else rm -rf "$OUT"; rmdir /tmp/perf-check 2>/dev/null; fi
}
trap cleanup EXIT
trap 'exit 130' INT TERM
die() { echo "ERROR: $*" >&2; exit 2; }
say() { echo "[$(date +%T)] $*"; }

# --- 1. Preparation, in parallel. All of it ends before any load is measured. ---
say "build image, test -race, siapkan k6"
( for t in api worker tools mock-doku; do
    docker build -q -f deployments/Dockerfile --target $t -t $ID-$t . || exit 1
  done ) >"$OUT/build.log" 2>&1 & build=$!
( docker image inspect "$K6" || docker pull -q "$K6" ) >"$OUT/k6pull.log" 2>&1 & pull=$!
race_status=SKIP; race=
if [[ ${SKIP_RACE:-0} != 1 ]]; then
  docker run --rm --name $ID-race --cpus 6 -v "$PWD:/src:ro" -v pa-perf-gocache:/cache -w /src \
    -e GOMODCACHE=/cache/mod -e GOCACHE=/cache/build -e GOFLAGS=-buildvcs=false \
    "$GO_IMAGE" go test -race ./internal/... ./cmd/... >"$OUT/race.log" 2>&1 & race=$!
fi
wait $build || { tail -20 "$OUT/build.log" >&2; die "docker build failed"; }
wait $pull || die "cannot get $K6"
if [[ -n $race ]]; then
  if wait $race; then race_status=PASS
  elif grep -qE '^--- FAIL|^FAIL|DATA RACE' "$OUT/race.log"; then race_status=FAIL
  else tail -5 "$OUT/race.log" >&2; die "go test -race could not run"; fi
fi

# --- 2. Isolated stack ---
say "nyalakan stack terisolasi"
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$OUT/keys/doku_qris_private.pem" 2>/dev/null &&
  openssl pkey -in "$OUT/keys/doku_qris_private.pem" -pubout -out "$OUT/keys/doku_qris_public.pem" 2>/dev/null || die "cannot create mock keys"
chmod 644 "$OUT"/keys/*.pem
docker network create --internal $ID >/dev/null || die "cannot create network"
run() { local n=$1; shift; docker run -d --name $ID-$n --network $ID "$@" >/dev/null || die "cannot start $n"; }
run pg --network-alias postgres --memory 1g --cpus 2 -e POSTGRES_PASSWORD=x -e POSTGRES_DB=pa postgres:16-alpine -c max_connections=300
run redis --network-alias redis --memory 256m redis:7-alpine
run nats --network-alias nats --memory 256m nats:2.10-alpine -js
run doku --network-alias mock-doku --memory 512m -e MOCK_DOKU_ADDR=:8090 \
  -e MOCK_DOKU_PUBLIC_KEY_PATH=/keys/doku_qris_public.pem -v "$OUT/keys:/keys:ro" $ID-mock-doku

DSN='postgres://postgres:x@postgres:5432/pa?sslmode=disable'
cat >"$OUT/app.env" <<ENV
APP_ENV=development
HTTP_ADDR=:8080
PPROF_ADDR=0.0.0.0:6060
DB_PRIMARY_DSN=$DSN
DB_REPLICA_DSN=$DSN
REDIS_ADDR=redis:6379
NATS_URL=nats://nats:4222
AES_MASTER_KEY_HEX=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
VENDORS_ENABLED=doku_qris
VENDORS_DEFAULT=doku_qris
DOKU_QRIS_BASE_URL=http://mock-doku:8090
DOKU_QRIS_CLIENT_ID=MOCK-CLIENT
DOKU_QRIS_CLIENT_SECRET=mock-secret
DOKU_QRIS_MERCHANT_ID=MOCK-MERCHANT
DOKU_QRIS_TERMINAL_ID=TERM1
DOKU_QRIS_POSTAL_CODE=12345
DOKU_QRIS_PRIVATE_KEY_PATH=/etc/payment-aggregator/secrets/doku_qris_private.pem
ENV
for _ in $(seq 60); do docker exec $ID-pg pg_isready -h 127.0.0.1 -U postgres -d pa >/dev/null 2>&1 && break; sleep 0.5; done
docker run --rm --network $ID --env-file "$OUT/app.env" $ID-tools up >"$OUT/migrate.log" 2>&1 || { tail -5 "$OUT/migrate.log" >&2; die "migrate failed"; }
for t in api worker; do
  run $t --network-alias $t --memory ${MEM_LIMIT_MB}m --cpus 2 --env-file "$OUT/app.env" \
    -v "$OUT/keys:/etc/payment-aggregator/secrets:ro" $ID-$t
done

# Everything below talks to the stack from inside its network: it has no host ports.
net() { docker run --rm --network $ID --user "$(id -u):$(id -g)" -v "$OUT:/out" alpine:latest sh -c "$1"; }
net 'for i in $(seq 30); do wget -T 2 -qO- http://api:8080/readyz >/dev/null 2>&1 && exit 0; sleep 1; done; exit 1' ||
  { docker logs $ID-api 2>&1 | tail -5 >&2; die "api is not ready"; }
seed=$(docker run --rm --network $ID --env-file "$OUT/app.env" --entrypoint /usr/local/bin/seed $ID-tools) || die "seed failed"
API_KEY=$(awk '/API key/{print $NF}' <<<"$seed"); HMAC_SECRET=$(awk '/HMAC secret/{print $NF}' <<<"$seed")

load() {
  docker run --rm --name $ID-k6 --network $ID --cpus 3 --user "$(id -u):$(id -g)" \
    -e PHASE="$1" -e PEAK_VUS="$PEAK_VUS" -e SOAK_MINUTES="$SOAK_MINUTES" -e RUN_ID="$ID" \
    -e API_KEY="$API_KEY" -e HMAC_SECRET="$HMAC_SECRET" \
    -v "$PWD/test/perf:/scripts:ro" -v "$OUT:/out" "$K6" run --quiet --no-usage-report /scripts/spike.js >"$OUT/k6_$1.log" 2>&1
  [[ -s $OUT/k6_$1.json ]] || { tail -5 "$OUT/k6_$1.log" >&2; die "k6 $1 produced no summary"; }
}
# Two forced GCs: the first only moves sync.Pool contents to the victim cache.
snapshot() {
  net "P=http://api:6060/debug/pprof; wget -qO /dev/null \"\$P/heap?gc=1\" && wget -qO /out/heap_$1.pb.gz \"\$P/heap?gc=1\" &&
       wget -qO /out/heap_$1.txt \"\$P/heap?debug=1\" && wget -qO /out/goroutine_$1.txt \"\$P/goroutine?debug=1\"" || die "pprof snapshot $1 failed"
  docker stats --no-stream --format '{{.MemUsage}}' $ID-worker | awk '{print $1}' >"$OUT/worker_$1.txt"
}
heap_mb() { awk '/^# HeapAlloc = /{printf "%.1f", $4/1048576}' "$OUT/heap_$1.txt"; }
goroutines() { sed -n '1s/.*total //p' "$OUT/goroutine_$1.txt"; }
to_mb() { awk '/GiB/{printf "%.1f",$1*1024;next} /MiB/{printf "%.1f",$1;next} /KiB/{printf "%.1f",$1/1024;next} {printf "0"}'; }

# --- 3. Warm-up -> baseline -> load -> snapshot -> second cycle -> final snapshot ---
say "pemanasan"; load warmup; sleep $SETTLE; snapshot before
say "beban: $MODE"
docker stats --format '{{.MemUsage}}' $ID-api >"$OUT/api_mem.txt" 2>/dev/null & STATS_PID=$!
load "$MODE"
kill $STATS_PID 2>/dev/null; wait $STATS_PID 2>/dev/null; STATS_PID=
say "tunggu GC"; sleep $SETTLE; snapshot mid
say "siklus beban kedua"; load burst; sleep $SETTLE; snapshot after
metrics_code=$(net 'wget -S -qO /dev/null http://api:8080/metrics 2>&1 | awk "/HTTP\//{print \$2; exit}"')

# --- 4. Report ---
h0=$(heap_mb before); hm=$(heap_mb mid); h1=$(heap_mb after)
g0=$(goroutines before); gm=$(goroutines mid); g1=$(goroutines after)
w0=$(to_mb <"$OUT/worker_before.txt"); wm=$(to_mb <"$OUT/worker_mid.txt"); w1=$(to_mb <"$OUT/worker_after.txt")
peak=$(sed 's/\x1b\[[0-9;]*[A-Za-z]//g' "$OUT/api_mem.txt" | awk '{v=$1; m=v+0; if(v~/GiB/)m*=1024; if(v~/KiB/)m/=1024; if(m>p)p=m} END{printf "%.0f",p}')
oom=$(docker inspect -f '{{.State.OOMKilled}} {{.State.Running}}' $ID-api $ID-worker | sort -u | tr '\n' ' ')
read -r reqs rps fail p50 p95 p99 max < <(jq -r '[.reqs,.rps,.fail_rate,.p50_ms,.p95_ms,.p99_ms,.max_ms]|@tsv' "$OUT/k6_$MODE.json")
[[ -n $h0 && -n $hm && -n $h1 && -n $g0 && -n $gm && -n $g1 && -n $p99 ]] || die "incomplete measurements"

# grow BASELINE CYCLE1 CYCLE2 FLOOR: a leak grows in every cycle, so FAIL needs growth in both.
# Growth that stops after cycle 1 is a pool or buffer: WARN. Below FLOOR (MB) it is noise.
grow() { awk -v a="$1" -v m="$2" -v b="$3" -v f="$4" 'BEGIN{d=b-a; p=(a>0?d/a*100:0); q=(m>0?(b-m)/m*100:0)
  s=(p<10||d<f)?"PASS":((p>20&&q>=5&&m>a)?"FAIL":"WARN"); printf "%+.0f%% %s",p,s}'; }
band() { awk -v v="$1" -v w="$2" -v f="$3" 'BEGIN{print v<w?"PASS":(v<f?"WARN":"FAIL")}'; }
read -r hp hs <<<"$(grow "$h0" "$hm" "$h1" 3)"; read -r wp ws <<<"$(grow "$w0" "$wm" "$w1" 5)"
gs=$(awk -v a="$g0" -v m="$gm" -v b="$g1" 'BEGIN{d=b-a; s="WARN"; if(d<=10+a*.1)s="PASS"; else if(d>20+a*.5&&b>m)s="FAIL"; print s}')
fp=$(awk -v f="$fail" 'BEGIN{printf "%.2f",f*100}'); fs=$(band "$fp" 0.5 1)
l95=$(band "$p95" 300 300); l99=$(band "$p99" 800 800)
ratio=$(awk -v a="$p99" -v b="$p95" 'BEGIN{printf "%.1f",(b>0?a/b:0)}'); rs=$(band "$ratio" 3 5)
ms=$(band "$peak" $((MEM_LIMIT_MB*70/100)) $((MEM_LIMIT_MB*90/100))); [[ $peak == 0 ]] && ms=WARN
[[ $oom == "false true " ]] && os=PASS || os=FAIL
[[ $metrics_code == 200 ]] && mcs=PASS || mcs=FAIL
f1() { printf '%.1f' "$1"; }

{
echo; echo "## Ringkasan Analisa Performa"
echo "- **Service:** API + worker, mock DOKU, stack terisolasi (API 2 CPU / ${MEM_LIMIT_MB} MB)"
echo "- **Beban:** $MODE, $reqs request, rata-rata $(f1 "$rps") RPS, puncak $([[ $MODE == spike ]] && echo "$PEAK_VUS" || echo 20) VU"
echo
echo "| Metrik | Baseline | Setelah beban | Setelah siklus 2 | Batas | Status |"
echo "| :--- | :--- | :--- | :--- | :--- | :--- |"
echo "| Heap API setelah GC | $h0 MB | $hm MB | $h1 MB ($hp) | < +10% atau < 3 MB | $hs |"
echo "| Goroutine API | $g0 | $gm | $g1 | ± baseline | $gs |"
echo "| RAM worker | $w0 MB | $wm MB | $w1 MB ($wp) | < +10% atau < 5 MB | $ws |"
echo "| RAM puncak API | - | $peak MB | - | < 70% dari $MEM_LIMIT_MB MB | $ms |"
echo "| OOM / container mati | - | $([[ $os == PASS ]] && echo tidak || echo ya) | - | tidak | $os |"
echo "| Latency p50 / max | - | $(f1 "$p50") / $(f1 "$max") ms | - | - | - |"
echo "| Latency p95 | - | $(f1 "$p95") ms | - | < 300 ms | $l95 |"
echo "| Latency p99 | - | $(f1 "$p99") ms | - | < 800 ms | $l99 |"
echo "| Rasio p99 / p95 | - | ${ratio}x | - | < 3x | $rs |"
echo "| Error rate | - | $fp % | - | < 0.5% | $fs |"
echo "| /metrics setelah beban | - | - | HTTP ${metrics_code:-?} | 200 | $mcs |"
echo "| go test -race | - | - | - | lolos | $race_status |"
} | tee "$OUT/report.md"
if [[ $hs != PASS ]]; then
  echo; echo "### Kenaikan heap terbesar"
  docker run --rm --network none -v "$OUT:/out:ro" "$GO_IMAGE" go tool pprof -top -nodecount=15 -inuse_space \
    -base /out/heap_before.pb.gz /out/heap_after.pb.gz 2>/dev/null | tail -n +4
fi
if [[ $race_status == FAIL ]]; then
  echo; echo "### go test -race"; grep -E '^(--- FAIL|FAIL|WARNING: DATA RACE|panic:|go: )|cannot|error' "$OUT/race.log" | sort | uniq -c | head -15
fi
echo
if grep -q '| FAIL |$' "$OUT/report.md"; then echo "HASIL: FAIL"; exit 1; fi
if grep -q '| WARN |$' "$OUT/report.md"; then echo "HASIL: WARN"; else echo "HASIL: PASS"; fi
