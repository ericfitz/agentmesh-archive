#!/usr/bin/env bash
# Builds the Docker image and proves its claims: the exit codes of a bad configuration, the version, the non-root
# user, a deployment that agentmesh-deploy starts from it (the root CA, the intermediate and the sibling Postgres are
# the deployment's own first start), the four key provider backends, a read-only serving container and its drain, the
# bootstrap path. The image holds agentmesh-server only; agentmesh-deploy is built on the host (ADR 0030 Decisions 6
# to 8). Not part of make verify (make docker-smoke).
# State: everything of a run is named for its pid (containers agentmesh-smoke-<pid>*, the deployment smoke-<pid> and
# its compose project agentmesh-deploy-smoke-<pid>, the directory $TMPDIR/agentmesh-smoke-<pid>), so overlapping runs
# do not touch each other. The exit trap removes them (down -purge); a SIGKILLed run leaves them, and the next run
# removes those of every pid that is no longer a process before it starts.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
NAME="${DOCKER_SMOKE_NAME:-agentmesh-smoke-$$}"
IMAGE="agentmesh-server:smoke"
DEP="smoke-$$"
PROJECT="agentmesh-deploy-$DEP"
TMP="${TMPDIR:-/tmp}"
TMP="${TMP%/}"
WORK="$TMP/agentmesh-smoke-$$"
CFG="$WORK/config"
TOOLS="$WORK/tools"
STATE="$CFG/deploy/$DEP"
command -v go >/dev/null || { echo "docker-smoke: FAIL: go is not installed: agentmesh-deploy is built on the host because the image holds only agentmesh-server (ADR 0030 Decision 7)" >&2; exit 1; }
command -v docker >/dev/null || { echo "docker-smoke: FAIL: docker is not installed or not on PATH" >&2; exit 1; }
command -v perl >/dev/null || { echo "docker-smoke: FAIL: perl is not installed: it picks a free port" >&2; exit 1; }
# The deployment must not pick up the caller's Postgres.
unset AGENTMESH_DEPLOY_POSTGRES

deploy() { AGENTMESH_CONFIG_DIR="$CFG" "$TOOLS/agentmesh-deploy" "$@"; }

cleanup() {
  docker rm -f -v "$NAME-nocfg" "$NAME-nolisten" "$NAME-ro" >/dev/null 2>&1 || true
  if [ -x "$TOOLS/agentmesh-deploy" ] && [ -d "$STATE" ]; then
    printf 'yes\n' | deploy down -name "$DEP" -purge >/dev/null 2>&1 || true
  fi
  docker compose -p "$PROJECT" down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# sweep_dead removes what a run that no longer exists left: its compose project, its containers, its directory.
sweep_dead() {
  local cname project pid
  # Containers first: the read-only container holds the deployment's trust volume, which the project removal needs free.
  while read -r cname; do
    pid="${cname#agentmesh-smoke-}"
    pid="${pid%%-*}"
    if ! ps -p "$pid" >/dev/null 2>&1; then docker rm -f -v "$cname" >/dev/null 2>&1 || true; fi
  done < <(docker ps -a --format '{{.Names}}' | grep -E '^agentmesh-smoke-[0-9]+-' || true)
  while read -r project; do
    pid="${project#agentmesh-deploy-smoke-}"
    case "$pid" in '' | *[!0-9]*) continue ;; esac
    if ! ps -p "$pid" >/dev/null 2>&1; then
      echo "docker-smoke: removing the leftovers of the dead run $pid"
      docker compose -p "$project" down -v --remove-orphans >/dev/null 2>&1 || true
      rm -rf "$TMP/agentmesh-smoke-$pid"
    fi
  done < <(docker compose ls -a -q 2>/dev/null | grep -E '^agentmesh-deploy-smoke-[0-9]+$' || true)
}
sweep_dead
mkdir -p "$TOOLS" "$CFG"
chmod 700 "$WORK"

fail() { echo "docker-smoke: FAIL: $*" >&2; exit 1; }

