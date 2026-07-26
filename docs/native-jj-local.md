# Run the Native Jujutsu Stack Locally

This guide runs the complete native Jujutsu path on one development machine:

```text
Tangled Appview -> Knot -> Ashi admin socket
                         |
jj uke -> HTTPS/HTTP2 -> Ashi gRPC
```

The repository data is native Garami data. Neither the client nor server repository contains a
Git repository.

## Prerequisites

Enter Tangled's Nix development shell and make sure these commands are available:

```sh
nix develop
command -v caddy goat redis-server
```

Set the source directories and create writable runtime state:

```sh
export TANGLED_SOURCE=/absolute/path/to/tangled-core
export GARAMI_SOURCE=/absolute/path/to/garami
export JJ_SOURCE=/absolute/path/to/jj
export NATIVE_RUN_ROOT="$(mktemp -d /tmp/tangled-native.XXXXXX)"

mkdir -p \
  "$NATIVE_RUN_ROOT/bin" \
  "$NATIVE_RUN_ROOT/ashi/repositories" \
  "$NATIVE_RUN_ROOT/git" \
  "$NATIVE_RUN_ROOT/redis" \
  "$NATIVE_RUN_ROOT/web-cache"
```

Build the three current source trees:

```sh
cd "$TANGLED_SOURCE"
go build -o "$NATIVE_RUN_ROOT/bin/knot" ./cmd/knot
go build -o "$NATIVE_RUN_ROOT/bin/appview" ./cmd/appview

cd "$GARAMI_SOURCE"
cargo build -p ashi --bin ashi

cd "$JJ_SOURCE"
cargo build -p jj-cli --bin jj

export ASHI_BIN="$GARAMI_SOURCE/target/debug/ashi"
export UKE_JJ="$JJ_SOURCE/target/debug/jj"
```

The following sections start five long-running processes. Run each process in its own terminal and
reuse the same `NATIVE_RUN_ROOT`.

## 1. Start Redis

```sh
redis-server \
  --bind 127.0.0.1 \
  --port 6379 \
  --dir "$NATIVE_RUN_ROOT/redis" \
  --dbfilename dump.rdb
```

## 2. Start Ashi

The service DID is the plain Knot DID. Do not append `#tangled_ashi` to the JWT audience.

```sh
export ASHI_DATA_LISTEN=127.0.0.1:50051
export ASHI_ADMIN_SOCKET="$NATIVE_RUN_ROOT/ashi/admin.sock"
export ASHI_REPOSITORY_ROOT="$NATIVE_RUN_ROOT/ashi/repositories"
export ASHI_KNOT_AUTHORIZATION_URL=http://127.0.0.1:5444/ashi/authorize
export ASHI_SERVICE_DID='did:web:localhost%3A5555'

"$ASHI_BIN" serve
```

## 3. Start the HTTPS/HTTP2 proxy

Create `$NATIVE_RUN_ROOT/Caddyfile`:

```caddyfile
localhost:5443 {
  tls internal

  reverse_proxy 127.0.0.1:50051 {
    transport http {
      versions h2c
    }
  }
}
```

Then start Caddy:

```sh
caddy run --config "$NATIVE_RUN_ROOT/Caddyfile" --adapter caddyfile
```

The explicit `h2c` upstream is required. Without it, Caddy treats Ashi's HTTP/2 preface as a broken
HTTP/1 response and returns 502.

Find Caddy's local root certificate. Its default macOS location is:

```sh
export NATIVE_CA="$HOME/Library/Application Support/Caddy/pki/authorities/local/root.crt"
test -f "$NATIVE_CA"
```

On Linux it is normally beneath `${XDG_DATA_HOME:-$HOME/.local/share}/caddy`.

## 4. Start Knot

Use the DID of the account that will own local repositories:

