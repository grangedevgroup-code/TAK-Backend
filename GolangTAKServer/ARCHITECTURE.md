# Architecture

GolangTAKServer is one Go program built from the standard library. TLS, HTTP, the TAK protocol, QUIC, MQTT, video, voice and the certificate authority are all in this tree. The web dashboard is plain JavaScript embedded in the binary.

## Layout

| Path | What is there |
| --- | --- |
| `cmd/golangtakserver/` | The command line: `serve`, `setup`, `users`, `plugins`, `test`, `benchmark` and the rest |
| `internal/server/` | The server itself: routing, clients, HTTP API, missions, federation, settings and every feature (see below) |
| `internal/cot/`, `internal/takproto/`, `internal/xmltree/` | Parsing and writing CoT XML and the TAK protocol |
| `internal/pki/`, `internal/acme/`, `internal/revocation/` | The certificate authority, Let's Encrypt and certificate revocation checks |
| `internal/media/`, `internal/mumble/`, `internal/turn/` | Video streaming and recording, Mumble voice, the TURN relay for calls |
| `internal/mqtt/`, `internal/meshtastic/`, `internal/quic/`, `internal/websocket/`, `internal/grpcx/` | Protocols the server speaks |
| `internal/memory/`, `internal/guard/`, `internal/slowlink/` | Shares of memory, the number of open connections and sending to clients on slow links |
| `internal/ldap/`, `internal/aws/`, `internal/firewall/`, `internal/service/`, `internal/update/` | Directory login, AWS signing, firewall rules, the system service and self update |
| `pkg/plugin/` | The library server plugins import |
| `web/static/` | The dashboard: `app.js` (pages), `map.js` (map), `symbols.js` (military symbols), `style.css`, `i18n/` translations |
| `scripts/` | Release builds, the installers and the local security scan |
| `docker/`, `Dockerfile` | Container images and compose files |
| `examples/plugins/` | Example server plugins |

## Inside `internal/server`

The package is flat; files are named by feature, and related files share a prefix.

| Files | Feature |
| --- | --- |
| `server.go`, `subsystems.go`, `config.go` | Creating the server, starting its parts, settings |
| `stream.go`, `client.go`, `hub.go`, `udp.go`, `wscot.go` | Streaming connections and message routing |
| `routes.go`, `http.go`, `api.go`, `marti.go`, `tak*.go`, `legacy_*.go`, `fts*.go`, `files_api.go`, `injectors.go`, `cert_admin.go`, `openapi.go` | The HTTP API, its OpenAPI description and the TAK Server compatible endpoints |
| `locate.go`, `locate.html` | The public page where a person shares their location |
| `missions.go`, `mission_*.go`, `sync.go`, `excheck.go`, `missiontoken.go` | Data sync missions and files |
| `federation*.go`, `fed*.go` | Federation with other servers |
| `cluster.go`, `peers.go`, `linkcode.go` | Clusters and linked servers |
| `plugins*.go`, `pluginapi.go`, `pluginweb.go` | Server plugins |
| `identity.go`, `oauth.go`, `oidc.go`, `ldap*.go`, `accountsec.go`, `signedtoken.go` | Login, accounts and the signed tokens for OAuth, federation and missions |
| `video.go`, `livevideo.go`, `recording.go`, `calls.go`, `voice.go` | Video, calls and voice |
| `feeds.go`, `datafeeds.go`, `inputs.go`, `feedinputs.go`, `aisnmea.go`, `uas.go` | Data feeds and extra inputs |
| `history.go`, `retention.go`, `filters.go`, `filter_rules.go`, `qos.go`, `ratelimit.go` | History, retention, filters and limits |

## How a CoT message moves

1. `stream.go` accepts a TCP, TLS or QUIC connection, checks the client certificate or login, and reads frames.
2. `handleEvent` turns each event into a `Message` carrying the sender and its groups.
3. `Hub.Publish` in `hub.go` sends it to subscribers, delivers it to named destinations or broadcasts it to every client allowed to see it. Federated servers are clients of the hub too, so routing rules apply to them the same way.
4. `Hub.OnCoT`, set in `subsystems.go`, records the message in history and passes feed messages on. The cluster, mesh bridge and Telegram subscribe to the hub with `Hub.Subscribe`.

## How an HTTP request moves

`routes.go` registers every path on one `http.ServeMux` through `public`, `user`, `admin` and `marti`, which wrap the handler in `guard` with that access level and record it for the OpenAPI description. Handlers are methods on `*Server` in the feature's file.

## Data folder

Everything the server keeps is in one data folder: settings, the certificate authority, users, history, mission files and recordings. Backups are a copy of that folder.

## Where to make common changes

| Change | Start in |
| --- | --- |
| A new API endpoint | `routes.go`, with the handler in the feature's file |
| A dashboard page | `web/static/app.js`, the `page...` function for that page |
| Who receives a message | `hub.go` (`Publish`, `visible`, `broadcast`) |
| A new setting | `config.go`, then the settings page in `app.js` |
| A new command | `cmd/golangtakserver/main.go` |

## Decisions

| Decision | Why | What it costs |
| --- | --- | --- |
| No module dependencies, only the Go standard library | One binary to ship and audit, and no third-party update chain | Protocols such as QUIC, gRPC, MQTT, RTSP and QR codes are written here and need their own tests |
| ChaCha20-Poly1305 for QUIC and the Mumble OCB cipher are written here | The standard library does not export either, and adding a module would break the rule above | They are checked against published test vectors (`TestChaCha20Poly1305RFC8439` and `TestOCB2Vectors`); any change to them needs those tests to pass |
| Data is kept in append-only JSON files in one folder (`internal/store`) | Easy to back up, inspect and repair without a database server | A failed disk write is logged by the store and answered with a server error by the API, because the change would be lost on restart |
