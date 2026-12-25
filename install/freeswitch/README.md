# FreeSWITCH Installation for CallSign

This directory contains the FreeSWITCH installation script and minimal configuration templates for CallSign PBX.

## Quick Install

```bash
# Set your CallSign API URL
export CALLSIGN_API_URL="http://localhost:8080"

# Optional: Set SignalWire token for official packages
export SIGNALWIRE_TOKEN="your_token_here"

# Run installer as root
sudo -E ./install.sh
```

## What it does

1. **Installs FreeSWITCH** from SignalWire packages (with token) or system repos
2. **Configures mod_xml_curl** to fetch directory/dialplan from CallSign API
3. **Configures mod_event_socket** for ESL connections
4. **Sets up required modules** for PBX functionality

## Required Modules

The installer enables these FreeSWITCH modules:

| Module | Purpose |
|--------|---------|
| mod_xml_curl | Dynamic config from API |
| mod_event_socket | ESL connection |
| mod_sofia | SIP handling |
| mod_verto | WebRTC support |
| mod_conference | Conferencing |
| mod_callcenter | Queue/ACD |
| mod_voicemail | Voicemail |
| mod_lua | Scripting (optional) |

**Live transcription** also needs `mod_ws_bridge`, which streams a call's audio to CallSign. Distribution packages don't include it. The Docker image below builds it in; on a host install, build it from the `module/` folder of the module's repository (pinned in `docker/freeswitch/Dockerfile` as `WS_BRIDGE_COMMIT`) and add `<load module="mod_ws_bridge"/>` to `modules.conf.xml`. CallSign checks for it each time it connects to FreeSWITCH, and live transcription stays unavailable without it.

## Manual Configuration

If you prefer manual setup, configure these files:

### /etc/freeswitch/autoload_configs/xml_curl.conf.xml
```xml
<configuration name="xml_curl.conf" description="cURL XML Gateway">
  <bindings>
    <binding name="directory">
      <param name="gateway-url" value="http://YOUR_API:8080/api/freeswitch/directory" bindings="directory"/>
      <param name="gateway-credentials" value="freeswitch:YOUR_FREESWITCH_API_KEY"/>
      <param name="auth-scheme" value="basic"/>
    </binding>
    <binding name="dialplan">
      <param name="gateway-url" value="http://YOUR_API:8080/api/freeswitch/dialplan" bindings="dialplan"/>
      <param name="gateway-credentials" value="freeswitch:YOUR_FREESWITCH_API_KEY"/>
      <param name="auth-scheme" value="basic"/>
    </binding>
    <binding name="configuration">
      <param name="gateway-url" value="http://YOUR_API:8080/api/freeswitch/configuration" bindings="configuration"/>
      <param name="gateway-credentials" value="freeswitch:YOUR_FREESWITCH_API_KEY"/>
      <param name="auth-scheme" value="basic"/>
    </binding>
  </bindings>
</configuration>
```

The API rejects these requests unless the Basic Auth password is the API's
`FREESWITCH_API_KEY` (at least 16 characters; `configure.sh` generates it). The
API refuses to start without it, because these endpoints return SIP
credentials and gateway passwords. The Docker image sets the credentials from
the same variable.

### /etc/freeswitch/autoload_configs/event_socket.conf.xml
```xml
<configuration name="event_socket.conf" description="Socket Client">
  <settings>
    <param name="listen-ip" value="127.0.0.1"/>
    <param name="listen-port" value="8021"/>
    <param name="password" value="ClueCon"/>
  </settings>
</configuration>
```

## Verification

After installation, verify FreeSWITCH is running:

```bash
# Check service status
systemctl status freeswitch

# Connect to CLI
fs_cli

# Test ESL connection
fs_cli -x "status"
```

## Troubleshooting

```bash
# View logs
journalctl -u freeswitch -f

# Check module loading
fs_cli -x "module_exists mod_xml_curl"
fs_cli -x "module_exists mod_event_socket"

# Test API connectivity
curl http://localhost:8080/api/freeswitch/configuration
```

## Running FreeSWITCH in Docker instead

`docker-compose.yml` has an optional `freeswitch` service (image built from
`docker/freeswitch/Dockerfile`). It is off unless you enable its profile:

```bash
docker compose --profile freeswitch up -d --build
```

The image compiles FreeSWITCH, sofia-sip and spandsp from their public GitHub
releases (versions are build args at the top of the Dockerfile), so no
SignalWire token is needed. The first build takes roughly 15-40 minutes. It also builds `mod_ws_bridge` for live transcription, pinned to one commit of its repository (`WS_BRIDGE_COMMIT`). An existing `/etc/freeswitch` volume gets the module's load line added on the next start.

- Host networking, like the rest of the stack: SIP and RTP use the host's own
  addresses. Stop any FreeSWITCH installed on the host first.
- It bind-mounts the same host paths as the API: `/etc/freeswitch` (the API
  writes `sip_profiles/*.xml` there), `/var/lib/freeswitch`,
  `/var/log/freeswitch` and `/usr/share/freeswitch/sounds`.
- On first start an empty `/etc/freeswitch` is seeded from the vanilla tree plus
  the CallSign files in this directory, and empty sound folders are seeded from
  the image. `event_socket.conf.xml` and `xml_curl.conf.xml` are rewritten from
  `.env` on every start (`FREESWITCH_ESL_*`, `FREESWITCH_XML_CURL_URL`,
  `FREESWITCH_API_KEY`).

## How CallSign applies changes

| Change | What the API runs |
|--------|-------------------|
| Gateway created | `sofia profile <p> rescan` |
| Gateway edited (incl. renamed or moved) | `killgw <old>` on the old profile, wait until it is gone, then `rescan` the new profile. `rescan` alone never updates a loaded gateway |
| Gateway deleted or disabled | `sofia profile <p> killgw <name>` |
| Profile created or enabled | `reloadxml`, `sofia profile <p> start` |
| Profile disabled or deleted | `sofia profile <p> stop` (file removed). sofia refuses to stop a profile that has been up for under 10 s; the API waits the time it asks for and retries |
| Profile renamed | stop old, `reloadxml`, start new |
| Profile restart (button) | `reloadxml`, `sofia profile <p> restart reloadxml`; the API requires `?confirm=true` because a restart drops the profile's calls and registrations |
| Profile settings edited | `reloadxml` + `rescan`; the API answers `restart_required: true` because ports, IPs, TLS and codecs only apply on `sofia profile <p> restart`, which drops that profile's calls, so the admin triggers it |
