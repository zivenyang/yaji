# 仅用于本地/内网验收的 Mock LDAP（OpenLDAP on Alpine，arm64/amd64 原生）。
# 不是组织目录，不进入正式发行包；合成账号与测试 CA 只用于验收。
# syntax=docker/dockerfile:1
FROM alpine:3.20

RUN apk add --no-cache openldap openldap-back-mdb openssl
COPY entrypoint.sh /usr/local/bin/mock-ldap-entrypoint
RUN chmod 0755 /usr/local/bin/mock-ldap-entrypoint && \
    mkdir -p /var/lib/openldap/openldap-data /run/slapd && \
    chown -R ldap:ldap /var/lib/openldap /run/slapd

EXPOSE 1636
ENTRYPOINT ["/usr/local/bin/mock-ldap-entrypoint"]
