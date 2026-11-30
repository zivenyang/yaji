#!/bin/sh
# Mock LDAP 入口：渲染 slapd.conf、生成合成目录、只监听 LDAPS。
# 证书由宿主机 scripts/test-ca.sh 生成后只读挂载到 /certs。
set -eu

BASE_DN="${LDAP_BASE_DN:-dc=intranet,dc=test}"
ADMIN_DN="${LDAP_ADMIN_DN:-cn=admin,${BASE_DN}}"
ADMIN_PASSWORD="${LDAP_ADMIN_PASSWORD:-mock-ldap-admin-pass-123}"
SVC_PASSWORD="${LDAP_SVC_PASSWORD:-mock-ldap-svc-pass-123}"
USER_PASSWORD="${LDAP_USER_PASSWORD:-mock-ldap-user-pass-123}"
DATA_DIR="${LDAP_DATA_DIR:-/var/lib/openldap/openldap-data}"
CONF=/etc/openldap/slapd.conf

for f in /certs/ca.crt /certs/ldap.intranet.test.crt /certs/ldap.intranet.test.key; do
  if [ ! -f "$f" ]; then
    echo "缺少测试证书：$f（先运行 bash scripts/test-ca.sh）" >&2
    exit 1
  fi
done

# 容器以 root 启动，把只读挂载的证书复制到可读位置并交给 openldap 用户；
# 避免宿主机 0600 test key 在容器内不可读。
mkdir -p /etc/openldap/certs
cp /certs/ca.crt /certs/ldap.intranet.test.crt /certs/ldap.intranet.test.key /etc/openldap/certs/
chown ldap:ldap /etc/openldap/certs/*
chmod 0644 /etc/openldap/certs/ca.crt /etc/openldap/certs/ldap.intranet.test.crt
chmod 0600 /etc/openldap/certs/ldap.intranet.test.key

hash() { slappasswd -s "$1" -h '{SSHA}'; }

cat >"$CONF" <<EOF
include /etc/openldap/schema/core.schema
include /etc/openldap/schema/cosine.schema
include /etc/openldap/schema/inetorgperson.schema

pidfile /run/slapd/slapd.pid
argsfile /run/slapd/slapd.args
modulepath /usr/lib/openldap
moduleload back_mdb.so

TLSCertificateFile /etc/openldap/certs/ldap.intranet.test.crt
TLSCertificateKeyFile /etc/openldap/certs/ldap.intranet.test.key
TLSCACertificateFile /etc/openldap/certs/ca.crt
TLSVerifyClient never

database mdb
maxsize 1073741824
suffix "${BASE_DN}"
rootdn "${ADMIN_DN}"
rootpw $(hash "$ADMIN_PASSWORD")
directory ${DATA_DIR}
index objectClass eq

access to attrs=userPassword
    by self write
    by anonymous auth
    by * none
access to *
    by * read
EOF

if [ ! -f "$DATA_DIR/data.mdb" ]; then
  cat >/etc/openldap/seed.ldif <<EOF
dn: ${BASE_DN}
objectClass: top
objectClass: dcObject
objectClass: organization
o: Yaji Intranet Test Directory
dc: intranet

dn: ou=people,${BASE_DN}
objectClass: organizationalUnit
ou: people

dn: ou=groups,${BASE_DN}
objectClass: organizationalUnit
ou: groups

dn: cn=svc,${BASE_DN}
objectClass: organizationalRole
objectClass: simpleSecurityObject
cn: svc
description: Yaji read-only service account for LDAP acceptance
userPassword: $(hash "$SVC_PASSWORD")

dn: uid=alice,ou=people,${BASE_DN}
objectClass: inetOrgPerson
uid: alice
cn: Alice Zhang
sn: Zhang
mail: alice@intranet.test
userPassword: $(hash "$USER_PASSWORD")

dn: uid=binder,ou=people,${BASE_DN}
objectClass: inetOrgPerson
uid: binder
cn: Binder User
sn: Binder
mail: binder@intranet.test
userPassword: $(hash "$USER_PASSWORD")

# 与本地开发账号同名，用于验证“同名不自动合并”。
dn: uid=linjian,ou=people,${BASE_DN}
objectClass: inetOrgPerson
uid: linjian
cn: Directory Linjian
sn: Linjian
mail: linjian@intranet.test
userPassword: $(hash "$USER_PASSWORD")

# 与本地账号同邮箱，用于验证“同邮箱不自动合并”。
dn: uid=mirror,ou=people,${BASE_DN}
objectClass: inetOrgPerson
uid: mirror
cn: Mirror User
sn: Mirror
mail: linjian@example.invalid
userPassword: $(hash "$USER_PASSWORD")

# 不在准入组内，用于验证准入拒绝。
dn: uid=bob,ou=people,${BASE_DN}
objectClass: inetOrgPerson
uid: bob
cn: Bob Outside
sn: Bob
mail: bob@intranet.test
userPassword: $(hash "$USER_PASSWORD")

dn: cn=yaji-users,ou=groups,${BASE_DN}
objectClass: groupOfNames
cn: yaji-users
member: cn=svc,${BASE_DN}
member: uid=alice,ou=people,${BASE_DN}
member: uid=binder,ou=people,${BASE_DN}
member: uid=linjian,ou=people,${BASE_DN}
member: uid=mirror,ou=people,${BASE_DN}
EOF
  chown -R ldap:ldap "$DATA_DIR"
  slapadd -f "$CONF" -l /etc/openldap/seed.ldif >/dev/null
fi

chown -R ldap:ldap "$DATA_DIR" /run/slapd
echo "Mock LDAP 启动：ldaps://0.0.0.0:1636 base=${BASE_DN}（合成账号，非组织目录）"
exec slapd -f "$CONF" -h "ldaps://0.0.0.0:1636" -d 256 -u ldap -g ldap
