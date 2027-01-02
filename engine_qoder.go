package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	qoderCNBase            = "https://openapi.qoder.com.cn"
	qoderIntlBase          = "https://openapi.qoder.sh"
	qoderCampaignsPath     = "/sash/api/v1/me/campaigns"
	qoderQuotaPath         = "/api/v2/quota/usage"
	qoderProEligPath       = "/sash/api/v1/me/pro-upgrade/eligibility"
	qoderProClaimPath      = "/sash/api/v1/me/pro-upgrade/claim"
	qoderLegacyStatusPath  = "/sash/api/v1/me/daily-check-in/status"
	qoderLegacyClaimPath   = "/sash/api/v1/me/daily-check-in/claim"
	qoderClientType        = "10"
	qoderDefaultUA         = "Qoder"
)

func qoderHeaders(token string) map[string]string {
	return map[string]string{
		"Authorization":   "Bearer " + token,
		"cosy-clienttype": qoderClientType,
		"Accept":          "application/json",
		"Accept-Language": "zh-CN",
		"User-Agent":      qoderDefaultUA,
	}
}

func qoderMinimalHeaders(token string) map[string]string {
	return map[string]string{
		"Authorization":   "Bearer " + token,
		"cosy-clienttype": qoderClientType,
		"User-Agent":      qoderDefaultUA,
		"Content-Type":    "application/json",
	}
}

func qoderBenefitAmount(row map[string]any) float64 {
	if b := asMap(row["benefit"]); b != nil {
		if a, ok := asFloat(b["amount"]); ok {
			return a
		}
	}
	for _, k := range []string{"rewardCredits", "amount", "credits"} {
		if a, ok := asFloat(row[k]); ok {
			return a
		}
	}
	return 0
}

func qoderCampaignRows(p map[string]any) []map[string]any {
	var raw []any
	if s := asSlice(p["campaigns"]); len(s) > 0 {
		raw = s
	} else if d := asMap(p["data"]); d != nil {
		raw = asSlice(d["campaigns"])
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if m := asMap(item); m != nil {
			out = append(out, m)
		}
	}
	return out
}

func qoderCampaignTitle(row map[string]any) string {
	if t := firstNonEmpty(asString(row["title"]), asString(row["name"]), asString(row["campaignName"])); t != "" {
		return t
	}
	for _, item := range asSlice(row["placements"]) {
		pm := asMap(item)
		if pm == nil {
			continue
		}
		if c := asMap(pm["content"]); c != nil {
			if zh := asMap(c["zh"]); zh != nil {
				if t := asString(zh["title"]); t != "" {
					return t
				}
			}
			if en := asMap(c["en"]); en != nil {
				if t := asString(en["title"]); t != "" {
					return t
				}
			}
		}
	}
	return firstNonEmpty(asString(row["campaignKey"]), asString(row["campaignId"]), asString(row["id"]))
}

func qoderIsDaily(row map[string]any) bool {
	title := strings.ToLower(qoderCampaignTitle(row))
	ctype := strings.ToUpper(firstNonEmpty(asString(row["campaignType"]), asString(row["type"]), asString(row["actionType"])))
	key := strings.ToLower(firstNonEmpty(asString(row["campaignKey"]), asString(row["key"])))
	if strings.Contains(key, "daily") || strings.Contains(key, "check_in") || strings.Contains(key, "checkin") {
		return true
	}
	if strings.Contains(title, "daily") || strings.Contains(title, "每日") || strings.Contains(title, "签到") {
		return true
	}
	if ctype == "CLAIM_BENEFIT" {
		if b := asMap(row["benefit"]); b != nil {
			if strings.EqualFold(asString(b["kind"]), "CREDITS") {
				return true
			}
		}
	}
	return false
}

func qoderIsProUpgrade(row map[string]any) bool {
	title := strings.ToLower(qoderCampaignTitle(row))
	key := strings.ToLower(firstNonEmpty(asString(row["campaignKey"]), asString(row["key"])))
	return strings.Contains(key, "pro") || strings.Contains(title, "pro 升级") || strings.Contains(title, "upgrade")
}

func qoderIsClaimable(row map[string]any) bool {
	action := strings.ToUpper(firstNonEmpty(asString(row["actionType"]), asString(row["campaignType"]), asString(row["type"])))
	if action != "" && action != "CLAIM_BENEFIT" {
		return false
	}
	status := strings.ToUpper(firstNonEmpty(asString(row["status"]), asString(row["claimStatus"])))
	if status == "CLAIMED" || status == "COMPLETED" || status == "DISABLED" || status == "EXPIRED" {
		return false
	}
	if asBool(row["claimed"]) {
		return false
	}
	if claimable, exists := row["claimable"]; exists {
		return asBool(claimable)
	}
	return status == "CLAIMABLE" || status == "ACTIVE" || status == "AVAILABLE"
}

