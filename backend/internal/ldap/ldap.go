// Package ldap 实现雅集对内网 LDAP 目录的最小客户端。
//
// 设计约束（见 docs/ldap.md）：
//   - 只走 LDAPS（或显式允许的 ldap:// 测试地址），证书校验失败即失败，不回落明文；
//   - 身份只按“目录实例标识 + 稳定条目 ID”识别，不按用户名、邮箱或 DN 合并；
//   - 服务账号只用于检索；用户凭据用独立连接完成 bind；
//   - 空密码在本地拒绝，绝不触发匿名 bind；
//   - 准入由目录组检索确认，失败不创建雅集账号。
package ldap

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	goldap "github.com/go-ldap/ldap/v3"
)

// Settings 是 LDAP 客户端配置。密码字段不得写入日志或审计。
type Settings struct {
	URL             string
	CAFile          string
	BindDN          string
	BindPassword    string
	BaseDN          string
	UserFilter      string
	UsernameAttr    string
	DisplayNameAttr string
	EmailAttr       string
	StableIDAttr    string
	GroupBaseDN     string
	GroupFilter     string
	InstanceID      string
	AllowInsecure   bool
	Timeout         time.Duration
}

// DirectoryUser 是目录验证通过后的最小身份信息。
type DirectoryUser struct {
	DN          string
	Username    string
	DisplayName string
	Email       string
	StableID    string
}

// ErrorKind 是调用方需要区分的行为类别。
type ErrorKind string

const (
	KindConfig              ErrorKind = "config"
	KindTLS                 ErrorKind = "tls"
	KindUnavailable         ErrorKind = "unavailable"
	KindInvalidCredentials  ErrorKind = "invalid_credentials"
	KindNotAdmitted         ErrorKind = "not_admitted"
	KindIdentityUnsupported ErrorKind = "identity_unsupported"
)

// Error 携带行为类别；底层错误只用于日志，不返回给浏览器。
type Error struct {
	Kind ErrorKind
	Err  error
}

