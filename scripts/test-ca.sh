#!/usr/bin/env bash
# 生成内网验收专用的测试 CA 与服务器证书。
#
# 这些证书只用于本机/隔离验收网络，不是组织 CA，也不得进入正式发行包。
# 默认输出到 deploy/test-ca/（已被 .gitignore 忽略），包含：
#   ca.crt / ca.key                  测试根 CA
#   yaji.intranet.test.crt|.key      主站/前端
#   preview.intranet.test.crt|.key   独立预览站
#   gitea.intranet.test.crt|.key     HTTPS Gitea 测试源
#   ldap.intranet.test.crt|.key      Mock LDAP (LDAPS)
#
# 用法：bash scripts/test-ca.sh [--out DIR]
# 已存在的 CA 与证书会复用；缺失的才生成。重复执行不会改变已有证书。
set -euo pipefail

OUT="deploy/test-ca"
if [[ "${1:-}" == "--out" ]]; then
  OUT="${2:?--out 需要目录参数}"
fi
mkdir -p "$OUT"
cd "$OUT"

if [[ -f ca.crt && -f ca.key ]]; then
  echo "复用已有测试 CA：$(pwd)/ca.crt"
else
  openssl req -x509 -newkey rsa:3072 -sha256 -days 825 -nodes \
    -keyout ca.key -out ca.crt \
    -subj "/CN=Yaji Intranet Test CA/O=Yaji Intranet Acceptance Test" \
    -addext "basicConstraints=critical,CA:TRUE,pathlen:0" \
    -addext "keyUsage=critical,keyCertSign,cRLSign" \
    -addext "subjectKeyIdentifier=hash" >/dev/null 2>&1
  chmod 600 ca.key
  echo "已生成测试 CA：$(pwd)/ca.crt"
fi

issue() { # issue <name> <dns...>
  local name="$1"
  shift
  if [[ -f "$name.crt" && -f "$name.key" ]]; then
    echo "复用证书：$name.crt"
    return
  fi
  local san="" dns
  for dns in "$@"; do
    san+="DNS:${dns},"
  done
  san+="IP:127.0.0.1,IP:::1"
  cat >"$name.ext" <<EOF
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=${san}
subjectKeyIdentifier=hash
authorityKeyIdentifier=keyid,issuer
EOF
  openssl req -newkey rsa:2048 -sha256 -nodes -keyout "$name.key" -out "$name.csr" \
    -subj "/CN=${1}/O=Yaji Intranet Acceptance Test" >/dev/null 2>&1
  openssl x509 -req -in "$name.csr" -CA ca.crt -CAkey ca.key -CAcreateserial \
    -days 825 -sha256 -extfile "$name.ext" -out "$name.crt" >/dev/null 2>&1
  rm -f "$name.csr" "$name.ext"
  chmod 600 "$name.key"
  echo "已签发证书：$name.crt（SAN：$*）"
}

# 独立的“错误 CA”，只用于验证证书不受信时必须失败（不得降级 HTTP）。
if [[ ! -f wrong-ca.crt || ! -f wrong-ca.key ]]; then
  openssl req -x509 -newkey rsa:2048 -sha256 -days 825 -nodes \
    -keyout wrong-ca.key -out wrong-ca.crt \
    -subj "/CN=Yaji Wrong Test CA (negative test only)" >/dev/null 2>&1
  chmod 600 wrong-ca.key
  echo "已生成错误测试 CA（负例用）：wrong-ca.crt"
fi

issue yaji.intranet.test yaji.intranet.test localhost
issue preview.intranet.test preview.intranet.test
issue gitea.intranet.test gitea.intranet.test
# Gitea 容器以非 root 的 git 用户读取证书；仅测试私钥放宽为 0644（测试专用）。
chmod 0644 gitea.intranet.test.key
issue ldap.intranet.test ldap.intranet.test

cat >"README.txt" <<'EOF'
本目录是 scripts/test-ca.sh 生成的测试 CA 与证书，仅用于内网验收。
不要把 ca.key、*.key 或证书打进正式发行包；正式环境使用组织 CA / 运维提供的证书。
EOF
echo "测试 CA 就绪：$(pwd)"