# expect_exit NAME CODE TEXT ARGS...: run detached (no --rm: an exited --rm container cannot be inspected), wait up to
# 10 s for it to exit, then check the exit code and that its log contains TEXT.
expect_exit() {
  local name="$1" code="$2" text="$3"
  shift 3
  docker run -d --name "$name" "$@" >/dev/null
  local status=""
  for _ in $(seq 1 10); do
    sleep 1
    status="$(docker inspect --format '{{.State.Status}}' "$name")"
    if [ "$status" = exited ]; then break; fi
  done
  if [ "$status" != exited ]; then
    docker rm -f -v "$name" >/dev/null 2>&1 || true
    fail "$name did not exit within 10 s"
  fi
  local got logs
  got="$(docker inspect --format '{{.State.ExitCode}}' "$name")"
  logs="$(docker logs "$name" 2>&1)"
  docker rm -f -v "$name" >/dev/null
  [ "$got" = "$code" ] || fail "$name exited $got, want $code; log: $logs"
  case "$logs" in
    *"$text"*) ;;
    *) fail "$name log lacks \"$text\"; log: $logs" ;;
  esac
  case "$logs" in
    *'://none'*) fail "$name log quotes the key URI; log: $logs" ;;
  esac
}

echo "step 1: docker build"
docker build -q -t "$IMAGE" --build-arg VERSION=smoke "$ROOT" >/dev/null
(cd "$ROOT" && CGO_ENABLED=0 go build -trimpath -o "$TOOLS/agentmesh-deploy" ./cmd/agentmesh-deploy)

echo "step 2: no configuration exits 2"
expect_exit "$NAME-nocfg" 2 'exactly one of sqlite or postgres is required' "$IMAGE"
echo "step 2b: a store without listen exits 2"
expect_exit "$NAME-nolisten" 2 'listen is required' -e AGENTMESH_SERVER_SQLITE=/data/agentmesh.db "$IMAGE"
echo "step 2c: the word server is refused"
expect_exit "$NAME-nocfg" 2 'unexpected argument "server"' "$IMAGE" server -listen 0.0.0.0:8420

echo "step 3: version"
got="$(docker run --rm --entrypoint /agentmesh-server "$IMAGE" version)"
[ "$got" = smoke ] || fail "version printed \"$got\", want smoke"
echo "step 3b: the image does not hold the client binary"
if docker run --rm --entrypoint /agentmesh "$IMAGE" version >/dev/null 2>&1; then fail "the image still holds the client binary"; fi

echo "step 4: non-root user"
got="$(docker inspect --format '{{.Config.User}}' "$IMAGE")"
[ "$got" = nonroot ] || fail "image user is \"$got\", want nonroot"

echo "step 4b: agentmesh-deploy up: the root, the intermediate, the sibling Postgres and the server, from this image"
# The first start of the deployment is the CA bootstrap (ADR 0019 section 7, ADR 0030 Decision 7): the root, the
# request, the signature and the installation all happen inside up. Nothing here prints the env file or the
# deployment record: both hold secrets.
dport="$(perl -MIO::Socket::INET -e '$s = IO::Socket::INET->new(Listen => 1, LocalAddr => "127.0.0.1", LocalPort => 0, Proto => "tcp") or die "no free port\\n"; print $s->sockport')"
[ -n "$dport" ] || fail "no free port"
deploy up -name "$DEP" -port "$dport" -image "$IMAGE" >/dev/null || fail "agentmesh-deploy up failed (state: $STATE)"
[ -f "$STATE/server.env" ] || fail "up left no server.env in $STATE"
# docker run --env-file keeps the single quotes of server.env that compose strips: a copy without them, mode 0600.
RUNENV="$WORK/run.env"
(umask 077 && sed -E "s/^([A-Z0-9_]+)='(.*)'\$/\\1=\\2/" "$STATE/server.env" >"$RUNENV")
NETWORK="${PROJECT}_default"
TRUSTVOL="${PROJECT}_trust"
docker network inspect "$NETWORK" >/dev/null 2>&1 || fail "the deployment's network $NETWORK does not exist"
docker volume inspect "$TRUSTVOL" >/dev/null 2>&1 || fail "the deployment's trust volume $TRUSTVOL does not exist"