func (e *Error) Error() string { return string(e.Kind) + ": " + e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

func errorf(kind ErrorKind, format string, args ...any) *Error {
	return &Error{Kind: kind, Err: fmt.Errorf(format, args...)}
}

// KindOf 返回错误类别；未知错误按不可用处理。
func KindOf(err error) ErrorKind {
	var le *Error
	if errors.As(err, &le) {
		return le.Kind
	}
	return KindUnavailable
}

const defaultTimeout = 10 * time.Second

// Service 是可复用的 LDAP 客户端配置。
type Service struct {
	settings Settings
	tls      *tls.Config
	hasCA    bool
}

// New 校验配置并准备 TLS 根证书。不会在构造阶段访问目录。
func New(s Settings) (*Service, error) {
	s.URL = strings.TrimSpace(s.URL)
	s.BaseDN = strings.TrimSpace(s.BaseDN)
	s.UserFilter = strings.TrimSpace(s.UserFilter)
	s.InstanceID = NormalizeInstanceID(s.InstanceID, s.URL, s.BaseDN)
	if s.URL == "" || s.BaseDN == "" {
		return nil, errorf(KindConfig, "LDAP URL 与 BaseDN 不能为空")
	}
	u, err := url.Parse(s.URL)
	if err != nil || u.Host == "" {
		return nil, errorf(KindConfig, "LDAP URL 无效")
	}
	if u.Scheme != "ldaps" && !(s.AllowInsecure && u.Scheme == "ldap") {
		return nil, errorf(KindConfig, "LDAP URL 必须是 ldaps://（仅测试可显式允许 ldap://）")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errorf(KindConfig, "LDAP URL 不能包含凭据、查询串或片段")
	}
	if s.UserFilter == "" {
		s.UserFilter = "(uid={username})"
	}
	if !strings.Contains(s.UserFilter, "{username}") {
		return nil, errorf(KindConfig, "LDAP_USER_FILTER 必须包含 {username} 占位符")
	}
	if s.StableIDAttr == "" {
		s.StableIDAttr = "entryUUID"
	}
	if s.UsernameAttr == "" {
		s.UsernameAttr = "uid"
	}
	if s.DisplayNameAttr == "" {
		s.DisplayNameAttr = "cn"
	}
	if s.EmailAttr == "" {
		s.EmailAttr = "mail"
	}
	if (s.GroupBaseDN == "") != (s.GroupFilter == "") {
		return nil, errorf(KindConfig, "LDAP_GROUP_BASE_DN 与 LDAP_GROUP_FILTER 必须同时配置或同时留空")
	}
	if s.GroupFilter != "" && !strings.Contains(s.GroupFilter, "{dn}") && !strings.Contains(s.GroupFilter, "{username}") {
		return nil, errorf(KindConfig, "LDAP_GROUP_FILTER 必须包含 {dn} 或 {username} 占位符")
	}
	if s.Timeout <= 0 {
		s.Timeout = defaultTimeout
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	hasCA := false
	if strings.TrimSpace(s.CAFile) != "" {
		pem, err := os.ReadFile(s.CAFile)
		if err != nil {
			return nil, errorf(KindConfig, "读取 LDAP CA 文件失败: %v", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errorf(KindConfig, "LDAP CA 文件不含有效 PEM 证书")
		}
		tlsCfg.RootCAs = pool
		hasCA = true
	}
	return &Service{settings: s, tls: tlsCfg, hasCA: hasCA}, nil
}

// NormalizeInstanceID 返回“目录实例标识”。默认由 URL 主机、端口与 BaseDN
// 归一化得到，不包含凭据；显式配置优先。
func NormalizeInstanceID(configured, rawURL, baseDN string) string {
	if v := strings.TrimSpace(configured); v != "" {
		return strings.ToLower(v)
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.ToLower(u.Host)
	if u.Port() == "" {
		port := "636"
		if u.Scheme == "ldap" {
			port = "389"
		}
		host = net.JoinHostPort(strings.ToLower(u.Hostname()), port)
	}
	base := strings.ToLower(strings.TrimSpace(baseDN))
	base = strings.TrimPrefix(base, " ")
	return fmt.Sprintf("%s://%s/%s", strings.ToLower(u.Scheme), host, base)
}

// InstanceID 返回归一化后的目录实例标识。
func (s *Service) InstanceID() string { return s.settings.InstanceID }

// HasTrustedCA 表示是否显式加载了目录 CA（便于验收脚本提示，不用于授权）。
func (s *Service) HasTrustedCA() bool { return s.hasCA }

// Authenticate 完成服务账号检索、准入校验与用户 bind。
// 返回的错误类别见 ErrorKind；调用方不得把底层错误原样返回浏览器。
func (s *Service) Authenticate(ctx context.Context, username, password string) (*DirectoryUser, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return nil, errorf(KindInvalidCredentials, "用户名或密码为空")
	}
	if len(password) > 1024 {
		return nil, errorf(KindInvalidCredentials, "密码过长")
	}
	conn, err := s.dial()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if s.settings.BindDN != "" {
		if err := conn.Bind(s.settings.BindDN, s.settings.BindPassword); err != nil {
			return nil, classifyBind(err, "服务账号 bind 失败")
		}
	}
	filter := strings.ReplaceAll(s.settings.UserFilter, "{username}", goldap.EscapeFilter(username))
	attrs := uniqueStrings(s.settings.UsernameAttr, s.settings.DisplayNameAttr,
		s.settings.EmailAttr, s.settings.StableIDAttr)
	req := goldap.NewSearchRequest(
		s.settings.BaseDN,
		goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, 2, int(s.settings.Timeout/time.Second), false,
		filter, attrs, nil,
	)
	res, err := conn.Search(req)
	if err != nil {
		return nil, errorf(KindUnavailable, "目录检索失败: %v", err)
	}
	if len(res.Entries) == 0 {
		return nil, errorf(KindInvalidCredentials, "目录中不存在匹配账号")
	}
	if len(res.Entries) > 1 {
		return nil, errorf(KindIdentityUnsupported, "用户名匹配到多个目录条目")
	}
	entry := res.Entries[0]
	if s.settings.GroupBaseDN != "" {
		ok, err := s.checkAdmission(conn, entry.DN, username)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errorf(KindNotAdmitted, "目录账号不在准入组内")
		}
	}
	stableID := normalizeStableID(s.settings.StableIDAttr, entry)
	if stableID == "" {
		return nil, errorf(KindIdentityUnsupported, "目录条目缺少稳定 ID 属性 %s", s.settings.StableIDAttr)
	}
	if err := s.verifyUserPassword(entry.DN, password); err != nil {
		return nil, err
	}
	dn := entry.DN
	return &DirectoryUser{
		DN:          dn,
		Username:    strings.TrimSpace(entry.GetAttributeValue(s.settings.UsernameAttr)),
		DisplayName: strings.TrimSpace(entry.GetAttributeValue(s.settings.DisplayNameAttr)),
		Email:       strings.TrimSpace(entry.GetAttributeValue(s.settings.EmailAttr)),
		StableID:    stableID,
	}, nil
}

func (s *Service) checkAdmission(conn *goldap.Conn, userDN, username string) (bool, error) {
	filter := s.settings.GroupFilter
	filter = strings.ReplaceAll(filter, "{dn}", goldap.EscapeFilter(userDN))
	filter = strings.ReplaceAll(filter, "{username}", goldap.EscapeFilter(username))
	req := goldap.NewSearchRequest(
		s.settings.GroupBaseDN,
		goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, 1, int(s.settings.Timeout/time.Second), false,
		filter, []string{"cn"}, nil,
	)
	res, err := conn.Search(req)
	if err != nil {
		return false, errorf(KindUnavailable, "目录准入检索失败: %v", err)
	}
	return len(res.Entries) > 0, nil
}

func (s *Service) verifyUserPassword(dn, password string) error {
	conn, err := s.dial()
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.Bind(dn, password); err != nil {
		return classifyBind(err, "用户 bind 失败")
	}
	return nil
}

func (s *Service) dial() (*goldap.Conn, error) {
	dialer := &net.Dialer{Timeout: s.settings.Timeout}
	conn, err := goldap.DialURL(s.settings.URL,
		goldap.DialWithDialer(dialer),
		goldap.DialWithTLSConfig(s.tls.Clone()),
	)
	if err != nil {
		if isTLSError(err) {
			return nil, errorf(KindTLS, "LDAPS 证书或主机名校验失败: %v", err)
		}
		return nil, errorf(KindUnavailable, "连接目录失败: %v", err)
	}
	conn.SetTimeout(s.settings.Timeout)
	return conn, nil
}

func classifyBind(err error, msg string) error {
	if goldap.IsErrorWithCode(err, goldap.LDAPResultInvalidCredentials) {
		return errorf(KindInvalidCredentials, "%s: %v", msg, err)
	}
	return errorf(KindUnavailable, "%s: %v", msg, err)
}

func isTLSError(err error) bool {
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var certInvalid x509.CertificateInvalidError
	var verify *tls.CertificateVerificationError
	return errors.As(err, &unknownAuthority) || errors.As(err, &hostname) ||
		errors.As(err, &certInvalid) || errors.As(err, &verify)
}

// normalizeStableID 读取稳定条目 ID。objectGUID（AD）是 16 字节二进制，
// 转成标准 GUID 文本；其它属性只做去空白与小写归一化。
func normalizeStableID(attr string, entry *goldap.Entry) string {
	raw := strings.TrimSpace(entry.GetAttributeValue(attr))
	if raw == "" {
		if b := entry.GetRawAttributeValue(attr); len(b) > 0 {
			raw = strings.TrimSpace(string(b))
		}
	}
	if raw == "" {
		return ""
	}
	if strings.EqualFold(attr, "objectGUID") {
		if b := entry.GetRawAttributeValue(attr); len(b) == 16 {
			return formatGUID(b)
		}
	}
	return strings.ToLower(raw)
}

func formatGUID(b []byte) string {
	h := hex.EncodeToString(b)
	return strings.ToLower(fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32]))
}

func uniqueStrings(in ...string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}
