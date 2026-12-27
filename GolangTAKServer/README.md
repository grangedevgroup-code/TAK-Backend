# GolangTAKServer

GolangTAKServer is a free, open source server for TAK clients such as ATAK, WinTAK, iTAK and TAK Aware, and for any other software that exchanges Cursor on Target (CoT) messages. It is a single program with no runtime dependencies and no database server. It needs no containers, and a Docker image is there if you want one. It runs on Linux, Windows, macOS, FreeBSD, OpenBSD, NetBSD, Raspberry Pi and other ARM boards, MIPS routers and cloud VPSs.

New to it? The [step by step documentation](https://tak-backend.pages.dev/docs) covers installing, connecting devices, linking servers, video, voice, feeds and the APIs.

**GolangTAKServer is an independent open source project. It is not affiliated with, endorsed by, or associated with tak.gov, the TAK Product Center, or the makers of any TAK product.** Product names such as ATAK, WinTAK, iTAK, TAK Aware and TAK Server are used only to describe compatibility.

![GolangTAKServer dashboard overview](docs/images/overview.png)

## At a glance

| Capability | Included |
| --- | --- |
| ATAK, WinTAK, iTAK, TAK Aware and other CoT apps | Yes |
| CoT over TCP, TLS, UDP, multicast, QUIC and WebSocket | Yes |
| TAK Protocol version 1 (protobuf) with negotiation | Yes |
| Web dashboard with a live map | Yes |
| Certificate authority, enrollment and QR code enrollment (ATAK, WinTAK, iTAK) | Yes |
| Let's Encrypt certificates, renewed automatically | Yes |
| Users, groups (channels) and two-step sign-in | Yes |
| LDAP and Active Directory sign-in, directory groups as TAK groups | Yes |
| OpenID Connect single sign-on (Keycloak, Entra ID, Okta) | Yes |
| Data packages, Data Sync and Mission API | Yes |
| TAK Server federation, version 1 and version 2 | Yes |
| Links to FreeTAKServer, OpenTAKServer and other TAK servers | Yes |
| Video server (RTSP, RTSPS, RTMP, HLS) with recording to MP4 | Yes |
| Voice server (Mumble compatible) | Yes |
| Meshtastic gateway (built-in MQTT broker) | Yes |
| ADS-B aircraft (dump1090, readsb, tar1090, ADS-B exchanges) | Yes |
| AIS ships (rtl_ais, AIS-catcher, AISHub) | Yes |
| Traccar and OsmAnd phone trackers | Yes |
| ATAK plugin update server | Yes |
| Server plugins in any language | Yes |
| REST API, OpenAPI description and live event WebSocket | Yes |
| CoT history and replay, kept in the built-in crash-safe store (no database server needed) | Yes |
| Docker image and native installers for Linux, macOS, Windows and BSD | Yes |

## Install

Paste one command for your system. It installs GolangTAKServer as a service that starts at boot and restarts itself if it ever stops, opens the firewall, creates the certificate authority and the first administrator account, and tests every port before it finishes.

**Linux, Raspberry Pi, cloud VPS, macOS**

```sh
curl -fsSL https://raw.githubusercontent.com/grangedevgroup-code/TAK-Backend/main/GolangTAKServer/scripts/install.sh | sh
```

**Linux without curl** (some minimal Debian and Ubuntu images)

```sh
wget -qO- https://raw.githubusercontent.com/grangedevgroup-code/TAK-Backend/main/GolangTAKServer/scripts/install.sh | sh
```

The same command works on glibc and musl Linux (Alpine, Void, Chimera) and on read-only (atomic) systems such as Fedora Silverblue, Bazzite and SteamOS. See [Platforms and compatibility](#platforms-and-compatibility) for every supported system.

**FreeBSD**

```sh
fetch -qo - https://raw.githubusercontent.com/grangedevgroup-code/TAK-Backend/main/GolangTAKServer/scripts/install.sh | sh
```

**OpenBSD, NetBSD**

```sh
ftp -Vo - https://raw.githubusercontent.com/grangedevgroup-code/TAK-Backend/main/GolangTAKServer/scripts/install.sh | sh
```

**Windows** (PowerShell; it asks for administrator approval)

```powershell
irm https://raw.githubusercontent.com/grangedevgroup-code/TAK-Backend/main/GolangTAKServer/scripts/install.ps1 | iex
```

When it finishes, the installer prints the dashboard address, the administrator user name and password, and a QR code that iTAK can scan. Open the dashboard at `https://SERVER:8446` (or `http://SERVER:8080` on a trusted network) and sign in.

Lost the password? It stays in `admin-password.txt` until you change it:

```sh
sudo cat /var/lib/golangtakserver/admin-password.txt
```

```powershell
Get-Content C:\ProgramData\GolangTAKServer\admin-password.txt
```

### Reach the server from anywhere with ZeroTier

Behind a router you cannot change, or on a phone network? Create a free network at [my.zerotier.com](https://my.zerotier.com), then add its network ID to the install command. GolangTAKServer installs ZeroTier, joins the network and adds its ZeroTier address to the server certificate. Devices with the ZeroTier app on the same network connect to that address, with no ports opened to the internet.

```sh
curl -fsSL https://raw.githubusercontent.com/grangedevgroup-code/TAK-Backend/main/GolangTAKServer/scripts/install.sh | GOLANGTAKSERVER_ZEROTIER=NETWORK_ID sh
```

```powershell
$env:GOLANGTAKSERVER_ZEROTIER = 'NETWORK_ID'; irm https://raw.githubusercontent.com/grangedevgroup-code/TAK-Backend/main/GolangTAKServer/scripts/install.ps1 | iex
```

On a private network, authorize the server in the network's member list; `golangtakserver zerotier status` shows its node ID and address. An installed server can join later with `golangtakserver zerotier join NETWORK_ID`.

### Reach the server from anywhere with Tailscale

Create an auth key under Settings, Keys in the [Tailscale admin console](https://login.tailscale.com/admin/settings/keys) and add it to the install command. GolangTAKServer installs Tailscale, joins your tailnet and adds its Tailscale addresses and MagicDNS name to the server certificate. Devices with the Tailscale app on the same tailnet connect to that name, with no ports opened to the internet.

```sh
curl -fsSL https://raw.githubusercontent.com/grangedevgroup-code/TAK-Backend/main/GolangTAKServer/scripts/install.sh | GOLANGTAKSERVER_TAILSCALE=tskey-auth-XXXX sh
```

```powershell
$env:GOLANGTAKSERVER_TAILSCALE = 'tskey-auth-XXXX'; irm https://raw.githubusercontent.com/grangedevgroup-code/TAK-Backend/main/GolangTAKServer/scripts/install.ps1 | iex
```

Use `login` instead of a key to sign in with a link. An installed server can join later with `golangtakserver tailscale up [AUTH_KEY]`; `golangtakserver tailscale status` shows its addresses.

### Run in Docker

The native install is the simplest and fastest option. If you already run everything in containers, use the image instead (Linux on amd64, arm64, armv7, ppc64le and s390x):

```sh
docker run -d --name golangtakserver --restart unless-stopped \
  -e GOLANGTAKSERVER_ADDRESS=203.0.113.10 \
  -p 8087:8087 -p 8087:8087/udp -p 8088:8088 -p 8089:8089 -p 8080:8080 -p 8443:8443 -p 8446:8446 -p 8090:8090 -p 19023:19023 \
  -p 8554:8554 -p 1935:1935 -p 8000-8001:8000-8001/udp -p 64738:64738 -p 64738:64738/udp \
  -p 3478:3478/udp -p 49160-49200:49160-49200/udp \
  -v golangtakserver-data:/data ghcr.io/grangedevgroup-code/golangtakserver:latest
docker logs golangtakserver
```

Set `GOLANGTAKSERVER_ADDRESS` to the IP address or name devices use to reach the host. The log shows the dashboard address, the administrator password and a QR code. Run commands inside the container with `docker exec golangtakserver golangtakserver user add NAME`.

| Setup | Compose file |
| --- | --- |
| Published ports | [docker/compose.yml](docker/compose.yml) |
| Host network: mesh SA multicast and any ports you add later work without changes (Linux) | [docker/compose.host.yml](docker/compose.host.yml) |
| Tailscale sidecar: reachable only on your tailnet, no ports opened | [docker/compose.tailscale.yml](docker/compose.tailscale.yml) |

```sh
GOLANGTAKSERVER_ADDRESS=203.0.113.10 docker compose -f docker/compose.yml up -d
TS_AUTHKEY=tskey-auth-XXXX GOLANGTAKSERVER_ADDRESS=golangtakserver.your-tailnet.ts.net docker compose -f docker/compose.tailscale.yml up -d
```

Optional variables: `GOLANGTAKSERVER_NAME` and `GOLANGTAKSERVER_ADMIN_PASSWORD` (used only when the first administrator is created). Data lives in the `golangtakserver-data` volume; to use a host folder instead, give it to user 65532 (`sudo chown -R 65532:65532 FOLDER`). Update with `docker pull` and recreate the container. Build the image yourself with `docker build -t golangtakserver .` in this folder.

### Update, uninstall, other versions

| Task | Command |
| --- | --- |
| Update to the newest release | Run the install command again, or `sudo golangtakserver update`, or **Settings**, **Updates**, **Install now**. Settings, users, certificates and data are kept. |
| Update automatically | Turn on **Settings**, **Updates**, **Automatic updates**. The server checks every hour, installs at the hour you choose, checks the release signature and checksum and restarts. |
| Upgrade from GolangTAK (1.5.0 and older) | Run the install command. It replaces the old `golangtak` service and program, moves the data to the new data directory and removes the old firewall rules. Users, certificates, settings, links and plugins carry over, and old link codes still work. |
| Install a specific release | `curl -fsSL https://raw.githubusercontent.com/grangedevgroup-code/TAK-Backend/main/GolangTAKServer/scripts/install.sh | GOLANGTAKSERVER_VERSION=1.6.0 sh` |
| Set the address and name while installing | `curl -fsSL https://raw.githubusercontent.com/grangedevgroup-code/TAK-Backend/main/GolangTAKServer/scripts/install.sh | sh -s -- --address tak.example.org --name "Field Server"` |
| Remove GolangTAKServer, keep its data | `sudo golangtakserver uninstall` |
| Remove GolangTAKServer and all its data | `sudo golangtakserver uninstall --purge` |
| Install with Go instead of a download | `go install github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/cmd/golangtakserver@latest` then `sudo "$(go env GOPATH)/bin/golangtakserver" install` |
| Try it without installing | Download the binary from [releases](https://github.com/grangedevgroup-code/TAK-Backend/releases) and run `./golangtakserver` (or double-click `golangtakserver.exe`). It runs in that window until you press Ctrl+C. |

On Windows, run `golangtakserver` commands from an administrator PowerShell and leave out `sudo`.

### Installer options

Options after `sh -s --` (or arguments to `golangtakserver install`):

| Option | Effect |
| --- | --- |
| `--address HOST` | Address or DNS name devices use to reach the server (detected automatically if omitted) |
| `--name NAME` | Server name shown in clients |
| `--admin-password PW` | Password for the first administrator instead of a generated one |
| `--no-anonymous` | Require a certificate or password for every connection, and ignore UDP and multicast input |
| `--no-firewall` | Do not change firewall rules |
| `--no-start` | Install without starting |

Environment variables for the install scripts: `GOLANGTAKSERVER_VERSION=1.2.3` installs a specific release, `GOLANGTAKSERVER_SOURCE=1` builds from source with Go instead of downloading, and `GOLANGTAKSERVER_BINARY=/path/to/golangtakserver` installs a binary you already have.

### Everyday commands

| Task | Command |
| --- | --- |
| Is it running? | `sudo golangtakserver status` |
| Add a user | `sudo golangtakserver user add alice --groups Blue --callsign ALPHA-1` |
| Show QR codes to connect a device | `sudo golangtakserver qr alice` |
| Save a connection package | `sudo golangtakserver user package alice` |
| Follow the log | `sudo golangtakserver logs -f` |
| Restart | `sudo golangtakserver restart` |
| Test every port | `sudo golangtakserver selftest` |
| Back up | `sudo golangtakserver backup` |

The full list is under [Commands](#commands).

## Screenshots

| | |
| --- | --- |
| ![Live map with team positions, markers and an emergency](docs/images/map.png) | ![Server performance with CPU, memory, disk and message rates](docs/images/performance.png) |
| **Map**: team positions on satellite imagery, markers, the contacts list and an active emergency | **Performance**: CPU, memory, disk and message rates over the last ten minutes |
| ![Connect a device with QR codes and connection packages](docs/images/connect.png) | ![Settings, Meshtastic section](docs/images/settings.png) |
| **Connect a device**: QR codes for ATAK, WinTAK and iTAK, packages and manual settings | **Settings**: grouped sections with a save bar that tracks unsaved changes |
| ![Overview in the light theme](docs/images/overview-light.png) | ![Sign-in screen](docs/images/sign-in.png) |
| **Light theme**: follows the system setting, or switch it from the top bar or under My account | **Sign in**: in 32 languages, picked from the globe menu |

<p>
<img src="docs/images/phone-overview.png" alt="Overview on a phone" width="260">
&nbsp;
<img src="docs/images/phone-map.png" alt="Map on a phone" width="260">
</p>

The dashboard works on phones and tablets as well as desktops. Press Ctrl+K (or /) anywhere to jump to any page or setting.

## Connect devices

Open the dashboard and go to **Connect a device**:

- **ATAK and WinTAK enrollment QR code**: in ATAK choose Settings, Network, Servers, Add, Scan QR. The device enrolls for its own certificate with a one-time code.
- **iTAK quick connect QR code**: in iTAK choose Settings, Network, Servers, Connect with QR, then sign in with a user name and password.
- **Download link QR code**: a single-use link to a complete connection package.
- **Connection packages**: zip files to import on any TAK client, with a certificate, an enrollment profile, or plain TCP settings.
- **Manual setup**: address, ports, truststore and CA fingerprint for entering settings by hand.

The same is available from a terminal: `golangtakserver qr USER` prints enrollment QR codes and `golangtakserver user package USER` saves a connection package.

ATAK checks the certificate on the enrollment port (8446) before it enrolls by QR code. When the server has a DNS name, port 8446 uses a publicly trusted certificate automatically: a Let's Encrypt certificate it requests itself when port 80 is free, or the one Caddy or certbot already keeps for that name on the same machine (including Caddy in Docker), reloaded when it renews. Set `certificates.publicCertFile` and `certificates.publicKeyFile` to use another one, and `letsEncrypt.off` to stop the automatic request. A server reached only by an IP address keeps its own certificate, so ATAK reports "TAK server cannot be verified" for the QR code; use a connection package with a certificate instead, which carries the trust store.

## Works with

| Software | How it connects |
| --- | --- |
| ATAK, ATAK-CIV, ATAK-MIL | SSL on 8089 with certificate enrollment, TCP on 8087, QUIC when a QUIC input is added, QR codes, connection packages, Data Sync, update server |
| WebTAK and browser TAK clients | TAK protobuf over WebSocket at `/takproto/1` on the HTTPS and WebSocket ports |
| WinTAK | SSL, TCP, connection packages, Data Sync |
| iTAK | SSL with quick connect QR and enrollment, TCP, server packages |
| TAK Aware and other CoT apps | SSL, TCP, UDP, connection packages |
| TAK Server | Federation version 1 and version 2 (gRPC) in both directions, including mission, file and log sharing over version 2, or a TCP or TLS link |
| OpenTAKServer, FreeTAKServer | TCP or TLS links in both directions; GolangTAKServer also serves the FreeTAKServer REST API on port 19023: map objects, chat, presence, routes, emergencies, drones and sensor points, video streams, KML points, objects in a zone, repeated messages, data packages, missions, ExCheck, system users and federations |
| zyrntopo-tak-server and browser software | CoT over WebSocket on port 8090, links to WebSocket servers |
| Mesh and radio gateways | Multicast situational awareness (239.2.3.1:6969 and 224.10.10.1:17012), UDP input |
| Meshtastic | Gateway nodes connect to the built-in MQTT broker on port 1883 (when enabled), or both sides share an MQTT broker |
| Scripts and integrations | REST API with tokens, CoT over HTTP, live event stream over WebSocket |

Every link is bidirectional: traffic from devices on GolangTAKServer reaches the other side and traffic from the other side reaches GolangTAKServer devices, with loop protection so nothing echoes back.

## Platforms and compatibility

GolangTAKServer is one static program built with Go 1.27 and no C libraries, so the same file runs on any Linux distribution, glibc or musl, without extra packages.

| System | Release files | Service | Firewall the installer opens |
| --- | --- | --- | --- |
| Linux | `linux-amd64`, `linux-arm64`, `linux-armv7`, `linux-armv6`, `linux-armv5`, `linux-386`, `linux-riscv64`, `linux-ppc64le`, `linux-s390x`, `linux-loong64`, `linux-mips`, `linux-mipsle`, `linux-mips64`, `linux-mips64le` | systemd, OpenRC, runit, SysV init; cron `@reboot` when none of those exist | ufw, firewalld, nftables, iptables (legacy or nft) |
| macOS | `darwin-amd64` (Intel), `darwin-arm64` (Apple silicon) | launchd | Application Firewall |
| Windows | `windows-amd64.exe`, `windows-arm64.exe`, `windows-386.exe` | Windows service | Windows Firewall |
| FreeBSD | `freebsd-amd64`, `freebsd-arm64`, `freebsd-armv7`, `freebsd-386` | rc.d | none; allow the ports in pf or ipfw |
| OpenBSD, NetBSD | `openbsd-amd64`, `openbsd-arm64`, `netbsd-amd64`, `netbsd-arm64` | cron `@reboot` | none; allow the ports in pf or npf |
| Android | `android-arm64` | none; run it in the foreground with `golangtakserver run` | none |
| Docker | `ghcr.io/grangedevgroup-code/golangtakserver` for `linux/amd64`, `linux/arm64`, `linux/arm/v7`, `linux/ppc64le`, `linux/s390x` | the container runtime | publish the ports with `-p` or use host networking |

**Minimum versions** (set by Go 1.27): Linux kernel 3.2 (5.19 on loong64), macOS 13 Ventura, Windows 10 or Windows Server 2016, and the FreeBSD, OpenBSD and NetBSD releases that Go 1.27 supports. Processors: any 64-bit x86 for amd64, SSE2 (Pentium 4 or later) for 386, ARMv8-A for arm64, VFPv3 for armv7, VFPv1 for armv6, no floating point unit needed for armv5 and the MIPS builds (software floating point), POWER8 for ppc64le, z13 for s390x, RVA20U64 for riscv64. The Raspberry Pi 2 and later use `linux-armv7` or `linux-arm64`, the Pi Zero and Pi 1 use `linux-armv6`.

**Linux distributions.** Every push runs the installer in Ubuntu 24.04, Debian 13, Arch Linux, Alpine, Fedora 43, Red Hat Enterprise Linux 10 (UBI), Rocky Linux 10, openSUSE Tumbleweed, and Void Linux (musl and glibc) containers. Releases are also tested with systemd and ufw on Ubuntu, systemd and firewalld on Fedora, OpenRC and nftables on Alpine, runit on Void, Fedora Silverblue, Amazon Linux 2023 and Chimera Linux.

**Read-only (atomic) systems.** On Fedora Silverblue, Kinoite, Bazzite and other image-based systems, `/usr/local` is writable and the program installs there as usual. Where `/usr/local` is read-only, as on SteamOS, it goes to `/var/opt/golangtakserver/bin` and that folder is added to `PATH` for login shells. NixOS is not supported by the installer; run the release file with your own service definition.

**Containers without an init system.** When no service manager is found, for example in a plain Docker or Podman container or a minimal chroot, the installer starts the server in the background with a supervisor that restarts it if it stops. It does not start at boot there; run `golangtakserver start` again after a restart, or use the Docker image instead.

**Firewall rules.** The installer opens the ports in whichever firewall is active and records them, so `uninstall` removes exactly those rules. Rules added to nftables or iptables directly (without ufw or firewalld) are put back each time the server starts, so they survive a reboot without changing your saved firewall configuration. Cloud servers also need the ports allowed in the provider's firewall or security group.

## Features

- **Messaging**: CoT XML and TAK Protocol version 1 (protobuf) with automatic negotiation, groups (channels) with separate send and receive sets, direct messages, geospatial filters, emergency alerts with a repeater, repeated objects sent to every device that connects, chat store-and-forward for offline contacts, situational awareness replay for new clients.
- **Accounts**: two-step dashboard sign-in with an authenticator app or emailed codes (with recovery codes), password reset by email, optional self-registration with email confirmation, domain allow and block lists and administrator approval, local users with groups, or sign-in with LDAP and Active Directory accounts whose directory groups become TAK groups, with an administrator group and a callsign attribute.
- **Certificates**: free browser-trusted certificates from Let's Encrypt for the dashboard and enrollment port, renewed automatically, built-in certificate authority, certificate enrollment (signClient v1 and v2, JSON and XML), one-time enrollment codes, revocation, server certificate that renews itself when the address changes, import of an existing CA.
- **Data**: data packages and the Data Sync API, missions with subscriptions, roles, passwords, invitations and change notifications, ExCheck checklists, CI-TRAP reports, video feeds, KML export, track history.
- **Languages**: the dashboard and sign-in page come in 32 languages: Albanian, Bulgarian, Croatian, Czech, Danish, Dutch, English, Estonian, Finnish, French, German, Greek, Hungarian, Icelandic, Italian, Japanese, Korean, Latvian, Lithuanian, Luxembourgish, Macedonian, Montenegrin, Norwegian Bokmål, Polish, Portuguese, Romanian, Slovak, Slovenian, Spanish, Swedish, Turkish and Ukrainian. The dashboard follows the browser language, and each person can choose another on the sign-in page or under My account.
- **Administration**: web dashboard (map with MIL-STD-2525 unit symbols by affiliation, dimension and function, heading lines, routes, drawings, range and bearing lines, areas in acres and hectares (for Fire Area Survey perimeters and other drawings), CasEvac 9-line reports and attached images, chat, clients, devices, users, groups, files, missions, video, server links, plugins, settings, logs, and a performance page with CPU, memory, disk, load and message rates over the last ten minutes), command line tools, API tokens, ATAK update server for plugins, device profiles pushed at enrollment or connection.
- **Links**: outbound links over TCP, TLS, UDP and WebSocket, inbound and outbound TAK Server federation, version 1 and version 2.
- **Meshtastic**: built-in MQTT broker for Meshtastic gateway nodes (or an upstream broker); mesh positions, names, battery and chat appear in TAK, and TAK positions and chat go out to the mesh, encrypted with the channel key.
- **Video server**: built in, no MediaMTX needed. Cameras, drones, ATAK, OBS and ffmpeg publish over RTSP, RTSPS or RTMP (H.264 and AAC); TAK clients and VLC play over RTSP (TCP or UDP) or HLS, and the dashboard plays live H.264 in the browser. Streams sign in with GolangTAKServer accounts, are listed automatically in every TAK client's video list, can be pulled from existing cameras (RTSP with Basic or Digest sign-in) and relayed, and are recorded on demand or automatically to standard MP4 files that play, seek and download from the dashboard.
- **Voice**: built-in Mumble server, no Murmur needed. Mumble, Mumla and the TAK voice plugins sign in with TAK user names and passwords (or LDAP), every group gets its own channel that only its members can join, and voice, whispers and text chat work over TCP or encrypted UDP.
- **TAK Server API compatibility**: CloudTAK and other web clients sign in with OAuth (`/oauth/token`) and get certificates with the token. The TAK Server user management, certificate administration, repeater, CoT injector, mission property, paged mission and locate APIs are supported, so tools written for TAK Server work unchanged. Every operation (HTTP method and path) in the OpenAPI description published with the TAK Server 5.7 source, 375 in all, is served, including the configuration read-outs (`/Marti/api/config`, `cachedConfig`, `cachedInputConfig`), which leave out passwords and keys. The separate Federation Hub web application has its own API in TAK Server; GolangTAKServer's federation hub is managed from its own dashboard instead. TAK Server keeps its data in PostgreSQL; GolangTAKServer keeps the same data in its built-in store, so there is no database to administer.
- **Locate**: an optional web page anyone you send the link to can use to put their position on the map, for search and rescue or people without a TAK client.
- **Telegram**: a Telegram group joins TAK chat in both directions, emergencies are posted to it, and locations people share in Telegram appear on the map. Only the configured chat is accepted.
- **Background jobs**: data cleanup, certificate renewal, repeated objects, feeds and Let's Encrypt renewal are listed under Settings, Maintenance with their last run, and each can be run now or paused.
- **Your own receivers and trackers**: aircraft from an RTL-SDR running dump1090, readsb or dump1090-fa (the BaseStation port 30003, or aircraft.json from tar1090 and SkyAware), ships from rtl_ais or AIS-catcher (NMEA over UDP or TCP, with multi-part messages and static vessel data), phones running Traccar Client (OsmAnd protocol, port 5055, optional key), and every device on a Traccar server (user name and password, or an API token). Each is a data feed with its own groups, archive and sync settings.
- **Data feeds**: live aircraft from ADS-B exchanges (adsb.lol by default, or any service with the same API) and ships from AISHub, sent to everyone or to one group.
- **TAK data feeds and map layers**: TCP, TLS, UDP and multicast inputs for sensors and other systems, each on its own port with its own groups, listed with the built-in feeds in the TAK Server data feed API (statistics, latest objects, bounds). Missions can include a feed with polygon, CoT type and callsign filters, and its data goes to the mission subscribers. Map layers (tiles, WMS, WMTS) are published to TAK clients and missions, and appear as base maps on the dashboard map. Missions, feeds and map layers are also shared over federation version 2.
- **Inputs**: extra listeners like the inputs of TAK Server, each with its own port, groups, sign-in method and map area: TLS, TCP, streaming TCP, UDP, multicast and QUIC (the `takstream` protocol newer ATAK versions use, with client certificates and an idle timeout). Add them under **Settings**, **Inputs** or with the TAK Server input API.
- **Single sign-on**: sign in to the dashboard with an OpenID Connect provider such as Keycloak, Microsoft Entra ID or Okta, and accept the provider's tokens from TAK clients and API scripts. Groups, the callsign and administrator rights can come from token claims.
- **Certificate revocation**: certificate revocation lists (PEM or DER, including the version 1 lists TAK Server's `makeCert.sh` and `revokeCert.sh` write) and OCSP, checked on every TLS port, QUIC, the HTTPS API and federation. Lists reload when the file changes; strict mode refuses certificates whose status cannot be determined.
- **Quality of service**: TAK Server style delivery and read rate rules that slow position reports as more devices connect, and flood protection that drops messages from devices sending too many.
- **Missions and retention**: who can create missions (by group), owner-only deletion, subscriber-only map items, separate retention for geo chat and data packages, keywords that are never deleted, a cron schedule for the cleanup, and archiving of inactive missions.
- **Web and security settings**: minimum TLS version and cipher suites, HSTS, CORS origins, extra response headers, session length, access and audit logs, and JSON logs.
- **API documentation**: an OpenAPI 3.1 description of every endpoint the server is running at `/v3/api-docs` (and `/v3/api-docs.yaml`), with an API explorer at `/swagger-ui/index.html` that works offline.
- **Web content**: files in the `webcontent` folder of the data directory are served from the web root, like TAK Server's web content folder, so WebTAK or your own pages can be hosted on the server. Folders can be limited to signed-in people or to members of certain groups under **Settings**, **Web and security**.
- **Access and delivery rules**: anonymous connections on the unencrypted ports can be turned off or put in a group of their own, strict groups deliver messages addressed to a person only when sender and receiver share a group, UDP input can be limited to chosen groups, and TAK Server's VBM settings stop device positions or chat from being relayed between devices and show a network classification marking on the dashboard.
- **Network and identity**: listen on one address only (`bind`), extra DNS names and addresses in the server certificate (`extraNames`), the dashboard map's tile source (`tileUrl`), and the log level.
- **Operations**: one binary, service on every operating system with restart on failure, crash-safe storage, automatic housekeeping, backups, built-in self-test.

## Link servers together

Linking lets devices on different servers see each other: an HQ server and field servers, two teams on their own servers, or a server in the cloud and one on a Raspberry Pi in a vehicle. Every link carries traffic both ways, and loop protection stops messages from echoing back.

**Two GolangTAKServer instances.** On the server the other one will connect to:

```sh
sudo golangtakserver peer invite field-team
```

It prints a link code. On the other server:

```sh
sudo golangtakserver peer join golangtakserver-link:...
```

The code carries the address, a client certificate and the certificate authority, so the link is encrypted and trusted in both directions with nothing else to set up. In the dashboard the same thing is under **Server links**, **Create a link code** and **Use a link code**. Add `--groups Blue` to either command to share only some groups. To cut the link, delete the `link-field-team` user on the first server. Send codes privately: anyone with a code can link to your server.

**Other servers and software.** Use **Server links**, **Add link** (or `golangtakserver peer add`) and choose what is on the other side:

| Other side | Link |
| --- | --- |
| TAK Server | Federation: turn it on under Server links and exchange CA certificates, or connect out with `fed2://HOST:9001` (version 2) or `fed://HOST:9000` (version 1). Or a TLS link to its port 8089 with a client certificate it issued. |
| OpenTAKServer | `tls://HOST:8089` with a certificate from OpenTAKServer, or `tcp://HOST:8088` on a trusted network |
| FreeTAKServer | `tcp://HOST:8087`, or `tls://HOST:8089` with a certificate |
| zyrntopo-tak-server and WebSocket software | `wss://HOST/` or `ws://HOST:PORT/` |
| Anything else that speaks CoT | `tcp://`, `tls://`, `udp://` or `ws://` |
| PyTAK scripts | `COT_URL=tcp://SERVER:8087`, or `tls://SERVER:8089` with `PYTAK_TLS_CLIENT_CERT` and `PYTAK_TLS_CLIENT_KEY` from a certificate package. For UDP on the same machine as GolangTAKServer use `udp+wo://SERVER:8087`, because PyTAK's two-way UDP mode takes over the port. |

**TAK Server federation.** To accept federates on both protocol versions:

```sh
golangtakserver config set federation.enabled true ports.federation 9000 ports.federationV2 9001
```

Give the other server this server's CA (`/api/ca.pem`) and add its CA under **Server links**, **Federation**. Version 2 also shares public missions, their files, logs, parent missions and expiration with TAK Server, both ways and including missions that existed before the link. Federated deletes are off unless you allow them (`federation.allowFederatedDelete`), and `federation.disableMissionFederation` turns mission sharing off.

More federation settings under **Server links**, **Federation**:

- **Federation certificate authorities**: per CA, the groups its federates' traffic goes to and comes from, the maximum hops, and token sign-in with how long tokens last.
- **Token sign-in**: federates on networks that break mutual TLS (for example TLS inspection) get a token for their certificate and connect with it instead, on port 9002 by default, like TAK Server.
- **Data packages to version 1 servers**: data packages sent to federates are pushed to their HTTPS port the way TAK Server does it; version 1 servers send theirs to port 8444.
- **File filter**: files with the listed extensions (`pref` by default) are not shared.
- **Reconnect catch-up**: federates that reconnect receive the missions' recent changes, or everything that changed while they were away.
- **Data feeds**: sharing data feeds with federates can be turned off.

## Federation hub

Turn on **Server links**, **Federation hub** to broker traffic between partner servers. Each partner links or federates with this server once, and rules decide whose traffic reaches whom, optionally limited to certain CoT types (for example only positions from partner A to partner B, everything from partner B to all). **Broker only** keeps federated traffic off this server's own devices. TAK Servers federate with the hub the usual way (federation v2 on port 9001, or v1 on 9000).

**Hub policy.** For the policy model of the TAK Federation Hub, add nodes and rules under **Hub policy**:

| Node | Matches |
| --- | --- |
| CA group | Every federate whose certificate a CA issued. **Interconnected** lets federates of the same CA share everything with each other, and **Token sign-in** lets them get a token instead of using mutual TLS. |
| Token group | Holders of hub tokens. Generate tokens there and give them to the other server's administrator; revoking a token disconnects whoever uses it. |
| Outgoing connection | A link or federation connection this server makes. |
| Single federate | One federate by name (names may end with `*`) or certificate fingerprint. |

Rules are one way, from one node to another, and filter by group like the hub: allow all messages, only messages in allowed groups, none in disallowed groups, or both, with group sets for groups used together, and optionally only some CoT types. **Refuse federates that do not match a node** turns away anyone outside the policy. The same policy is available at `/api/fedhub/policy`, with tokens under `/api/fedhub/nodes/ID/tokens` and current connections at `/api/fedhub/connections`.

## Clusters

Run several servers as one, for more devices or so a server can fail without taking everyone offline. Devices connect to any node with the same certificates and see everyone on every node. Users, groups, certificates, missions, files, devices, data packages and pending chats are shared, and live traffic passes between all nodes.

```sh
sudo golangtakserver cluster invite        # on the first server: prints a cluster code
sudo golangtakserver cluster join CODE     # on each new server
sudo golangtakserver cluster status
```

Or use **Server links**, **Cluster** in the dashboard. Join fresh servers: a new node takes the cluster's certificate authority and data. Nodes reach each other on the enrollment port (8446) over TLS. Put the nodes behind one DNS name with several addresses, or a TCP load balancer on 8089, so devices spread across them and move to another node if one stops. Settings such as ports and feeds stay per node.

## Video server

Publish a stream with a user name and password from this server:

```sh
ffmpeg -re -i video.mp4 -c copy -f rtsp rtsp://USER:PASSWORD@SERVER:8554/live/uas1
```

Drone apps, OBS and other encoders that only send RTMP use `rtmp://SERVER:1935/live/uas1?user=USER&pass=PASSWORD`. The stream appears in every TAK client's video list as `rtsp://SERVER:8554/live/uas1`. Watching over RTSP needs a user name and password too, as in `rtsp://USER:PASSWORD@SERVER:8554/live/uas1`, unless **Anyone can watch without signing in** is on. The stream is also on the dashboard under **Video**, and as HLS at `/api/video/live/live/uas1/index.m3u8`. Cameras that already serve RTSP can be added under **Video**, **Add pull source** and are relayed from the server. Ports, RTSPS and viewing or publishing without signing in are under **Settings**, **Video server**.

**Drones and encoders that send MPEG-TS.** Add a pull source with `udp://0.0.0.0:5600` (or a multicast address such as `udp://239.1.1.1:5600`) and point the ground station or encoder at the server. The video is republished like any other stream. When the stream carries MISB 0601 KLV telemetry, the drone appears on every TAK map with its heading, camera field of view, the point the camera looks at and the ground footprint, linked to the video. RTSP sources and publishers that include a KLV track work the same way. Turn this off under **Settings**, **Video server**, **Drone telemetry**.

## Calls

The dashboard's **Calls** page makes encrypted voice and video calls, one to one or in groups of up to eight, between people signed in to the dashboard on computers and phones. Calls connect directly between devices when they can; otherwise the built-in relay (STUN and TURN on UDP 3478, media on UDP 49160-49200) carries them, so calls work across mobile networks and firewalls. Anyone can call people who share a group with them; administrators can call everyone. Use the HTTPS dashboard (port 8446), since browsers only allow the camera and microphone on secure pages. Ports, the relay address and turning calls off are under **Settings**, **Calls**.

## Server plugins

A server plugin is any program you want running next to GolangTAKServer: a bot that answers in chat, a bridge to a dispatch or alerting system, a logger, a sensor feed. GolangTAKServer starts it with the server, restarts it if it stops (waiting a little longer each time, up to a minute), stops it on shutdown, and keeps its recent output for the dashboard.

```sh
sudo golangtakserver plugin add welcome /opt/plugins/welcome
sudo golangtakserver plugin list
sudo golangtakserver plugin logs welcome
```

Put `--` before plugin arguments that start with a dash: `golangtakserver plugin add notify /usr/bin/python3 -- /opt/notify.py --verbose`. Plugins can be written in any language. Each one gets its own user account (`plugin-NAME`) and these environment variables:

| Variable | Contents |
| --- | --- |
| `GOLANGTAKSERVER_URL` | Base URL of the REST API on this machine |
| `GOLANGTAKSERVER_STREAM_URL` | WebSocket URL of the live event stream (JSON, one event per message) |
| `GOLANGTAKSERVER_TOKEN` | API token: send it as `Authorization: Bearer TOKEN` |
| `GOLANGTAKSERVER_CA` | The server's CA certificate, for HTTPS |
| `GOLANGTAKSERVER_COT_TCP` | Address of the plain CoT TCP port, when it is on |
| `GOLANGTAKSERVER_PLUGIN`, `GOLANGTAKSERVER_PLUGIN_DATA` | The plugin's name, and a folder it can keep files in (also its working folder) |
| `GOLANGTAKSERVER_SERVER_NAME`, `GOLANGTAKSERVER_VERSION` | Server name and version |

The plugin account is a normal user, not an administrator. Add `--admin` to give it full access, and `--groups` to choose what it sees. With its token a plugin can read the event stream, send chat (`POST /api/chat`), place markers (`POST /api/markers`), and use everything else the dashboard uses.

**Packaged plugins.** A plugin folder or zip with a `plugin.json` installs in one step, from a folder, a zip file or an https link:

```sh
sudo golangtakserver plugin install ./statusboard
sudo golangtakserver plugin settings statusboard title="Team status"
sudo golangtakserver plugin uninstall statusboard
```

`plugin.json` names the program (per operating system if needed), describes the plugin, declares a settings form and says whether the plugin has web pages:

```json
{
  "name": "statusboard",
  "version": "1.0.0",
  "description": "Device status board",
  "command": "statusboard",
  "commands": { "windows": "statusboard.exe" },
  "http": true,
  "page": "Status board",
  "settings": [
    { "key": "title", "label": "Board title", "type": "text", "default": "Status board" },
    { "key": "staleMinutes", "label": "Stale after (minutes)", "type": "number", "default": "5" }
  ]
}
```

Setting types are `text`, `number`, `bool`, `secret`, `select` (with `options`) and `textarea`. Administrators change settings in the dashboard, which restarts the plugin with them; the plugin reads them as JSON from `GOLANGTAKSERVER_PLUGIN_SETTINGS`, and secrets are never shown again. A plugin with `"http": true` gets a private address in `GOLANGTAKSERVER_PLUGIN_HTTP`; its pages and API appear on the dashboard at `/plugins/NAME/` and in the menu, behind dashboard sign-in (`"adminOnly": true` limits them to administrators, and `"public": true` serves `/plugins/NAME/public/` without signing in). GolangTAKServer passes the signed-in user in the `X-GolangTAKServer-User`, `X-GolangTAKServer-Admin` and `X-GolangTAKServer-Groups` headers and never forwards session cookies or tokens to the plugin. TAK clients and tools that use TAK Server's plugin data API (`/Marti/api/plugins/NAME/submit` and `/submit/result`) reach the plugin's own `/submit` and `/submit/result` handlers with the same method, query and body.

**Writing plugins in Go.** The [`pkg/plugin`](pkg/plugin/plugin.go) package handles the connection: `plugin.Load()`, `Events` for the live stream with reconnects, `Chat`, `SendCoT`, `PlaceMarker`, `Do` for any API call, `Setting` for the settings form, `Serve` for web pages and `UserOf` for who is signed in. [`examples/plugins/welcome`](examples/plugins/welcome/main.go) greets new devices, and [`examples/plugins/statusboard`](examples/plugins/statusboard/main.go) adds a status board page to the dashboard. Plugins in other languages use the same environment variables and HTTP endpoints.

The dashboard (**Plugins and profiles**) shows each plugin's version, state, process and output, edits its settings, and can restart, enable or disable it. Plugins can only be installed, added or removed on the server itself, with the `golangtakserver plugin` command or in `config.json`, so a stolen dashboard password cannot be used to run programs on the server.

## Monitoring

Turn on **Settings**, **Monitoring** to serve Prometheus metrics at `/metrics` on the web ports: connected clients by type, messages in and out, rate-limited traffic, missions, files, users, video streams and viewers, memory, CPU and disk. Scrapers authenticate with the access token as a bearer token:

```yaml
scrape_configs:
  - job_name: golangtakserver
    scheme: http
    static_configs:
      - targets: ["SERVER:8080"]
    authorization:
      credentials: YOUR_TOKEN
```

**Amazon CloudWatch.** Under **Settings**, **Monitoring**, **Amazon CloudWatch**, the same metrics are sent to CloudWatch every minute (namespace `takserver` by default, like TAK Server), with counters sent as the change since the last send. Credentials come from the access key in the settings, the `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` environment variables, the shared credentials file (`AWS_PROFILE`), an ECS task role or the EC2 instance role; the region from the settings, `AWS_REGION` or the instance. The role needs `cloudwatch:PutMetricData`. The last send and any error are shown there and at `/api/metrics/cloudwatch`.

## Ports

| Port | Protocol | Use |
| --- | --- | --- |
| 8089 | TCP | TAK SSL (TLS) streaming |
| 8087 | TCP | TAK streaming, unencrypted |
| 8088 | TCP | Second unencrypted streaming port |
| 8087 | UDP | CoT datagrams |
| 8446 | TCP | Certificate enrollment and the dashboard over HTTPS (no client certificate) |
| 8443 | TCP | HTTPS API with client certificates (Marti API, Data Sync, update server) |
| 8080 | TCP | HTTP API and the dashboard |
| 8090 | TCP | CoT over WebSocket |
| 19023 | TCP | FreeTAKServer-compatible REST API |
| 9000 | TCP | Federation version 1 (off by default) |
| 9001 | TCP | Federation version 2, gRPC (off by default) |
| 9002 | TCP | Federation token sign-in (when turned on) |
| 8444 | TCP | Data packages from federation version 1 servers (when federation is on) |
| 8090 | UDP | QUIC streaming, when a QUIC input on this port is added (the port is set per input) |
| 64738 | TCP and UDP | Voice server (Mumble) |
| 3478 | UDP | Call relay (STUN and TURN) |
| 49160-49200 | UDP | Call relay media |
| 8554 | TCP | Video server, RTSP |
| 1935 | TCP | Video server, RTMP ingest |
| 8000, 8001 | UDP | Video server, RTP and RTCP |
| 5055 | TCP | Traccar Client phones, when an OsmAnd data feed is added |
| 10110 | UDP | AIS receivers sending NMEA, when an AIS data feed is added |
| 1883 | TCP | MQTT broker for Meshtastic gateway nodes (off by default) |
| 6969, 17012 | UDP | Multicast situational awareness (mesh) |

Set any port to 0 to turn that service off.

## Commands

| Command | Purpose |
| --- | --- |
| `golangtakserver` or `golangtakserver run` | Run in the current window |
| `golangtakserver install` / `uninstall [--purge]` | Install or remove the service, firewall rules and program |
| `golangtakserver start` / `stop` / `restart` / `status` | Control the service and show its state |
| `golangtakserver connect` / `qr [USER]` | Connection details and QR codes |
| `golangtakserver user list` / `add NAME` / `del NAME` / `passwd NAME` / `groups NAME` / `package NAME` | Manage users |
| `golangtakserver group list` / `add NAME` / `del NAME` | Manage groups |
| `golangtakserver peer list` / `invite NAME` / `join CODE` / `add NAME URL` / `del NAME` | Links to other servers |
| `golangtakserver plugin list` / `add NAME COMMAND` / `del NAME` / `restart NAME` / `logs NAME` | Server plugins |
| `golangtakserver config show` / `get KEY` / `set KEY VALUE` | Settings |
| `golangtakserver cert info` / `renew` / `import-ca CERT KEY` | Certificates |
| `golangtakserver logs [-f]` | Server log |
| `golangtakserver update [--check]` | Download the newest release, check its signature and checksum, install it and restart the service |
| `golangtakserver version` | Show the version |
| `golangtakserver selftest` | Test every port of the running server |
| `golangtakserver backup [FILE]` | Save settings, users, certificates and missions |
| `golangtakserver zerotier status` / `join NETWORK_ID` / `leave NETWORK_ID` | Install ZeroTier and join a virtual network |
| `golangtakserver tailscale status` / `up [AUTH_KEY]` / `down` | Install Tailscale and join your tailnet |
| `golangtakserver bench [--clients N] [--every S] [--duration S]` | Load test this or any TAK server with simulated clients: throughput, delivery and latency |

`golangtakserver help COMMAND` shows every option. Commands work whether the server is running or stopped. Add `--data DIR` to use another data directory.

Examples:

```sh
sudo golangtakserver user add alice --groups Blue --callsign ALPHA-1
sudo golangtakserver qr alice
sudo golangtakserver peer add hq tls://tak.example.org:8089 --user golangtakserver --password secret --trust /root/hq-ca.pem
sudo golangtakserver config set address tak.example.org
golangtakserver bench --host tak.example.org --clients 500 --duration 60
golangtakserver bench --tls --cert alice.p12 --trust truststore.p12 --clients 200
```

## Company certificate authority

Device certificates can come from an existing certificate authority instead of the server's own. Under **Settings**, **Certificates**, **External certificate authority**, choose Microsoft AD CS web enrollment (certsrv, with a certificate template and an account that may enroll, Basic authentication enabled) or a signing command that receives the request as PEM on standard input and prints the certificate and chain (for `certreq`, step-ca, HashiCorp Vault and similar). Enrollment, QR codes and data packages then hand out certificates from that CA, and devices presenting them are accepted. The server's own certificate and server links keep using the server's CA.

## Settings and data

| System | Data directory |
| --- | --- |
| Linux and BSD | `/var/lib/golangtakserver` |
| macOS | `/Library/Application Support/GolangTAKServer` |
| Windows | `C:\ProgramData\GolangTAKServer` |

Settings live in `config.json` in the data directory and can be changed in the dashboard (Settings), with `golangtakserver config set`, or by editing the file and restarting. The data directory also holds the certificate authority, users, files, missions, history and logs. Keep backups somewhere safe: they contain the CA private key.

To restore a backup on Linux, on the same or a new computer, install the same or a newer version there and put the backup in the place of its data directory. Devices keep their certificates and connect as before when the address stays the same.

```sh
sudo golangtakserver stop
sudo mv /var/lib/golangtakserver /var/lib/golangtakserver.before
sudo mkdir -m 700 /var/lib/golangtakserver
sudo unzip backup.zip -d /var/lib/golangtakserver
sudo golangtakserver start
```

A backup holds no logs and no message history, and holds uploaded files and data packages only when it was made with `golangtakserver backup --files` or **Download with files**.

## Security

- Change the generated administrator password after the first sign-in.
- Port 8087 (TCP), UDP input and the HTTP dashboard on 8080 are unencrypted. On untrusted networks install with `--no-anonymous`, give devices certificates, and use the dashboard on port 8446.
- Groups separate traffic: users only receive from their receive groups, and history, files, missions and video follow the same rules.
- On cloud servers also allow the ports in the provider's firewall or security group.
- Rate limits under **Settings**, **Storage and limits** cap how many messages each device can send and receive per second and how many new connections an address can open per minute. Chat, alerts, deletions, direct messages and server links are never limited.
- The server divides the memory it has, or the memory limit of its container, among connections, waiting messages, encrypted sign-ins and requests with their headers, searches and live video. It admits about 3,600 connections for each gigabyte, and at most half of them may be without a sign-in. When a share is full, the server refuses what does not fit, answers web requests with 503, and logs the reason. Set the environment variable `GOMEMLIMIT` (for example `GOMEMLIMIT=2GiB`) to give it less than the computer has.
- Certificates from other certificate authorities (federation partners, a company CA) can be checked against revocation lists and OCSP under **Settings**, **Certificates**, **Certificate revocation**. Certificates this server issued are checked against its own revocation list.
- **Settings**, **Web and security** sets the minimum TLS version (1.3 turns TLS 1.2 off) and the TLS 1.2 cipher suites for streaming, the dashboard and the API, and can turn on HSTS and audit logging.
- FIPS 140-3: set the environment variable `GODEBUG=fips140=on` for the server (in the service's environment when it runs as a service) to use Go's validated cryptographic module for TLS, QUIC, certificates and tokens; TLS then offers only approved cipher suites. The startup log and `/api/status` show `fips`. Protocols that require SHA-1 for purposes other than signatures (WebSocket handshakes, authenticator app codes, the call relay and the PKCS#12 files older ATAK versions read) keep working, as FIPS 140-3 allows.

## Translations

Dashboard translations are JSON files in `web/static/i18n`, one per language, mapping the English text to the translation. Text with `{n}` (a number) or `{x}` (a name) matches sentences built around those values, and a translation may put them in a different order as long as each kind appears as often as in the English. To add a language, add its file and an entry in the `LANGS` list at the top of `web/static/app.js`; `go test ./web` checks every file.

## Building from source

Requires Go 1.24 or newer.

```sh
cd GolangTAKServer
go build ./cmd/golangtakserver
go test ./...
sh scripts/build.sh 1.0.0
```

`ARCHITECTURE.md` maps the source tree and shows where to make common changes. The dashboard scripts are formatted with prettier using `.prettierrc.json` at the repository root.

`scripts/build.sh` (or `scripts/build.ps1` on Windows) cross-compiles release binaries for every supported system into `dist/` with a `SHA256SUMS` file. `go.mod` pins the go1.27.2 toolchain, which the `go` command downloads when the installed one is older.

## Security checks

`bash scripts/security-scan.sh` runs the checks below and exits non-zero on any finding. Everything runs locally: the vulnerability scanners download the public advisory databases and compare on the machine, and Opengrep reads its rules from a local checkout.

| Check | Tool |
|---|---|
| Known vulnerabilities reachable from the code, standard library included | govulncheck v1.8.0 |
| Known vulnerabilities in dependencies | OSV-Scanner v2.6.0, offline database |
| Secrets in the history and in staged and unstaged changes | Gitleaks v8.30.1 |
| Go security patterns, server and CLI scanned separately | gosec v2.29.0 |
| Code patterns in Go, the shell scripts, the Dockerfile and the dashboard | Opengrep v1.30.1 with the `semgrep/semgrep-rules` rules |
| Static analysis | staticcheck, go vet |

```sh
go install golang.org/x/vuln/cmd/govulncheck@v1.8.0
go install github.com/google/osv-scanner/v2/cmd/osv-scanner@v2.6.0
go install github.com/zricethezav/gitleaks/v8@v8.30.1
go install honnef.co/go/tools/cmd/staticcheck@master
d=$(mktemp -d) && cd "$d" && go mod init gosecbuild
go get github.com/securego/gosec/v2/cmd/gosec@v2.29.0 golang.org/x/tools@v0.51.0
go build -o "$(go env GOPATH)/bin/" github.com/securego/gosec/v2/cmd/gosec
```

gosec is built against golang.org/x/tools v0.51.0 because the version it ships with cannot read packages compiled by Go 1.27.2; the script fails when packages do not load. Opengrep is a release binary whose signature should be checked with cosign before first use. The rules are cloned to `~/tools/semgrep-rules` (or `SEMGREP_RULES`); they are licensed for internal use only and are not copied into this repository. CodeQL also runs on GitHub through the repository's default setup.

Reviewed findings are marked where they occur with `#nosec` or `nosemgrep` and a reason. Rule classes that were reviewed as a whole are skipped in the script:

- Ignored errors and integer conversions (G104, G115): the ignored errors are on close, deadline and cleanup paths, and lengths read by the protocol decoders are checked against the buffer before use.
- MD5, SHA-1 and 3DES (G401, G405, G501, G502, G505 and Opengrep's use-of-md5, use-of-sha1, use-of-DES): the WebSocket handshake, STUN and TURN credentials, RTSP digest sign-in, authenticator codes, PKCS#12 files that TAK clients can open and certificate key identifiers require them.
- `unsafe` (G103, use-of-unsafe-block): Windows API calls.
- File and directory modes (G301, G302, incorrect-default-permission): everything is inside the data directory, which is created with mode 0700.
- Paths and commands held in variables (G304, G204, dangerous-exec-command, dangerous-syscall-exec): fixed names under the data directory, validated plugin names and commands set by an administrator. gosec's taint rules for request data reaching a path, a command or a response (G703, G702, G705) stay on for the server, so no-direct-write-to-responsewriter is skipped too.
- Loop variable pointers (exported_loop_pointer): since Go 1.22 each iteration has its own variable. hidden-goroutine is a style rule.
- The CLI in `cmd/golangtakserver` also skips G404, G702, G703, G704 and G122: it runs as the operator, on paths, commands and URLs the operator gives it.
- Two files skip one rule each. `internal/aws/credentials.go` skips G704: it reads the container credential address from the AWS environment variables, as the AWS SDKs do, and accepts only https, loopback and the ECS and EKS credential addresses. `internal/server/log.go` skips G703: the log files are fixed names in the data directory, and gosec reaches them through every `io.Writer` call in the package.
- staticcheck's ST1005: some error messages start with a product name, such as Tailscale.

Trivy is not used: its releases, images and GitHub Action were compromised in March 2026 (GHSA-69fq-xp46-6x23).

## License

GolangTAKServer is under the [BSD Zero Clause License](LICENSE): use, copy, modify, sell or relicense it for any purpose. No attribution, copyright notice or project name is required.

It has no third-party Go modules. The dashboard embeds the Atkinson Hyperlegible Next and Atkinson Hyperlegible Mono fonts under the SIL Open Font License 1.1, whose text ships next to them in `web/static/fonts`. Binaries include the Go runtime and standard library (BSD-3-Clause).