echo "step 4c: every key provider backend is in the image"
# The image carries all four backends (BUILD_TAGS in the Dockerfile; open note signing-keys 1); an untagged binary
# answers every scheme with "not in this build". With the placeholder URI "<scheme>://none" the three URI-checking
# backends refuse it as a configuration error (exit 2); hashivault does too, because New checks its environment
# (VAULT_ADDR, VAULT_TOKEN), which the container leaves unset. The start checks the root first, so the container
# mounts the deployment's trust volume and joins its network, and the env file's key file is cleared (the file and
# the URI are exclusive). No key service is needed. The log must carry the backend's own text; expect_exit also
# fails when the log quotes the URI ("://none").
for spec in awskms:2:'agentmesh-server: awskms:' gcpkms:2:'agentmesh-server: gcpkms:' azurekms:2:'agentmesh-server: azurekms:' \
  hashivault:2:'agentmesh-server: hashivault:'; do
  scheme="${spec%%:*}"
  rest="${spec#*:}"
  want="${rest%%:*}"
  text="${rest#*:}"
  expect_exit "$NAME-nolisten" "$want" "$text" --network "$NETWORK" -v "$TRUSTVOL:/trust" --env-file "$RUNENV" \
    -e AGENTMESH_SERVER_INTERMEDIATE_KEY_FILE= -e "AGENTMESH_SERVER_INTERMEDIATE_KEY_URI=$scheme://none" "$IMAGE"
done

echo "step 5: serving container (read-only root filesystem: docs/ops/deploy.md, Kubernetes)"
# A second replica on the deployment's database, root and intermediate, with --read-only.
docker run -d --name "$NAME-ro" --read-only --network "$NETWORK" -p 127.0.0.1::"$dport" -v "$TRUSTVOL:/trust" \
  --env-file "$RUNENV" "$IMAGE" >/dev/null
roport="$(docker port "$NAME-ro" "$dport/tcp" | head -n 1 | sed 's/.*://')"
[ -n "$roport" ] || fail "no published port for $NAME-ro"
body=""
for _ in $(seq 1 20); do
  if body="$(curl -fsS "http://127.0.0.1:$roport/v1/discover" 2>/dev/null)"; then break; fi
  body=""
  sleep 1
done
[ -n "$body" ] || fail "/v1/discover of the read-only container did not answer within 20 s; log: $(docker logs "$NAME-ro" 2>&1)"
case "$body" in
  *'"long_poll"'*) ;;
  *) fail "/v1/discover of the read-only container lacks \"long_poll\": $body" ;;
esac

echo "step 5b: GET /v1/health answers the probe tier (the deployment)"
port="$dport"
hbody=""
for _ in $(seq 1 20); do
  if hbody="$(curl -fsS "http://127.0.0.1:$port/v1/health" 2>/dev/null)"; then break; fi
  hbody=""
  sleep 1
done
[ -n "$hbody" ] || fail "/v1/health did not answer 200; log: $(deploy logs -name "$DEP" -n 50 server 2>&1)"
case "$hbody" in
  *'"tier":"probe"'*) ;;
  *) fail "/v1/health lacks \"tier\":\"probe\": $hbody" ;;
esac
case "$hbody" in
  *'"status":"ok"'*) ;;
  *) fail "/v1/health lacks \"status\":\"ok\": $hbody" ;;
esac

echo "step 5c: a rejected bearer on /v1/health is a 401"
code="$(curl -sS -o /dev/null -w '%{http_code}' -H 'Authorization: Bearer bad' "http://127.0.0.1:$port/v1/health")"
[ "$code" = 401 ] || fail "/v1/health with a bad bearer: want 401, got $code"

echo "step 6: register with an empty body is a 400 problem"
hdr="$(curl -sS -o /dev/null -D - -X POST "http://127.0.0.1:$port/v1/auth/register" | tr -d '\r')"
case "$hdr" in
  "HTTP/"*" 400"*) ;;
  *) fail "register with an empty body: want 400, got: $hdr" ;;
