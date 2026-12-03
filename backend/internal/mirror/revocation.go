package mirror

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"yaji/internal/httpx"
)

// 本文件实现镜像的“权威分发判定”持久化与代次比较（P2 §7 / AR-4）：
//
//   - 拒绝按作用域记录：work（packument 404/410，整包）、bytes（匿名分发 403
//     download_disabled，整包所有版本的字节）、version（精确 manifest 404/410，该版本）；
//   - 拒绝先于清理生效：内存生效 → 原子落盘 → 清理缓存，清理失败不解除拒绝；
//   - 每个作品维护单调代次；回源提交必须校验代次，较晚到达的较早响应不能复活缓存；
//   - 恢复只认“拒绝之后的权威精确版允许结果”（manifest 200/304），packument 200
//     或摘要相同都不能批量恢复版本字节。
const (
	decisionFileName    = "distribution-decisions.json"
	decisionFileVersion = 1

	refusalScopeWork    = "work"
	refusalScopeBytes   = "bytes"
	refusalScopeVersion = "version"

	// refusalBodyLimit 限制持久化的 origin 错误体大小，避免判定文件膨胀。
	refusalBodyLimit = 8 << 10
)

// errStaleFetch 表示回源响应到达时已有更晚的权威判定（或清理）提交，
// 该响应属于“较早的观察”，不得写入缓存。
var errStaleFetch = errors.New("mirror stale fetch response")

// refusal 是最近一次权威拒绝的持久化快照。
type refusal struct {
	Scope       string    `json:"scope"`
	Package     string    `json:"package"`
	Version     string    `json:"version,omitempty"`
	Status      int       `json:"status"`
	Code        string    `json:"code,omitempty"`
	Body        []byte    `json:"body,omitempty"`
	ContentType string    `json:"contentType,omitempty"`
	Generation  uint64    `json:"generation"`
	ObservedAt  time.Time `json:"observedAt"`
}

// versionDecision 是按精确版本记录的权威判定进度。
type versionDecision struct {
	Refusal             *refusal   `json:"refusal,omitempty"`
	Confirmed           bool       `json:"confirmed,omitempty"`
	ConfirmedGeneration uint64     `json:"confirmedGeneration,omitempty"`
	CheckedAt           *time.Time `json:"checkedAt,omitempty"`
}

// packageDecision 是单个作品的判定状态；Generation 单调递增并持久化。
type packageDecision struct {
	Generation         uint64                      `json:"generation"`
	PackumentConfirmed bool                        `json:"packumentConfirmed,omitempty"`
	Work               *refusal                    `json:"work,omitempty"`
	Bytes              *refusal                    `json:"bytes,omitempty"`
	BytesFloor         uint64                      `json:"bytesFloor,omitempty"`
	Versions           map[string]*versionDecision `json:"versions,omitempty"`
}

type decisionFile struct {
	Version  int                         `json:"version"`
	Packages map[string]*packageDecision `json:"packages"`
}

// fetchEpoch 是一次回源开始时的清理代次与判定代次；提交时必须两者都未变化。
type fetchEpoch struct {
	pkg       string
	purge     uint64
	decisions uint64
}

// loadDecisions 读取持久化判定；文件损坏时拒绝启动（fail-closed），
// 不能带着无法确认的撤销状态继续服务。
func loadDecisions(path string) (map[string]*packageDecision, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]*packageDecision{}, nil
		}
		return nil, fmt.Errorf("读取镜像分发判定失败: %w", err)
	}
	if len(raw) == 0 {
		return map[string]*packageDecision{}, nil
	}
	var file decisionFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("镜像分发判定损坏（%s）：%w", filepath.Base(path), err)
	}
	if file.Version != decisionFileVersion {
		return nil, fmt.Errorf("镜像分发判定版本不支持：%d", file.Version)
	}
	out := make(map[string]*packageDecision, len(file.Packages))
	validate := func(pkg, scope string, rec *refusal) error {
		if rec == nil {
			return nil
		}
		if rec.Scope != scope {
			return fmt.Errorf("镜像分发判定作用域损坏：%s", pkg)
		}
		switch rec.Status {
		case http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		default:
			return fmt.Errorf("镜像分发判定状态码损坏：%s=%d", pkg, rec.Status)
		}
		return nil
	}
	for pkg, st := range file.Packages {
		if pkg == "" || st == nil {
			return nil, fmt.Errorf("镜像分发判定条目损坏：%q", pkg)
		}
		if err := validate(pkg, refusalScopeWork, st.Work); err != nil {
			return nil, err
		}
		if err := validate(pkg, refusalScopeBytes, st.Bytes); err != nil {
			return nil, err
		}
		for version, vs := range st.Versions {
			if version == "" || vs == nil {
				return nil, fmt.Errorf("镜像分发判定版本条目损坏：%s@%q", pkg, version)
			}
			if err := validate(pkg+"@"+version, refusalScopeVersion, vs.Refusal); err != nil {
				return nil, err
			}
		}
		out[pkg] = st
	}
	return out, nil
}

