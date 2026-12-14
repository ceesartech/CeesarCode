#!/usr/bin/env bash
set -euo pipefail

if ! command -v openssl >/dev/null 2>&1; then
	echo "openssl is required to generate local TLS certificates" >&2
	exit 1
fi

TLS_DIR="${CQ_LOCAL_TLS_DIR:-${HOME}/.config/ceesarcode/local-tls}"
REPO_ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
if [[ "${TLS_DIR}" != /* || -L "${TLS_DIR}" || "${TLS_DIR}" == "${REPO_ROOT}" || "${TLS_DIR}" == "${REPO_ROOT}/"* ]]; then
	echo "Select an absolute, non-symlink TLS directory outside the repository" >&2
	exit 1
fi
umask 077
mkdir -p "${TLS_DIR}"
TLS_DIR="$(cd -- "${TLS_DIR}" && pwd -P)"
if [[ "${TLS_DIR}" == "${REPO_ROOT}" || "${TLS_DIR}" == "${REPO_ROOT}/"* || ! -O "${TLS_DIR}" ]]; then
	echo "The TLS directory must be owned by you and outside the repository" >&2
	exit 1
fi
chmod 700 "${TLS_DIR}"

CA_KEY="${TLS_DIR}/ca.key"
CA_CERT="${TLS_DIR}/ca.crt"
LEAF_KEY="${TLS_DIR}/localhost.key"
LEAF_CERT="${TLS_DIR}/localhost.crt"
for path in "${CA_KEY}" "${CA_CERT}" "${LEAF_KEY}" "${LEAF_CERT}"; do
	if [[ -L "${path}" || (-e "${path}" && (! -f "${path}" || ! -O "${path}")) ]]; then
		echo "Refusing to use an unexpected TLS file at ${path}" >&2
		exit 1
	fi
done

TMP_DIR="$(mktemp -d "${TLS_DIR}/.tmp.XXXXXX")"
cleanup() {
	rm -f -- "${TMP_DIR}/ca.cnf" "${TMP_DIR}/leaf.cnf" "${TMP_DIR}/localhost.csr" "${TMP_DIR}/ca.srl"
	rmdir -- "${TMP_DIR}"
}
trap cleanup EXIT

CA_CONF="${TMP_DIR}/ca.cnf"
cat >"${CA_CONF}" <<'EOF'
[req]
distinguished_name = dn
x509_extensions = v3_ca
prompt = no

[dn]
CN = CeesarCode Local Dev CA

[v3_ca]
basicConstraints = critical,CA:TRUE
keyUsage = critical,keyCertSign,cRLSign
subjectKeyIdentifier = hash
EOF

LEAF_CONF="${TMP_DIR}/leaf.cnf"
cat >"${LEAF_CONF}" <<'EOF'
[req]
distinguished_name = dn
req_extensions = v3_leaf
prompt = no

[dn]
CN = 127.0.0.1

[v3_leaf]
basicConstraints = critical,CA:FALSE
keyUsage = critical,digitalSignature,keyEncipherment
extendedKeyUsage = serverAuth
subjectAltName = IP:127.0.0.1
EOF

REUSED_CA=0
if [[ -f "${CA_KEY}" && -f "${CA_CERT}" ]] && openssl x509 -in "${CA_CERT}" -noout -checkend 86400 >/dev/null 2>&1; then
	REUSED_CA=1
else
	openssl genrsa -out "${CA_KEY}" 2048 2>/dev/null
	chmod 600 "${CA_KEY}"
	openssl req -x509 -new -nodes -key "${CA_KEY}" -sha256 -days 825 -config "${CA_CONF}" -out "${CA_CERT}"
	chmod 644 "${CA_CERT}"
fi

REUSED_LEAF=0
if [[ "${REUSED_CA}" -eq 1 && -f "${LEAF_KEY}" && -f "${LEAF_CERT}" ]] &&
	openssl x509 -in "${LEAF_CERT}" -noout -checkend 86400 >/dev/null 2>&1 &&
	openssl verify -CAfile "${CA_CERT}" "${LEAF_CERT}" >/dev/null 2>&1 &&
	openssl x509 -in "${LEAF_CERT}" -noout -ext subjectAltName 2>/dev/null | grep -q "IP Address:127.0.0.1"; then
	REUSED_LEAF=1
else
	LEAF_CSR="${TMP_DIR}/localhost.csr"
	openssl genrsa -out "${LEAF_KEY}" 2048 2>/dev/null
	chmod 600 "${LEAF_KEY}"
	openssl req -new -key "${LEAF_KEY}" -config "${LEAF_CONF}" -out "${LEAF_CSR}"
	openssl x509 -req -in "${LEAF_CSR}" -CA "${CA_CERT}" -CAkey "${CA_KEY}" -CAcreateserial \
		-CAserial "${TMP_DIR}/ca.srl" -out "${LEAF_CERT}" -days 397 -sha256 \
		-extfile "${LEAF_CONF}" -extensions v3_leaf 2>/dev/null
	chmod 644 "${LEAF_CERT}"
fi

chmod 600 "${CA_KEY}" "${LEAF_KEY}"
echo "Local TLS ready (ca_reused=${REUSED_CA}, leaf_reused=${REUSED_LEAF}):"
echo "  Public CA: ${CA_CERT}"
