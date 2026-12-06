# Deploying agentmesh-server

All settings are in `configuration.md`; admin commands are in `admin-bootstrap.md`. The server runs from its container image over Postgres; there is no server in the release archives and no other database engine (ADR 0030).

## 1. One host: a local deployment

`agentmesh-deploy` runs a deployment of the server in Docker on one host (ADR 0030 Decisions 7, 8, 11, 14 and 15; `agentmesh-deploy help` and `up -h` are its guide). It needs Docker and the server image.

```sh
make docker-image && make build-deploy
./agentmesh-deploy up -image agentmesh-server:local
```

`up` creates the root (offline material in the deployment's state directory), signs the installation's intermediate certificate, starts the server and a sibling Postgres through `docker compose`, installs the intermediate certificate, and writes the `default` profile that the clients use (`http://localhost:8420`, the root pinned). It prints the URL and the root thumbprint. Its options are `-name N` (the deployment, default `default`), `-port N` (default 8420), `-listen ADDR` (one IP address, default `127.0.0.1`), `-image REF`, `-postgres DSN` (use an existing Postgres instead of the sibling; or the environment variable `AGENTMESH_DEPLOY_POSTGRES`, which keeps the password off the command line), `-human EMAIL` (also starts Dex for the browser sign-in and creates that human), `-dex-port N`, `-wait D` and `-set name=value` (any server setting, repeatable). `up` is sticky: a flag not given keeps the last `up`'s value, so a plain second `up` changes nothing.

```sh
./agentmesh-deploy status                 # the deployment, and whether it answers (exit 1 when it does not)
./agentmesh-deploy logs -n 50 server      # server, postgres or dex; -follow streams
./agentmesh-deploy admin admins list      # an agentmesh-server admin command in the server container
./agentmesh-deploy down                   # stop; keeps the volumes and the trust material
./agentmesh-deploy down -purge            # remove them too, after an exact "yes" on standard input
```

State is `<config dir>/deploy/<name>/` (`deployment.json` holds every option, secrets included, owner-only); an overlapping command waits on the deployment's lock. A missing root of a recorded deployment is refused, never regenerated, and `up` never rewrites a root pin: on a mismatch it names the `root_thumbprint` member to change.

A `-listen` that is not loopback gets registration `enrollment` unless `-set registration=open` is given (Decision 15); on loopback registration defaults to `open` (Decision 20): an agent claims any free name with an unauthenticated `register`. The same default applies to a server started by hand: any other address defaults to `enrollment` (Decision 58, 72), and `-registration open|enrollment` overrides either.

On start the server logs a record with the message `agentmesh server listening on ...` (attributes `address`, `engine`, `registration`, `issuer`, `leaf`, `leaf_not_after`) with the engine, registration mode, issuer and the thumbprint and expiry of the leaf certificate it just made. SIGINT or SIGTERM starts a shutdown: `GET /v1/health` answers 503 for `shutdown_delay_seconds` (default 5), then the listener closes and in-flight requests get up to `shutdown_timeout_seconds` (default 20); a clean shutdown exits 0, a second signal exits 1 at once (`configuration.md`, "Shutdown"). Log records are JSON lines on standard output (or in `log_file`); see "Logging" in `configuration.md`.

A server started by hand (`agentmesh-server`, in a container of the image, section 2) has no default port: `listen` is required, and the server exits 2 with `listen is required` without it. The same goes for `postgres` (`postgres is required`) and the trust settings: without `root_certificate_file`, `installation_name` or one of `intermediate_key_file` and `intermediate_key_uri` it exits 2 and names the missing setting. A `listen` can also be a `unix:<path>` socket, created mode 0600.

Set `issuer` on every server that is not local. When it is unset the issuer is `http://<bound address>`, so a server bound to `0.0.0.0` tells clients `http://0.0.0.0:<port>`, and the server prints a notice saying so. Behind a TLS proxy set it to the public `https` URL (no path, no trailing slash).

## 2. The Docker image

```sh
make docker-image          # docker build -t agentmesh-server:local .
docker build --build-arg VERSION=2.0.0 -t agentmesh-server:2.0.0 .
```

`make docker-image` builds with `VERSION=dev`; give a release build its version with `--build-arg VERSION=...` and use the tag as the version (the value is what `agentmesh-server version` and `server_version` in `GET /v1/discover` report). The image is a static binary on a Chainguard `static` base (built with Chainguard `go`), entrypoint `/agentmesh-server`, runs as `nonroot` (uid and gid 65532), holds an empty `/trust` owned by 65532 (so a new named volume there is writable) and has no shell. It declares no data volume: the data is in Postgres.

```sh
docker run -d --name agentmesh --user "$(id -u):$(id -g)" -p 127.0.0.1:8420:8420 -v "$PWD/ca:/ca:ro" \
  -e AGENTMESH_SERVER_LISTEN=0.0.0.0:8420 \
  -e AGENTMESH_SERVER_POSTGRES="$DSN" \
  -e AGENTMESH_SERVER_ISSUER=https://agentmesh.example.com \
  -e AGENTMESH_SERVER_ROOT_CERTIFICATE_FILE=/ca/root.pem \
  -e AGENTMESH_SERVER_INTERMEDIATE_KEY_FILE=/ca/intermediate.key \
  -e AGENTMESH_SERVER_INSTALLATION_NAME=example-prod \
  agentmesh-server:local
```

A container listens on `0.0.0.0`, which is not local, so registration defaults to `enrollment`; the `-registration` flag, passed as the container command, is the override (`agentmesh-server:local -registration open`). The intermediate key file is mode 0600 and the server refuses a key file other accounts can read, so the container's user must be the file's owner: this example runs the container as the user that made `ca/` (`--user`, as `deploy/docker-compose.yml` does with `AGENTMESH_UID` and `AGENTMESH_GID`). Without `--user` the container runs as uid 65532: give the key file to it (`chown 65532:65532 ca/intermediate.key`). The CA files are only read, so they can be mounted read-only (`:ro`, as above). `$DSN` stands for the Postgres DSN, which holds a password: pass it from a secret store or an environment file rather than typing it. The container exits 2 with a message when no `postgres`, no `listen` or no trust setting is configured.

`docker stop` waits 10 seconds by default before killing, and a drain at the defaults takes up to 5 s of delay plus up to 20 s of drain timeout (`configuration.md`, "Shutdown"); pass `--time 30` (compose: `stop_grace_period: 30s`), which is delay + timeout + 5, so the server is never killed mid-drain.

### The certificates

The server signs its bearer tokens with a leaf certificate: an Ed25519 key that each server process makes in memory at start and renews at W/2 (`leaf_validity_hours`, default 168 hours). The leaf is signed by the installation's intermediate key, which the root certificate vouches for. The database holds only certificates and revocation lists, no private key, so a backup holds none either (`backup.md`). `signing-keys.md` explains the hierarchy, the commands and the failure states; what a deployment needs is:

- **The root.** `ca init` makes a root, `root.pem` and `root.key`; the root's directory stays offline and only `root.pem` goes to the servers (`root_certificate_file`; every replica needs the same content). With your own CA, see "A root from an outside CA" in `signing-keys.md`.
- **The intermediate key, once per installation, shared by every replica.** Either a PEM file (`intermediate_key_file`: PKCS#8, mode 0600 or owner-only), delivered to every replica as a mounted secret, or a key in a key service (`intermediate_key_uri`). `agentmesh-server admin ca csr` creates the file when it is missing and prints the signing request; `ca sign` (or your CA) issues the certificate; `agentmesh-server admin ca install` stores it in the database, where every replica finds it. Run the four commands from the first start once, before the first server starts (`signing-keys.md`, "A first start"; `deploy/docker-compose.yml` has the same steps for the compose stack).
- **The name.** `installation_name` is the intermediate certificate's subject common name; every replica uses the same name, and each installation under one root needs a name of its own.
- **Renewing the intermediate certificate before it expires.** The root tool's certificates last 365 days. Health is `degraded` once fewer than 30 days remain (`health.md`). Renew with `ca csr`, `ca sign` and `ca install` for the same key; no restart is needed.
- An external key needs a binary built with the backend's tag: `-tags awskms` for AWS KMS, `-tags gcpkms` for Google Cloud KMS, `-tags azurekms` for Azure Key Vault, `-tags hashivault` for HashiCorp Vault transit or OpenBao (`signing-keys.md`); the Docker image of this repository is built with all four tags (`ARG BUILD_TAGS` in its `Dockerfile`, `awskms,gcpkms,azurekms,hashivault`), so every backend works there without a rebuild; the release archives (the brew, scoop and winget installs) carry none, so build from source with `-tags` for a binary that needs one.
- The server refuses to start (exit 2, naming `agentmesh-server admin ca csr` and `ca install`) when the database holds no intermediate certificate for the configured key that the pinned root signed and that carries this installation's name; when that certificate has expired or its key is revoked; and when the root has expired or is not yet valid. It exits 1 when a key service does not answer while the first leaf is signed.
- Every start issues a fresh leaf, and the previous process's leaf stays valid until it expires or is revoked. Replicas start independently and each has a leaf of its own; a bearer one replica mints is accepted by the others through the leaf's row and the shared intermediate. Each replica reloads the trust material at least every 30 seconds.
- Forced renewal and revocation (`signing-keys.md`): `agentmesh signing-keys rotate` (an administrator signed in as a human, through the profile's `oidc` setting; an agent's bearer is refused) or `agentmesh-server admin signing-key rotate` revokes every unexpired leaf, and `ca revoke` with `ca install-crl` revokes an intermediate.

## 3. Postgres and two replicas

`deploy/docker-compose.yml` runs Chainguard Postgres 18 (`cgr.dev/chainguard/postgres`, pinned by digest) and two replicas of the image, `agentmesh-a` (127.0.0.1:8420) and `agentmesh-b` (127.0.0.1:8421).

```sh
cp deploy/example.env deploy/.env      # deploy/.env is git-ignored; set POSTGRES_PASSWORD and AGENTMESH_ISSUER
docker compose -f deploy/docker-compose.yml up -d
```

Both replicas start with `registration enrollment`, each printing its own leaf thumbprint, and `GET /v1/discover` answers on both ports.

What replicas must share:

- the database: it holds the data, the intermediate certificates, the leaf certificates and CRLs and the single-use record of client assertions, so a token endpoint on any replica refuses an assertion another replica accepted;
- `issuer`: identical on every replica;
- the trust settings: the same root certificate (the same content, not the same path), the same `installation_name` and the same intermediate key (the same file delivered to every replica, or the same key service key). Nothing else is shared: each replica makes its own leaf;
- `postgres_budget_mib`, `idle_window_hours` and `cleanup_free_percent`, which must be equal on every replica: the replica that holds the maintenance lock runs the budget backstop with its own values, so a replica with a smaller budget would delete what the others keep, and every replica reports the tier from its own `cleanup_free_percent` (`configuration.md`, "Retention and the budget backstop");
- the Slack bridge settings, when it is used: the files named by `slack_app_token_file` and `slack_bot_token_file` must exist on every replica (any replica may serve a `bridges` call or archive a bridge), and `slack_archive_after_done_hours`, `slack_max_message_chars`, `slack_canvas_enabled` and `slack_canvas_coalesce_seconds` should match (only the lock holder publishes the scope canvas). One replica at a time runs the Socket Mode connection, under the `slack-bridge` lock; if its host vanishes without closing the database connection, Postgres can keep that lock (and a `bridges create` lock) until the server notices the dead connection, so the TCP keepalive settings below bound the wait. See [slack-bridge.md](slack-bridge.md).

They need no session affinity: any replica serves any request.

Postgres requirements and sizing: Postgres 12 or later (the size columns the budget measure sums are generated columns). The budget bounds the logical size of the data, not the disk: deleted rows leave dead tuples until autovacuum reclaims them, and autovacuum reuses that space rather than returning it to the filesystem, so the disk stays near its high-water mark. Size the disk from `storage.disk_ratio` in `GET /v1/health` (administrator tier; `disk_bytes` divided by `bytes`), multiplying the budget by the ratio you observe with headroom beyond it.

Per replica:

- **Rate limits.** The send buckets (`send_messages_per_second`, `send_kib_per_second`) are per process, so N replicas each grant an identity the full rate. A refused send answers 429 `rate_limited` with a `Retry-After` header in whole seconds (at least 1), taken from the bucket's wait.
- **Wake-ups.** Each replica holds one extra Postgres connection that `LISTEN`s, so a send on one replica wakes long-polls on the others. The wake is a hint only: if the connection drops, the replica reconnects with backoff and a lost hint costs latency, never a message. The server starts without it.
- **Maintenance** runs on one replica at a time. The holder keeps the lock across ticks and releases it at shutdown. A holder that is silently partitioned keeps the lock until the server ends its session, which pauses maintenance on every replica: cleanup is delayed, and no new tick starts on two replicas at once. The lock is checked when a tick starts, so a tick already running when its holder loses the lock finishes the job in hand (the tick stops starting jobs half an interval in) and can overlap the next holder's first tick; every job is idempotent, so the overlap repeats work and loses nothing. To bound the pause, set TCP keepalives on the Postgres server side, `tcp_keepalives_idle = 60`, `tcp_keepalives_interval = 10` and `tcp_keepalives_count = 3`, in `postgresql.conf` (or the managed service's parameter group), or per connection in the DSN:

  ```
  postgres://USER:PASSWORD@HOST:5432/agentmesh?options=-c%20tcp_keepalives_idle%3D60%20-c%20tcp_keepalives_interval%3D10%20-c%20tcp_keepalives_count%3D3
  ```

  pgx passes `options` to the server at session start. Checked against the compose Postgres with `psql` on that DSN: `SHOW tcp_keepalives_idle`, `..._interval` and `..._count` printed `60`, `10` and `3`, against `0` on a default connection; the server accepted the same DSN (`agentmesh-server admin -postgres ... enrollment list` exited 0).

### Postgres requirements

Create the database with a UTF-8 ctype. The `postgres` image's default is `en_US.utf8`. The server's start refuses any other with a `schema_meta is invalid` error that names the ctype (text-search normalization needs a UTF-8 character classification). On a managed service check it with:

```sql
SELECT datctype, pg_encoding_to_char(encoding), datlocprovider FROM pg_database WHERE datname = current_database();
```

(`SHOW lc_ctype` is not available on Postgres 17.) The compose database printed `en_US.utf8 | UTF8 | c`. With an ICU or builtin locale provider the encoding must be UTF8.

### Behind a reverse proxy

A watch (long-poll) holds a request open for up to `watch_max_seconds` (default 50). The proxy must pass it without buffering and its read timeout (nginx `proxy_read_timeout`) must exceed that value. Set `issuer` to the public URL.

## 4. One engine

Postgres is the only engine (ADR 0030 plan 3). Wake-ups between replicas go through Postgres `LISTEN`/`NOTIFY` (section 3), so any number of replicas over one database share them. For one host, `agentmesh-deploy up` gives a sibling Postgres.

## 5. Health

Two probes, with different jobs:

- Liveness: `GET /v1/discover` is unauthenticated (Decision 43), never touches the store and returns 200 while the process serves, with a JSON body including `api_versions`, `capabilities` (`health`, `long_poll`), `protocol_version` and `server_version`. A database outage never fails it, so it never restarts a replica for one.
- Readiness: `GET /v1/health` is 200 when the store answers (`status` `ok` or `degraded`) and a 503 problem with `code` `unavailable` when it does not. Without a bearer it returns only `status`, `tier`, `version`, `protocol_version` and `now`; a bearer adds more, by tier (an identity, then an administrator).

A probe must send no `Authorization` header: a stale or invalid bearer gets a 401, not the probe tier.

```sh
curl -fsS http://127.0.0.1:8420/v1/discover
curl -fsS http://127.0.0.1:8420/v1/health
```

The image has no shell or `curl`, so probe from the host or the orchestrator, not from inside the container. The document, its tiers and the 503 are described in [health.md](health.md).

## 6. Kubernetes

The example below is a Deployment and a Service for several replicas over Postgres. It is a starting point: the names, the resource figures and the probe timings are values to adjust, not measurements.

**Replicas.** Every replica shares the one Postgres and wake-ups cross replicas through `LISTEN`/`NOTIFY` (section 3), so `replicas` may be above 1. Run `agentmesh-server` with the same settings on each (section 3 lists what they share).

**Shutdown.** The server drains itself on SIGTERM (`configuration.md`, "Shutdown"; ADR 0010 addendum): `GET /v1/health` answers 503 `shutting down` for `shutdown_delay_seconds` (default 5) while everything else keeps serving, then open watches end with 204 (clients re-arm and reach another replica), the listener closes and in-flight requests get `shutdown_timeout_seconds` (default 20). The image has no shell, so there is no `preStop` exec hook, and none is needed: the delay does the job of a `preStop` sleep. Three numbers must agree:

- `terminationGracePeriodSeconds` is at least `shutdown_delay_seconds` + `shutdown_timeout_seconds` + 5 (30 at the defaults, which is also the Kubernetes default). Below that the kubelet kills the pod mid-drain.
- `shutdown_delay_seconds` is more than the readiness probe takes to fail (`periodSeconds` times `failureThreshold`, 2 s in the example) plus the time the endpoint change takes to reach the proxies or the ingress in front of the Service, so no new request is routed to the pod after the listener closes. Raise it, and the grace period with it, when a slow ingress needs longer.
- Anything between the client and the pod (an ingress, a load balancer) must allow a read timeout above `watch_max_seconds` (section "Behind a reverse proxy").

**Secrets.** The Postgres DSN holds a password, so it comes from a Secret as the environment variable `AGENTMESH_SERVER_POSTGRES` (there is no setting that reads the DSN from a file). The root certificate is public and can sit in a ConfigMap. The intermediate key must be a file with no mode bit outside 0600, which the server checks (`internal/fileacl`): a Secret volume is owned by root, a non-root container cannot read it at mode 0400, and the group-readable mode the kubelet's `fsGroup` handling adds is refused. The example copies the key to an in-memory `emptyDir` in an init container with mode 0600 and owner 65532 (the image itself has no shell, so the init container uses a different image, `busybox`; pin it by digest in your cluster). A key in a key service (`intermediate_key_uri`, `signing-keys.md`) needs no key file at all and is the better choice on a cluster that has workload identity. Run the CA bootstrap of section 2 (`agentmesh-server admin ca csr`, `ca sign`, `ca install` against the same Postgres) once before the first replica starts, for example as a Job; replicas that start without the installed intermediate certificate exit 2.

```yaml
apiVersion: v1
kind: Service
metadata:
  name: agentmesh
spec:
  selector: {app: agentmesh}
  ports:
    - {name: http, port: 8420, targetPort: http}
  # No session affinity: any replica serves any request.
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: agentmesh
spec:
  replicas: 2
  selector:
    matchLabels: {app: agentmesh}
  strategy:
    type: RollingUpdate
    rollingUpdate: {maxSurge: 1, maxUnavailable: 0}
  template:
    metadata:
      labels: {app: agentmesh}
    spec:
      terminationGracePeriodSeconds: 30     # at least shutdown_delay_seconds + shutdown_timeout_seconds + 5
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532                    # the image's nonroot uid and gid
        runAsGroup: 65532
        seccompProfile: {type: RuntimeDefault}
      initContainers:
        - name: intermediate-key
          image: busybox:stable             # pin by digest
          command: [sh, -c, "cp /secret/intermediate.key /ca/intermediate.key && chmod 600 /ca/intermediate.key && chown 65532:65532 /ca/intermediate.key"]
          securityContext:
            runAsUser: 0                    # chown needs it; this container exits before the server starts
            runAsNonRoot: false
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities: {drop: [ALL], add: [CHOWN]}
          volumeMounts:
            - {name: ca-secret, mountPath: /secret, readOnly: true}
            - {name: ca, mountPath: /ca}
      containers:
        - name: agentmesh
          image: agentmesh-server:2.0.0     # your registry and tag
          # The image's entrypoint is /agentmesh-server; the settings are environment variables.
          env:
            - {name: AGENTMESH_SERVER_LISTEN, value: "0.0.0.0:8420"}
            - {name: AGENTMESH_SERVER_ISSUER, value: "https://agentmesh.example.com"}   # identical on every replica
            - {name: AGENTMESH_SERVER_INSTALLATION_NAME, value: example-prod}
            - {name: AGENTMESH_SERVER_ROOT_CERTIFICATE_FILE, value: /root/root.pem}
            - {name: AGENTMESH_SERVER_INTERMEDIATE_KEY_FILE, value: /ca/intermediate.key}
            - {name: AGENTMESH_SERVER_SHUTDOWN_DELAY_SECONDS, value: "5"}
            - {name: AGENTMESH_SERVER_SHUTDOWN_TIMEOUT_SECONDS, value: "20"}
            - name: AGENTMESH_SERVER_POSTGRES
              valueFrom: {secretKeyRef: {name: agentmesh-db, key: dsn}}
          ports:
            - {name: http, containerPort: 8420}
          startupProbe:                     # a first start creates the schema and its first leaf
            httpGet: {path: /v1/discover, port: http}
            periodSeconds: 2
            failureThreshold: 30            # up to 60 s before the kubelet gives up
          livenessProbe:                    # never touches the database: an outage does not restart pods
            httpGet: {path: /v1/discover, port: http}
            periodSeconds: 10
            timeoutSeconds: 2
            failureThreshold: 3
          readinessProbe:                   # 503 while the database is down and while draining
            httpGet: {path: /v1/health, port: http}
            periodSeconds: 2
            timeoutSeconds: 2
            failureThreshold: 1
          resources:
            requests: {cpu: 100m, memory: 128Mi}
            limits: {memory: 512Mi}
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true    # nothing to write: Postgres, a TCP listener, logs on standard output
            capabilities: {drop: [ALL]}
          volumeMounts:
            - {name: ca, mountPath: /ca, readOnly: true}
            - {name: root, mountPath: /root, readOnly: true}
      volumes:
        - name: ca-secret
          secret: {secretName: agentmesh-intermediate-key}
        - name: ca
          emptyDir: {medium: Memory}
        - name: root
          configMap: {name: agentmesh-root}
```

What each part is for, and what it costs:

- The probes send no `Authorization` header (a bearer on `/v1/health` is checked, and a stale one is a 401). Liveness on `/v1/discover` keeps answering 200 for the whole delay, so a draining pod is never restarted.
- The read-only root filesystem works because a server over Postgres, with a TCP listener and logs on standard output, writes no file; the files it can write are a unix socket's `.lock` file, `log_file` and the output of `ca csr`, so give any of those a writable volume. `make docker-smoke` starts a deployment with `agentmesh-deploy up`, runs a second replica of the image on its Postgres with `--read-only` and sends that replica SIGTERM.
- A replica that is not ready receives no Service traffic but keeps running; its clients' next watch reaches another replica. A message sent through one replica wakes a watch on another through Postgres `LISTEN`/`NOTIFY` (section 3); a message is never lost to a drain, because the cursor and the acknowledged mark live in the database.
- Maintenance and the Slack bridge stop at the start of the drain and release their locks, so another replica takes them over without waiting for the lease. A pod killed outright (OOM, node loss) cannot release them: see "Maintenance" and the keepalive note in section 3.
- Rate limits are per pod (section 3). Give each replica the same `postgres_budget_mib`, `idle_window_hours` and `cleanup_free_percent`.