// packageGenerationLocked 返回作品当前判定代次（调用方持 decisionMu）。
func (s *Server) packageGenerationLocked(pkg string) uint64 {
	if st := s.decisions[pkg]; st != nil {
		return st.Generation
	}
	return 0
}

// packageGeneration 返回作品当前判定代次。
func (s *Server) packageGeneration(pkg string) uint64 {
	s.decisionMu.Lock()
	defer s.decisionMu.Unlock()
	return s.packageGenerationLocked(pkg)
}

// decisionLocked 返回（必要时创建）作品判定状态（调用方持 decisionMu）。
func (s *Server) decisionLocked(pkg string) *packageDecision {
	st := s.decisions[pkg]
	if st == nil {
		st = &packageDecision{Versions: map[string]*versionDecision{}}
		s.decisions[pkg] = st
	}
	if st.Versions == nil {
		st.Versions = map[string]*versionDecision{}
	}
	return st
}

// persistDecisionsLocked 原子落盘全部判定（调用方持 decisionMu）。
func (s *Server) persistDecisionsLocked() error {
	file := decisionFile{Version: decisionFileVersion, Packages: s.decisions}
	raw, err := json.Marshal(file)
	if err != nil {
		return fmt.Errorf("编码镜像分发判定失败: %w", err)
	}
	raw = append(raw, '\n')
	persist := s.persistDecisions
	if persist == nil {
		persist = writeFileAtomic
	}
	if err := persist(s.decisionPath, raw, 0o640); err != nil {
		s.decisionsDirty = true
		return fmt.Errorf("持久化镜像分发判定失败: %w", err)
	}
	s.decisionsDirty = false
	return nil
}

// persistDecisionsBestEffort 在同步轮次结束时批量落盘判定进度（失败只记日志）。
func (s *Server) persistDecisionsBestEffort() {
	s.decisionMu.Lock()
	defer s.decisionMu.Unlock()
	if !s.decisionsDirty {
		return
	}
	if err := s.persistDecisionsLocked(); err != nil {
		s.logger.Error("批量持久化镜像分发判定失败，下一轮将重新确认", "error", err)
	}
}

// persistDecisionsLockedLog 尝试落盘并记录失败；返回错误供调用方决定清理策略。
func (s *Server) persistDecisionsLockedLog(scope, pkg, version string) error {
	if err := s.persistDecisionsLocked(); err != nil {
		s.logger.Error("持久化镜像分发判定失败，拒绝仍在内存生效", "scope", scope, "package", pkg, "version", version, "error", err)
		return err
	}
	return nil
}

// beginFetch 在 purge 进行时等待，并记录本次回源开始时的清理代次与判定代次。
func (s *Server) beginFetch(pkg string) fetchEpoch {
	purge := s.purgeEpochFor(pkg)
	s.decisionMu.Lock()
	gen := s.packageGenerationLocked(pkg)
	s.decisionMu.Unlock()
	return fetchEpoch{pkg: pkg, purge: purge, decisions: gen}
}

// withFetchEpoch 在同一组锁内校验清理代次与判定代次后提交缓存写入：
// purge 之后或更晚的权威判定之后的旧响应一律丢弃。
func (s *Server) withFetchEpoch(pkg string, epoch fetchEpoch, fn func() error) error {
	s.purgeMu.Lock()
	defer s.purgeMu.Unlock()
	for s.purging[pkg] {
		s.purgeCond.Wait()
	}
	if s.purgeEpochs[pkg] != epoch.purge {
		return errPurgeRace
	}
	s.decisionMu.Lock()
	defer s.decisionMu.Unlock()
	if s.packageGenerationLocked(pkg) != epoch.decisions {
		return errStaleFetch
	}
	return fn()
}

