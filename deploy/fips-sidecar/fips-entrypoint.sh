#!/bin/sh
# FIPS sidecar entrypoint: render fips.yaml from env, run dnsmasq, launch fips.
# Identity comes from FIPS_NSEC (hex or bech32; hanami's instance_key is hex),
# and a static peer (the remote we dial out to) from FIPS_PEER_*.
set -e

KEY="${FIPS_NSEC:?FIPS_NSEC required}"

PEERS="  []"
if [ -n "$FIPS_PEER_NPUB" ] && [ -n "$FIPS_PEER_ADDR" ]; then
	PEERS="  - npub: \"$FIPS_PEER_NPUB\"
    alias: \"${FIPS_PEER_ALIAS:-remote}\"
    addresses:
      - transport: ${FIPS_PEER_TRANSPORT:-udp}
        addr: \"$FIPS_PEER_ADDR\"
    connect_policy: auto_connect"
fi

mkdir -p /etc/fips
cat > /etc/fips/fips.yaml <<EOF
node:
  identity:
    nsec: "$KEY"

tun:
  enabled: true
  name: fips0
  mtu: ${FIPS_TUN_MTU:-1280}

dns:
  enabled: true
  bind_addr: "127.0.0.1"

transports:
  udp:
    bind_addr: "${FIPS_UDP_BIND:-0.0.0.0:2121}"
    mtu: ${FIPS_UDP_MTU:-1280}
  tcp:
    bind_addr: "${FIPS_TCP_BIND:-0.0.0.0:8443}"

peers:
$PEERS
EOF
chmod 600 /etc/fips/fips.yaml
echo "fips-sidecar: rendered /etc/fips/fips.yaml (peer=${FIPS_PEER_ADDR:-none})"

dnsmasq 2>/dev/null || echo "fips-sidecar: dnsmasq not started (ok for a dial-out client)"
exec fips -c /etc/fips/fips.yaml
