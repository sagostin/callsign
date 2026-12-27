# FreeSWITCH for CallSign, built from source (no SignalWire token needed).
#
#   docker compose --profile freeswitch build freeswitch     # ~15-40 min first time
#
# Build context is the repo root (the CallSign config templates live in
# install/freeswitch/etc/freeswitch).
#
# FreeSWITCH gets almost everything from the CallSign API at runtime:
#   - mod_xml_curl: directory (users, gateways), dialplan, and most
#     configuration sections (ivr, conference, callcenter, acl, ...)
#   - sip_profiles/*.xml: written by the API into the shared /etc/freeswitch
#   - outbound ESL: the dialplan `socket` app connects to ESL_OUTBOUND_ADDR
# so the image carries only static base config, seeded into /etc/freeswitch on
# first start by entrypoint.sh.
#
# Versions are git tags of the public repos; bump them together (FreeSWITCH's
# configure checks the minimum sofia-sip and spandsp versions).

ARG DEBIAN_RELEASE=bookworm

# ---------------------------------------------------------------- build ----
FROM debian:${DEBIAN_RELEASE}-slim AS build

ARG FREESWITCH_VERSION=v1.11.5
ARG SOFIA_SIP_VERSION=v1.13.20
ARG SPANDSP_VERSION=v3.1.2
ARG SOUNDS_VERSION=1.0.53
ARG MUSIC_VERSION=1.0.52
# More languages, by name as on files.freeswitch.org without the rate, e.g.
# "fr-ca-june-1.0.51 es-ar-mario-1.0.0" (docs/LANGUAGES.md)
ARG EXTRA_SOUNDS=""

RUN apt-get update && apt-get install -y --no-install-recommends \
        build-essential autoconf automake libtool libtool-bin pkg-config \
        git ca-certificates wget yasm nasm \
        libssl-dev libcurl4-openssl-dev libpcre2-dev libsqlite3-dev \
        libspeex-dev libspeexdsp-dev libedit-dev libldns-dev uuid-dev zlib1g-dev \
        libjpeg-dev libtiff-dev libopus-dev libsndfile1-dev \
        libshout-dev libmpg123-dev libmp3lame-dev flite1-dev \
        libminiupnpc-dev libnatpmp-dev libsrtp2-dev \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src

# Installed twice: into / so FreeSWITCH can link against them, and into
# /out so the runtime stage gets them.
RUN git clone --depth 1 --branch ${SOFIA_SIP_VERSION} https://github.com/freeswitch/sofia-sip.git \
    && cd sofia-sip && ./bootstrap.sh \
    && ./configure --prefix=/usr --with-glib=no --without-doxygen --disable-stun \
    && make -j"$(nproc)" && make install && make install DESTDIR=/out

RUN git clone --depth 1 --branch ${SPANDSP_VERSION} https://github.com/freeswitch/spandsp.git \
    && cd spandsp && ./bootstrap.sh \
    && ./configure --prefix=/usr \
    && make -j"$(nproc)" && make install && make install DESTDIR=/out

RUN git clone --depth 1 --branch ${FREESWITCH_VERSION} https://github.com/signalwire/freeswitch.git

# Only the modules CallSign uses (matches docker/freeswitch/modules.conf.xml)
COPY docker/freeswitch/build-modules.conf /src/freeswitch/modules.conf

RUN cd freeswitch && ./bootstrap.sh -j \
    && ./configure --prefix=/usr --sysconfdir=/etc --localstatedir=/var \
        --disable-libyuv --disable-libvpx --disable-debug \
    && make -j"$(nproc)" \
    && make install DESTDIR=/out \
    && mkdir -p /out/usr/share/freeswitch/conf \
    && cp -a conf/vanilla /out/usr/share/freeswitch/conf/vanilla

# mod_ws_bridge streams a call's audio over a WebSocket (live transcription,
# docs/LIVE_TRANSCRIPTION_DESIGN.md). Only the module/ folder of the repo is
# built (MIT). Pinned to a commit; bump it deliberately. Built against the
# FreeSWITCH just installed in /out, through a copy of its pkg-config file
# pointed there. No TLS: FreeSWITCH reaches the API on a private address.
ARG WS_BRIDGE_REPO=https://github.com/sagostin/fs_websocket_stream.git
ARG WS_BRIDGE_COMMIT=e87e24bc8c0386ed66e89e2bf822c94ac3e5e053
RUN apt-get update && apt-get install -y --no-install-recommends cmake libevent-dev \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /src/ws_bridge /tmp/fs-pc && cd /src/ws_bridge \
    && git init -q && git remote add origin "${WS_BRIDGE_REPO}" \
    && git fetch -q --depth 1 origin "${WS_BRIDGE_COMMIT}" && git checkout -q FETCH_HEAD \
    && sed -e 's#=/usr#=/out/usr#' /out/usr/lib/pkgconfig/freeswitch.pc > /tmp/fs-pc/freeswitch.pc \
    && cd module && mkdir build && cd build \
    && PKG_CONFIG_PATH=/tmp/fs-pc cmake -DCMAKE_BUILD_TYPE=Release .. \
    && make -j"$(nproc)" mod_ws_bridge \
    && install -m 0755 mod_ws_bridge.so /out/usr/lib/freeswitch/mod/mod_ws_bridge.so \
    && mkdir -p /out/usr/share/doc/mod-ws-bridge \
    && cp ../LICENSE /out/usr/share/doc/mod-ws-bridge/LICENSE