// newRefusal 从 origin 响应构造拒绝记录。
func (s *Server) newRefusal(scope, pkg, version string, generation uint64, resp *originResponse) *refusal {
	body := resp.Body
	if len(body) > refusalBodyLimit {
		body = body[:refusalBodyLimit]
	}
	return &refusal{
		Scope:       scope,
		Package:     pkg,
		Version:     version,
		Status:      resp.Status,
		Code:        parseOriginErrorCode(resp.Body),
		Body:        append([]byte(nil), body...),
		ContentType: resp.ContentType,
		Generation:  generation,
		ObservedAt:  s.now(),
	}
}

// sameRefusal 判断两次拒绝是否为对同一对象、同一结果的重复观察。
func sameRefusal(a, b *refusal) bool {
	if a == nil || b == nil {
		return false
	}
	return a.Scope == b.Scope && a.Status == b.Status && a.Code == b.Code
}

// recordRefusal 记录一次权威拒绝：内存生效 → 原子落盘（失败仍拒绝）→ 由调用方清理。
//
// tok 是取得该响应的回源代次：若期间已有更晚的判定提交，说明本响应属于较早观察，
// 不再记录（返回当前已知拒绝副本），避免旧响应覆盖新结论。
func (s *Server) recordRefusal(tok *fetchEpoch, scope, pkg, version string, resp *originResponse) *refusal {
	s.decisionMu.Lock()
	defer s.decisionMu.Unlock()
	cur := s.packageGenerationLocked(pkg)
	if tok != nil && tok.decisions != cur {
		if existing := s.activeRefusalLocked(pkg, version); existing != nil {
			return cloneRefusal(existing)
		}
		return nil
	}
	st := s.decisionLocked(pkg)
	var existing *refusal
	switch scope {
	case refusalScopeWork:
		existing = st.Work
	case refusalScopeBytes:
		existing = st.Bytes
	case refusalScopeVersion:
		if vs := st.Versions[version]; vs != nil {
			existing = vs.Refusal
		}
	}
	if existing != nil && existing.Generation == cur &&
		sameRefusal(existing, s.newRefusal(scope, pkg, version, cur, resp)) {
		// 重复观察：不推进代次；更新观察/检查时间便于诊断（best-effort）。
		now := s.now()
		existing.ObservedAt = now
		if scope == refusalScopeVersion {
			if vs := st.Versions[version]; vs != nil {
				vs.CheckedAt = &now
			}
		}
		s.decisionsDirty = true
		return cloneRefusal(existing)
	}
	st.Generation = cur + 1
	rec := s.newRefusal(scope, pkg, version, st.Generation, resp)
	switch scope {
	case refusalScopeWork:
		st.Work = rec
		st.PackumentConfirmed = false
		if rec.Generation > st.BytesFloor {
			st.BytesFloor = rec.Generation
		}
	case refusalScopeBytes:
		st.Bytes = rec
		if rec.Generation > st.BytesFloor {
			st.BytesFloor = rec.Generation
		}
		// 字节拒绝覆盖整个作品：所有版本确认都必须晚于该代次。
		for _, vs := range st.Versions {
			vs.Confirmed = false
		}
	case refusalScopeVersion:
		vs := st.Versions[version]
		if vs == nil {
			vs = &versionDecision{}
			st.Versions[version] = vs
		}
		vs.Refusal = rec
		vs.Confirmed = false
		now := s.now()
		vs.CheckedAt = &now
	}
	if err := s.persistDecisionsLockedLog(scope, pkg, version); err != nil {
		// 落盘失败时拒绝仍在内存生效；给尚未删除的缓存打上“待重新确认”并持久化，
		// 即使随后清理也失败，重启后这些旧字节也不会被直接服务。
		s.quarantineScopeLocked(scope, pkg, version)
		s.logger.Error("拒绝未能持久化，重启前必须重新确认", "scope", scope, "package", pkg, "version", version)
	}
	return cloneRefusal(rec)
}

// quarantineScopeLocked 给拒绝作用域内仍存在的缓存条目打上“待重新确认”标记。
// 仅在权威拒绝无法持久化时调用，防止“落盘失败 + 清理失败 + 重启”后旧字节复活。
func (s *Server) quarantineScopeLocked(scope, pkg, version string) {
	var match func(Entry) bool
	switch scope {
	case refusalScopeWork:
		match = func(e Entry) bool { return e.Package == pkg }
	case refusalScopeBytes:
		match = func(e Entry) bool { return e.Package == pkg && e.Kind != KindPackument }
	case refusalScopeVersion:
		match = func(e Entry) bool { return e.Package == pkg && e.Version == version && e.Kind != KindPackument }
	default:
		return
	}
	if err := s.cache.QuarantineMatching(match); err != nil {
		s.logger.Error("标记待重新确认缓存失败，重启后该作用域必须重新确认",
			"scope", scope, "package", pkg, "version", version, "error", err)
	}
}