func runQoderAccount(acc *DiscoveredAccount, settings PluginSettings, readOnly bool) AccountResult {
	cfg := settings.Qoder
	base := qoderCNBase
	if acc.Region == "intl" {
		base = qoderIntlBase
	}
	res := AccountResult{
		Platform:   "qoder",
		Region:     acc.Region,
		AccountID:  acc.AccountID,
		FileName:   acc.FileName,
		Name:       acc.Name,
		UID:        acc.UID,
		CredFormat: acc.CredFormat,
		Disabled:   acc.Disabled,
		ReadOnly:   readOnly,
		Status:     "pending",
		StatusText: "待检查",
	}
	if acc.Disabled {
		res.Status = "skipped"
		res.StatusText = "账号已禁用"
		return res
	}
	if acc.Region == "intl" {
		res.Details = append(res.Details, "提示: 国际版如无 UMID 设备身份组件可能无法领取活动")
	}

	client := newHTTPClient(effectiveProxyURL(settings.Schedule), 20*time.Second)
	hdr := qoderHeaders(acc.AccessToken)

	// 1. Quota usage
	if cfg.MonitorQuota {
		qst, _, qp, qerr := doJSONRequest(client, http.MethodGet, base+qoderQuotaPath, hdr, nil)
		if qerr == nil && qst >= 200 && qst < 300 && qp != nil {
			pct, _ := asFloat(qp["totalUsagePercentage"])
			exc := asBool(qp["isQuotaExceeded"])
			ut := asString(qp["userType"])
			uq := asMap(qp["userQuota"])
			ao := asMap(qp["addOnQuota"])
			uTotal, hasUTotal := asFloat(uq["total"])
			uRem, _ := asFloat(uq["remaining"])
			uUsed, _ := asFloat(uq["used"])
			aTotal, hasATotal := asFloat(ao["total"])
			aRem, _ := asFloat(ao["remaining"])
			aUsed, _ := asFloat(ao["used"])
			total := uTotal + aTotal
			rem := uRem + aRem
			used := uUsed + aUsed
			hasTotal := hasUTotal || hasATotal
			var uStr string
			if hasTotal && total == 0 && rem == 0 {
				uStr = "免费版基础额度 0 (未获配)"
			} else if hasTotal && total > 0 {
				if aTotal > 0 {
					uStr = fmt.Sprintf("余 %s / 总 %s (基础 %s + 附加 %s)", formatFloatCompact(rem), formatFloatCompact(total), formatFloatCompact(uRem), formatFloatCompact(aRem))
				} else {
					uStr = fmt.Sprintf("余 %s / 总 %s (已用 %s, %.1f%%)", formatFloatCompact(rem), formatFloatCompact(total), formatFloatCompact(used), pct)
				}
				if exc || rem <= 0 {
					uStr += " (已耗尽)"
				}
			} else {
				uStr = fmt.Sprintf("用量 %.1f%%", pct)
				if exc {
					uStr += " (额度不足)"
				}
			}
			if hasTotal {
				res.TotalCredits = rem
			}
			if ut != "" {
				uStr = ut + " · " + uStr
			}
			res.BalanceText = uStr
		} else if qst == 401 || qst == 403 {
			res.Status = "failed"
			res.StatusText = "登录凭据已失效"
			res.Error = fmt.Sprintf("HTTP %d，请在 OMC 中重新登录 Qoder", qst)
			return res
		}
	}

	// 2. Fetch campaigns (no forceRefresh)
	cst, _, cp, cerr := doJSONRequest(client, http.MethodGet, base+qoderCampaignsPath, hdr, nil)
	if cerr != nil {
		res.Status = "failed"
		res.StatusText = "活动查询失败"
		res.Error = truncate(cerr.Error(), 120)
		return res
	}
	if cst == 401 || cst == 403 {
		res.Status = "failed"
		res.StatusText = "登录凭据已失效"
		res.Error = fmt.Sprintf("HTTP %d，请在 OMC 中重新登录 Qoder", cst)
		return res
	}
	rows := qoderCampaignRows(cp)
	if len(rows) == 0 && acc.Region == "cn" && cfg.CNMinimalFallback {
		// Minimal header fallback for CN empty campaign list
		if mst, _, mp, merr := doJSONRequest(client, http.MethodGet, base+qoderCampaignsPath, qoderMinimalHeaders(acc.AccessToken), nil); merr == nil && mst >= 200 && mst < 300 {
			rows = qoderCampaignRows(mp)
		}
	}

	claimedCount := 0
	alreadyDaily := false
	claimableDaily := false

	for _, row := range rows {
		id := firstNonEmpty(asString(row["campaignId"]), asString(row["id"]))
		title := qoderCampaignTitle(row)
		actionType := strings.ToUpper(asString(row["actionType"]))
		status := strings.ToUpper(firstNonEmpty(asString(row["status"]), asString(row["claimStatus"])))
		if actionType != "" && actionType != "CLAIM_BENEFIT" {
			status = actionType
		}
		amt := qoderBenefitAmount(row)
		rwStr := ""
		if amt > 0 {
			rwStr = "+" + formatFloatCompact(amt)
		}
		isDaily := qoderIsDaily(row)
		isPro := qoderIsProUpgrade(row)
		if isDaily && amt > 0 {
			res.DailyCredit = amt
		}
		if isDaily && (asBool(row["claimed"]) || status == "CLAIMED") {
			alreadyDaily = true
		}
		if isDaily && qoderIsClaimable(row) {
			claimableDaily = true
		}
		note := ""
		if !readOnly && id != "" && qoderIsClaimable(row) {
			shouldClaim := (isDaily && cfg.DailyClaim) || (isPro && cfg.ProUpgrade) || (!isDaily && !isPro && cfg.CampaignTasks)
			if shouldClaim {
				claimURL := fmt.Sprintf("%s%s/%s/claim", base, qoderCampaignsPath, url.PathEscape(id))
				st2, _, p2, err2 := doJSONRequest(client, http.MethodPost, claimURL, hdr, map[string]any{})
				if err2 == nil && st2 >= 200 && st2 < 300 {
					replayed := asBool(p2["replayed"]) || asBool(asMap(p2["data"])["replayed"])
					if replayed {
						alreadyDaily = alreadyDaily || isDaily
						note = "已领取(replayed)"
						status = "CLAIMED"
					} else {
						claimedCount++
						got := amt
						if d := asMap(p2["data"]); d != nil {
							if g := qoderBenefitAmount(d); g > 0 {
								got = g
							}
						}
						res.GainedCredits += got
						note = "领取成功"
						status = "CLAIMED"
						if isDaily {
							res.CheckedIn = true
						}
						res.Details = append(res.Details, fmt.Sprintf("活动领取 %s: +%s Credits", title, formatFloatCompact(got)))
					}
				} else {
					note = firstNonEmpty(asString(p2["message"]), asString(p2["msg"]), fmt.Sprintf("HTTP %d", st2))
				}
			}
		}
		res.Tasks = append(res.Tasks, TaskStatusItem{
			Code:   id,
			Title:  title,
			Status: status,
			Reward: rwStr,
			Note:   note,
		})
	}

	// 3. Pro upgrade standalone endpoint (opt-in)
	if !readOnly && cfg.ProUpgrade {
		if est, _, ep, eerr := doJSONRequest(client, http.MethodGet, base+qoderProEligPath, hdr, nil); eerr == nil && est >= 200 && est < 300 && asBool(ep["eligible"]) {
			if pst, _, pp, perr := doJSONRequest(client, http.MethodPost, base+qoderProClaimPath, hdr, map[string]any{}); perr == nil && pst >= 200 && pst < 300 {
				claimedCount++
				res.Details = append(res.Details, "Pro 升级活动: "+firstNonEmpty(asString(pp["message"]), "领取成功"))
			}
		}
	}

	// 4. Legacy daily-check-in endpoint (only if not DISABLED!)
	if cfg.LegacyCheckin {
		lst, _, lp, lerr := doJSONRequest(client, http.MethodGet, base+qoderLegacyStatusPath, hdr, nil)
		if lerr == nil && lst >= 200 && lst < 300 && lp != nil {
			lStatus := strings.ToUpper(asString(lp["status"]))
			res.StreakDays = asInt64(lp["currentStreakDays"])
			res.TotalDays = asInt64(lp["totalClaimDays"])
			if lStatus == "CLAIMED" || lStatus == "DONE" {
				alreadyDaily = true
			} else if lStatus == "DISABLED" {
				res.Details = append(res.Details, "旧版每日签到接口当前已停用 (DISABLED)")
			} else if lStatus == "CLAIMABLE" || lStatus == "AVAILABLE" || lStatus == "ACTIVE" {
				claimableDaily = true
				if !readOnly {
					lcst, _, lcp, lcerr := doJSONRequest(client, http.MethodPost, base+qoderLegacyClaimPath, hdr, map[string]any{})
					if lcerr == nil && lcst >= 200 && lcst < 300 {
						got, _ := asFloat(lcp["rewardCredits"])
						res.GainedCredits += got
						res.CheckedIn = true
						claimedCount++
						res.Details = append(res.Details, fmt.Sprintf("旧版每日签到: +%s Credits", formatFloatCompact(got)))
					}
				}
			}
		}
	}

	// Final verdict
	if claimedCount > 0 {
		res.Status = "claimed"
		res.StatusText = fmt.Sprintf("已领取 %d 项活动", claimedCount)
	} else if alreadyDaily {
		res.Status = "already"
		res.StatusText = "今日已领取"
		res.CheckedIn = true
	} else if claimableDaily && readOnly {
		res.Status = "pending"
		res.StatusText = "有可领取活动"
		res.CanCheckIn = true
	} else if len(rows) == 0 {
		res.Status = "skipped"
		res.StatusText = "当前无可领活动"
		res.Details = append(res.Details, "活动列表为空 (campaigns=[])，上游当前未下发每日积分活动")
	} else {
		res.Status = "skipped"
		res.StatusText = fmt.Sprintf("共 %d 项活动(暂无可领)", len(rows))
	}
	return res
}