# Stock prompts and hold music, 8 kHz and 16 kHz (public, files.freeswitch.org)
RUN mkdir -p /out/usr/share/freeswitch/sounds && cd /out/usr/share/freeswitch/sounds \
    && for f in en-us-callie-8000-${SOUNDS_VERSION} en-us-callie-16000-${SOUNDS_VERSION} \
                music-8000-${MUSIC_VERSION} music-16000-${MUSIC_VERSION}; do \
         wget -q -O- "https://files.freeswitch.org/releases/sounds/freeswitch-sounds-$f.tar.gz" | tar xz || exit 1; \
       done \
    && for p in ${EXTRA_SOUNDS}; do \
         v="${p##*-}"; n="${p%-*}"; \
         for r in 8000 16000; do \
           wget -q -O- "https://files.freeswitch.org/releases/sounds/freeswitch-sounds-$n-$r-$v.tar.gz" | tar xz || exit 1; \
         done; \
       done

# Drop headers, static libs and pkg-config files from the runtime tree, and
# /var/run (a symlink to /run on Debian, so it cannot be copied over).
# make install also puts the vanilla config in /etc/freeswitch; it must not
# be in the image, or the entrypoint would see a configured tree and never
# seed CallSign's (vanilla is kept under /usr/share/freeswitch/conf/vanilla).
RUN rm -rf /out/usr/include /out/usr/lib/pkgconfig /out/usr/lib/*/pkgconfig \
    && find /out -name '*.a' -delete && find /out -name '*.la' -delete \
    && rm -rf /out/var/run \
    && rm -rf /out/etc/freeswitch

# -------------------------------------------------------------- runtime ----
FROM debian:${DEBIAN_RELEASE}-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates curl libssl3 libcurl4 libpcre2-8-0 libsqlite3-0 \
        libspeex1 libspeexdsp1 libedit2 libldns3 libuuid1 zlib1g \
        libjpeg62-turbo libtiff6 libopus0 libsndfile1 \
        libshout3 libmpg123-0 libmp3lame0 libflite1 \
        libminiupnpc17 libnatpmp1 libsrtp2-1 \
        libevent-2.1-7 libevent-pthreads-2.1-7 \
    && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/ /

# Fail the build if anything FreeSWITCH loads is missing a shared library
RUN ldconfig \
    && missing=$(for f in /usr/bin/freeswitch /usr/bin/fs_cli /usr/lib/freeswitch/mod/*.so; do \
         ldd "$f" | grep 'not found' | sed "s|^|$f: |"; done) \
    && if [ -n "$missing" ]; then echo "$missing" >&2; exit 1; fi

# Keep the stock sounds aside: /usr/share/freeswitch/sounds is bind-mounted
# from the host (shared with the API for uploaded media) and seeded from here.
RUN mkdir -p /run/freeswitch /usr/share/callsign && cp -a /usr/share/freeswitch/sounds /usr/share/callsign/sounds

# CallSign base config (freeswitch.xml, vars.xml, autoload_configs) layered
# over the vanilla tree by entrypoint.sh on first start.
COPY install/freeswitch/etc/freeswitch /usr/share/callsign/freeswitch-conf
COPY docker/freeswitch/modules.conf.xml /usr/share/callsign/freeswitch-conf/autoload_configs/modules.conf.xml
COPY docker/freeswitch/entrypoint.sh /usr/local/bin/callsign-freeswitch
RUN chmod 0755 /usr/local/bin/callsign-freeswitch

# /etc/freeswitch is shared with the API container (it writes sip_profiles/).
# /var/lib/freeswitch holds mod_db, recordings, storage (voicemail, faxes).
VOLUME ["/etc/freeswitch", "/var/lib/freeswitch", "/var/log/freeswitch"]

ENTRYPOINT ["/usr/local/bin/callsign-freeswitch"]
CMD ["/usr/bin/freeswitch", "-nonat", "-nc", "-nf"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD /usr/bin/fs_cli -P "${FREESWITCH_ESL_PORT:-8021}" -p "${FREESWITCH_ESL_PASSWORD:-ClueCon}" -x status >/dev/null || exit 1