// activeRefusalLocked 返回当前对某版本生效的、代次最新的拒绝（调用方持 decisionMu）。
func (s *Server) activeRefusalLocked(pkg, version string) *refusal {
	st := s.decisions[pkg]
	if st == nil {
		return nil
	}
	if st.Work != nil {
		return st.Work
	}
	var active *refusal
	vs := st.Versions[version]
	if version != "" && vs != nil && vs.Refusal != nil && (!vs.Confirmed || vs.Refusal.Generation >= vs.ConfirmedGeneration) {
		active = vs.Refusal
	}
	if st.Bytes != nil && (version == "" || vs == nil || !vs.Confirmed || vs.ConfirmedGeneration <= st.BytesFloor) {
		if active == nil || st.Bytes.Generation > active.Generation {
			active = st.Bytes
		}
	}
	return active
}

// allowPackument 记录一次权威 packument 允许（200/304）：清除作品级拒绝，
// 但不清除、也不批量恢复任何版本字节判定（必须逐版重新确认）。
func (s *Server) allowPackument(tok fetchEpoch, pkg string) (fetchEpoch, error) {
	s.decisionMu.Lock()
	defer s.decisionMu.Unlock()
	cur := s.packageGenerationLocked(pkg)
	if cur != tok.decisions {
		return tok, errStaleFetch
	}
	st := s.decisionLocked(pkg)
	changed := false
	if st.Work != nil {
		st.Generation = cur + 1
		if st.Work.Generation > st.BytesFloor {
			st.BytesFloor = st.Work.Generation
		}
		st.Work = nil
		changed = true
	}
	if !st.PackumentConfirmed {
		st.PackumentConfirmed = true
		changed = true
	}
	if changed {
		_ = s.persistDecisionsLockedLog(refusalScopeWork, pkg, "")
	}
	// 作品级允许后，packument 本身可以恢复服务；版本字节仍需逐版确认。
	if err := s.cache.UnquarantineMatching(func(e Entry) bool {
		return e.Package == pkg && e.Kind == KindPackument
	}); err != nil {
		s.logger.Warn("清除 packument 待复核标记失败", "package", pkg, "error", err)
	}
	tok.decisions = st.Generation
	return tok, nil
}

// allowVersion 记录一次权威精确版允许（manifest/dist/files 的 200/304）：
// 清除该版本拒绝，并把确认代次推进到所有已知字节拒绝代次之后。
// 未确认过的新版本在这里登记，属于“按版本记进度”。
func (s *Server) allowVersion(tok fetchEpoch, pkg, version string) (fetchEpoch, error) {
	s.decisionMu.Lock()
	defer s.decisionMu.Unlock()
	cur := s.packageGenerationLocked(pkg)
	if cur != tok.decisions {
		return tok, errStaleFetch
	}
	st := s.decisionLocked(pkg)
	vs := st.Versions[version]
	if vs == nil {
		vs = &versionDecision{}
		st.Versions[version] = vs
	}
	changed := false
	needBump := cur <= st.BytesFloor
	if vs.Refusal != nil && cur <= vs.Refusal.Generation {
		needBump = true
	}
	if needBump {
		st.Generation = cur + 1
		cur = st.Generation
		changed = true
	}
	if vs.Refusal != nil && vs.Refusal.Generation < cur {
		vs.Refusal = nil
		changed = true
	}
	if !vs.Confirmed || vs.ConfirmedGeneration < cur {
		vs.Confirmed = true
		vs.ConfirmedGeneration = cur
		changed = true
	}
	now := s.now()
	vs.CheckedAt = &now
	if changed {
		if err := s.persistDecisionsLockedLog(refusalScopeVersion, pkg, version); err != nil {
			// 内存已生效；重启后该版本需要重新确认。
			s.decisionsDirty = true
		}
	} else {
		// 仅进度时间变化：同步轮次结束批量落盘。
		s.decisionsDirty = true
	}
	tok.decisions = st.Generation
	// 精确版权威允许后，该版本仍保留的字节可以恢复服务（读取时仍逐字节校验摘要）。
	if err := s.cache.UnquarantineMatching(func(e Entry) bool {
		return e.Package == pkg && e.Version == version
	}); err != nil {
		s.logger.Warn("清除版本待复核标记失败", "package", pkg, "version", version, "error", err)
	}
	return tok, nil
}

