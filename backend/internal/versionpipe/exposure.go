package versionpipe

import (
	"encoding/json"
	"strings"
)

// PublicExposureFacts 是判定“版本能否公开暴露”所需的纯事实输入（R-01）。
//
// 输入刻意只含字段值、不含 model/DB/HTTP：works 详情/列表/固定版/预览/票据、
// 包 API、Registry manifest/dist/files 与 MCP 必须共用本函数，避免某个入口
// （如 Registry 固定版）漏掉法务/扫描门禁。
type PublicExposureFacts struct {
	// Status 是 work_versions.status：只有 published 可公开暴露；
	// withdrawn / quarantined / ready / draft 等一律隐藏。
	Status string
	// LicenseSource=="user" 表示作者已确认最终协议（可覆盖检测冲突/低置信）。
	LicenseSource string
	// LegalConflict 来自 legal_detection.license.conflict。
	LegalConflict bool
	// LegalNeedsConfirmation 来自 legal_detection.needsConfirmation（缺省/低置信/冲突待确认）。
	LegalNeedsConfirmation bool
	// LicenseConfidence 来自 legal_detection.license.confidence（high/medium/low）。
	LicenseConfidence string
	// ScanBlocked 表示同步凭据扫描命中 block（scan_state=blocked 或 findings severity=block）。
	ScanBlocked bool
}

// ExposureDecision 是公开暴露判定结果。Exposed=false 时所有公开入口必须
// 一致隐藏（404；下架作品仍由作品级 410 语义处理）。
type ExposureDecision struct {
	Exposed bool
	// Reason 是稳定短码，用于测试/日志：ok / status_<status> /
	// scan_blocked / legal_conflict / legal_unconfirmed。
	Reason string
}

// DecidePublicExposure 判定版本能否出现在匿名公开面（R-01）。
//
// 规则（与 review 的“未确认协议的旧固定版”一致）：
//  1. 仅 published 可暴露；其他状态一律隐藏；
//  2. 扫描 block 一律隐藏；
//  3. 作者未确认（LicenseSource!="user"）时：冲突隐藏；待确认或低置信隐藏；
//  4. 作者已确认后，冲突证据/低置信不再阻断（作者明确选择为最终法务）；
//  5. 未声明协议且无冲突/低置信/待确认的正例允许暴露（设计 §3.3.2）。
func DecidePublicExposure(f PublicExposureFacts) ExposureDecision {
	status := strings.ToLower(strings.TrimSpace(f.Status))
	if status != "published" {
		if status == "" {
			status = "unknown"
		}
		return ExposureDecision{Reason: "status_" + status}
	}
	if f.ScanBlocked {
		return ExposureDecision{Reason: "scan_blocked"}
	}
	confirmed := strings.EqualFold(strings.TrimSpace(f.LicenseSource), "user")
	if !confirmed {
		if f.LegalConflict {
			return ExposureDecision{Reason: "legal_conflict"}
		}
		if f.LegalNeedsConfirmation || strings.EqualFold(strings.TrimSpace(f.LicenseConfidence), "low") {
			return ExposureDecision{Reason: "legal_unconfirmed"}
		}
	}
	return ExposureDecision{Exposed: true, Reason: "ok"}
}

// PubliclyExposable 是 DecidePublicExposure(...).Exposed 的便捷封装。
func PubliclyExposable(f PublicExposureFacts) bool { return DecidePublicExposure(f).Exposed }

// ExposureFactsFromVersion 从版本行字段构造公开暴露事实，供 works/Registry 直接调用，
// 保证 legal_detection / scan_findings 的解析只有一份实现（R-01）。
//
// legalDetection 支持 legaldoc.Detection 形状：
//
//	{"license":{"confidence":"low","conflict":true},"needsConfirmation":true}
//
// scanState 为 "blocked" 或 scanFindings 含 severity="block" 时视为扫描阻断。
func ExposureFactsFromVersion(status, licenseSource string, legalDetection, scanFindings []byte, scanState string) PublicExposureFacts {
	f := PublicExposureFacts{
		Status:        status,
		LicenseSource: licenseSource,
		ScanBlocked:   strings.EqualFold(strings.TrimSpace(scanState), "blocked"),
	}
	if len(legalDetection) > 0 {
		var det struct {
			License struct {
				Source     string `json:"source"`
				Confidence string `json:"confidence"`
				Conflict   bool   `json:"conflict"`
				Suggested  struct {
					Kind string `json:"kind"`
				} `json:"suggested"`
				Candidates []json.RawMessage `json:"candidates"`
			} `json:"license"`
			Copyright struct {
				Candidates []json.RawMessage `json:"candidates"`
			} `json:"copyright"`
			NeedsConfirmation bool `json:"needsConfirmation"`
		}
		if err := json.Unmarshal(legalDetection, &det); err == nil {
			f.LegalConflict = det.License.Conflict
			f.LegalNeedsConfirmation = det.NeedsConfirmation
			f.LicenseConfidence = det.License.Confidence
			// 设计 §3.3.2：纯“未声明协议”不是拒绝理由。检测器对纯未声明
			// （source=none + suggested.kind=unspecified + 无 licence 候选）即使
			// confidence=low、needsConfirmation=true 也属待作者预填的普通正例；
			// 公开面必须放行，不能因此隐藏匿名默认版本。只有冲突/多版权候选/
			// 已发现协议但低置信等真正需要作者选择的情况才保留待确认。
			unspecifiedNoDiscovery := strings.EqualFold(strings.TrimSpace(det.License.Source), "none") &&
				strings.EqualFold(strings.TrimSpace(det.License.Suggested.Kind), "unspecified") &&
				len(det.License.Candidates) == 0 &&
				len(det.Copyright.Candidates) <= 1 &&
				!det.License.Conflict
			if unspecifiedNoDiscovery {
				f.LegalNeedsConfirmation = false
				f.LicenseConfidence = "" // 纯未声明不因 confidence=low 触发低置信门禁
			}
		}
	}
	if !f.ScanBlocked && len(scanFindings) > 0 {
		var findings []struct {
			Severity string `json:"severity"`
		}
		if err := json.Unmarshal(scanFindings, &findings); err == nil {
			for _, finding := range findings {
				if strings.EqualFold(finding.Severity, "block") {
					f.ScanBlocked = true
					break
				}
			}
		}
	}
	return f
}