esac
case "$(printf '%s' "$hdr" | tr '[:upper:]' '[:lower:]')" in
  *'content-type: application/problem+json'*) ;;
  *) fail "register with an empty body: not problem+json: $hdr" ;;
esac

echo "step 7: bootstrap through agentmesh-deploy admin"
got="$(deploy admin -name "$DEP" create-identity pat 2>&1)" || fail "create-identity failed: $got"
case "$got" in *'pat created'*) ;; *) fail "create-identity printed: $got" ;; esac
got="$(deploy admin -name "$DEP" admins add -identity pat 2>&1)" || fail "admins add failed: $got"
case "$got" in *added*) ;; *) fail "admins add printed: $got" ;; esac

echo "step 8: startup log"
logs="$(deploy logs -name "$DEP" -n 200 server 2>&1)" || fail "agentmesh-deploy logs failed: $logs"
case "$logs" in
  # the server logs the resolved listener address ([::]:PORT for 0.0.0.0:PORT), so match the mode and the store
  *'(postgres, registration open'*) ;;
  *) fail "log lacks the listening line with '(postgres, registration open': $logs" ;;
esac
case "$logs" in *', leaf '*) ;; *) fail "the listening line lacks ', leaf ': $logs" ;; esac
case "$logs" in *'generated signing key'* | *'adopted signing key'*) fail "log has a retired signing key line: $logs" ;; esac

echo "step 8b: SIGTERM drains: health 503 first, discover still 200, exit 0 within the default delay and timeout"
# The default shutdown_delay_seconds is 5 and shutdown_timeout_seconds 20 (docs/ops/configuration.md, "Shutdown").
# The read-only container drains; the deployment's server stays up for the exit trap.
docker kill --signal TERM "$NAME-ro" >/dev/null
drain_start="$(date +%s)"
hcode=""
for _ in $(seq 1 30); do
  hcode="$(curl -sS -o "$WORK/drain-health.json" -w '%{http_code}' "http://127.0.0.1:$roport/v1/health" 2>/dev/null || true)"
  if [ "$hcode" = 503 ]; then break; fi
  sleep 0.1
done
[ "$hcode" = 503 ] || fail "/v1/health after SIGTERM: want 503, got ${hcode:-no answer}; log: $(docker logs "$NAME-ro" 2>&1)"
grep -q '"detail":"shutting down"' "$WORK/drain-health.json" || fail "draining health body: $(cat "$WORK/drain-health.json")"
grep -q '"retryable":true' "$WORK/drain-health.json" || fail "draining health is not retryable: $(cat "$WORK/drain-health.json")"
code="$(curl -sS -o /dev/null -w '%{http_code}' "http://127.0.0.1:$roport/v1/discover" 2>/dev/null || true)"
[ "$code" = 200 ] || fail "/v1/discover during the delay: want 200, got ${code:-no answer}"
status=""
for _ in $(seq 1 40); do
  status="$(docker inspect --format '{{.State.Status}}' "$NAME-ro")"
  if [ "$status" = exited ]; then break; fi
  sleep 1
done
[ "$status" = exited ] || fail "the container did not exit within 40 s of SIGTERM"
got="$(docker inspect --format '{{.State.ExitCode}}' "$NAME-ro")"
[ "$got" = 0 ] || fail "the drained container exited $got, want 0; log: $(docker logs "$NAME-ro" 2>&1)"
elapsed=$(($(date +%s) - drain_start))
[ "$elapsed" -ge 4 ] || fail "the container exited ${elapsed}s after SIGTERM, before the 5 s delay"
[ "$elapsed" -le 25 ] || fail "the drain took ${elapsed}s, more than the default delay plus timeout"

echo "step 9: compose example validates; its .env is neither committed nor in the build context"
git -C "$ROOT" check-ignore -q deploy/.env || fail "deploy/.env is not git-ignored"
grep -qxF '**/.env' "$ROOT/.dockerignore" || fail ".dockerignore does not exclude **/.env"
docker compose -f "$ROOT/deploy/docker-compose.yml" --env-file "$ROOT/deploy/example.env" config >/dev/null

echo "docker-smoke: ok"