// forgetVersionsNotIn 丢弃 packument 已不再列出的版本判定（撤回/下架）。
// 这些版本下次出现时必须重新走权威精确版确认，不能沿用旧确认。
func (s *Server) forgetVersionsNotIn(pkg string, keep map[string]struct{}) {
	s.decisionMu.Lock()
	defer s.decisionMu.Unlock()
	st := s.decisions[pkg]
	if st == nil || len(st.Versions) == 0 {
		return
	}
	removed := false
	for version := range st.Versions {
		if _, ok := keep[version]; ok {
			continue
		}
		delete(st.Versions, version)
		removed = true
	}
	if removed {
		s.decisionsDirty = true
	}
}

// packumentDecision 返回 packument 的权威判定：拒绝记录（若有）与是否已确认。
func (s *Server) packumentDecision(pkg string) (*refusal, bool) {
	s.decisionMu.Lock()
	defer s.decisionMu.Unlock()
	st := s.decisions[pkg]
	if st == nil {
		return nil, false
	}
	if st.Work != nil {
		return cloneRefusal(st.Work), false
	}
	return nil, st.PackumentConfirmed
}

// versionDecisionFor 返回版本字节的权威判定：拒绝记录（若有）与是否可在当前代次服务。
func (s *Server) versionDecisionFor(pkg, version string) (*refusal, bool) {
	s.decisionMu.Lock()
	defer s.decisionMu.Unlock()
	st := s.decisions[pkg]
	if st == nil {
		return nil, false
	}
	if st.Work != nil {
		return cloneRefusal(st.Work), false
	}
	active := s.activeRefusalLocked(pkg, version)
	if active != nil {
		return cloneRefusal(active), false
	}
	vs := st.Versions[version]
	if vs == nil || !vs.Confirmed || vs.ConfirmedGeneration <= st.BytesFloor {
		return nil, false
	}
	return nil, true
}

// versionCheckedAt 返回某版本最近一次权威检查时间（“按版本记进度”）。
func (s *Server) versionCheckedAt(pkg, version string) (time.Time, bool) {
	s.decisionMu.Lock()
	defer s.decisionMu.Unlock()
	st := s.decisions[pkg]
	if st == nil {
		return time.Time{}, false
	}
	vs := st.Versions[version]
	if vs == nil || vs.CheckedAt == nil {
		return time.Time{}, false
	}
	return *vs.CheckedAt, true
}

func cloneRefusal(r *refusal) *refusal {
	if r == nil {
		return nil
	}
	out := *r
	out.Body = append([]byte(nil), r.Body...)
	return &out
}

// refusalError 表示镜像已记录（或刚观察到）的权威拒绝；调用方必须原样回传，
// 不得回退缓存、不得标记 stale。
type refusalError struct {
	rec refusal
}

func (e *refusalError) Error() string {
	return fmt.Sprintf("mirror refusal %d %s (%s@%s)", e.rec.Status, e.rec.Code, e.rec.Package, e.rec.Version)
}

func newRefusalError(rec *refusal) error {
	if rec == nil {
		return errOriginUnavailable()
	}
	return &refusalError{rec: *cloneRefusal(rec)}
}

// writeRefusal 回传已记录的权威拒绝（no-store，绝不回退缓存/旧字节）。
func (s *Server) writeRefusal(w http.ResponseWriter, r *http.Request, rec *refusal) {
	if rec == nil {
		s.writeMirrorError(w, r, errOriginUnavailable())
		return
	}
	if len(rec.Body) == 0 {
		code := rec.Code
		if code == "" {
			code = "not_found"
		}
		status := rec.Status
		if status == 0 {
			status = http.StatusNotFound
		}
		s.writeMirrorError(w, r, &mirrorError{status: status, code: code, message: "该对象当前不可分发"})
		return
	}
	contentType := rec.ContentType
	if contentType == "" {
		contentType = "application/json; charset=utf-8"
	}
	httpx.SetCache(w, "no-store", "")
	writeBody(w, r, rec.Status, contentType, rec.Body)
}