```sh
export ACCOUNT_DID=did:plc:replace-with-your-account-did

export KNOT_REPO_SCAN_PATH="$NATIVE_RUN_ROOT/git"
export KNOT_REPO_ASHI_ADMIN_SOCKET="$NATIVE_RUN_ROOT/ashi/admin.sock"
export KNOT_SERVER_LISTEN_ADDR=127.0.0.1:5555
export KNOT_SERVER_INTERNAL_LISTEN_ADDR=127.0.0.1:5444
export KNOT_SERVER_DB_PATH="$NATIVE_RUN_ROOT/knot.db"
export KNOT_SERVER_HOSTNAME=localhost:5555
export KNOT_SERVER_OWNER="$ACCOUNT_DID"
export APPVIEW_ENDPOINT=http://127.0.0.1:3000

"$NATIVE_RUN_ROOT/bin/knot" server
```

Keep the internal listener private. `/ashi/authorize` consumes a service-auth token once, while
`/push-allowed` performs Ashi's repeatable commit-time RBAC check.

## 5. Start Appview

Generate an OAuth P-256 key if the Nix shell did not provide one:

```sh
goat key generate -t P-256
```

Store the printed secret key in `TANGLED_OAUTH_CLIENT_SECRET` and choose a key ID:

```sh
export TANGLED_OAUTH_CLIENT_SECRET='z42t-replace-with-generated-secret'
export TANGLED_OAUTH_CLIENT_KID="$(date +%s)"

export TANGLED_DEV=true
export TANGLED_LISTEN_ADDR=127.0.0.1:3000
export TANGLED_METRICS_LISTEN_ADDR=127.0.0.1:9090
export TANGLED_APPVIEW_HOST=127.0.0.1:3000
export TANGLED_DB_PATH="$NATIVE_RUN_ROOT/appview.db"
export TANGLED_REDIS_ADDR=127.0.0.1:6379
export TANGLED_KNOT_DEFAULT=localhost:5555
export TANGLED_NATIVE_BROWSER_ENDPOINT=https://localhost:5443
export TANGLED_NATIVE_BROWSER_CACHE_ROOT="$NATIVE_RUN_ROOT/web-cache"
export TANGLED_NATIVE_BROWSER_EXTRA_CA="$NATIVE_CA"

"$NATIVE_RUN_ROOT/bin/appview"
```

Open <http://127.0.0.1:3000/>. Use `127.0.0.1`, not `localhost`, for the Appview URL: native-app
OAuth redirects must use a loopback IP under RFC 8252.

Sign in, register `localhost:5555` as a Knot, and create a repository with **Jujutsu (native)**
selected. The repository page should show its published bookmarks, recent commits, source tree,
and verified file content.

## Clone and push

The local proxy uses port 5443, so use its endpoint instead of the production-shaped clone command
shown for the Knot host:

```sh
export JJ_UKE_EXTRA_CA="$NATIVE_CA"
export REPOSITORY_DID=did:plc:replace-with-created-repository-did
export CLONE_ROOT="$NATIVE_RUN_ROOT/clone"

"$UKE_JJ" uke clone \
  "https://localhost:5443/$REPOSITORY_DID" \
  "$CLONE_ROOT"

cd "$CLONE_ROOT"
"$UKE_JJ" uke auth login your-handle.example
"$UKE_JJ" uke remote set-account origin "$ACCOUNT_DID"

printf 'hello native\n' > hello.txt
"$UKE_JJ" describe -m "Add native test file"
"$UKE_JJ" bookmark set main
"$UKE_JJ" uke push --bookmark main
```

Refresh the Tangled repository page to browse the pushed commit and file. An independent clone
proves that the hosted object graph and published bookmark do not depend on the first working copy.

## Production difference

Production uses one public HTTPS Knot hostname rather than the split local ports above. Its DID
document must advertise a valid `#tangled_ashi` service endpoint. Appview discovers that endpoint,
while service-auth JWTs continue to use the plain Knot DID as their audience.
