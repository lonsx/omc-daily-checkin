package main

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	wbCNBase   = "https://copilot.tencent.com"
	wbIntlBase = "https://www.workbuddy.ai"
	wbUA       = "WorkBuddy/1.0.0"
)

var wbAlreadyCheckedRe = regexp.MustCompile(`(?i)^\s*(?:(?:今日|今天)?已签到|已经签到|(?:已经|已)领取|already\b)`)

func isWBAlreadyCheckedMsg(msg string) bool {
	if !wbAlreadyCheckedRe.MatchString(msg) {
		return false
	}
	return !strings.Contains(msg, "失败")
}

func wbHeaders(acc *DiscoveredAccount, base string) map[string]string {
	domain := acc.Domain
	if domain == "" {
		if acc.Region == "intl" {
			domain = "www.workbuddy.ai"
		} else {
			domain = "copilot.tencent.com"
		}
	}
	h := map[string]string{
		"Authorization": "Bearer " + acc.AccessToken,
		"Content-Type":  "application/json",
		"Accept":        "application/json, text/plain, */*",
		"Origin":        base,
		"Referer":       base + "/profile/growth-center",
		"User-Agent":    wbUA,
		"X-Domain":      domain,
	}
	if acc.UID != "" {
		h["X-User-Id"] = acc.UID
	}
	if acc.EnterpriseID != "" {
		h["X-Enterprise-Id"] = acc.EnterpriseID
		h["X-Tenant-Id"] = acc.EnterpriseID
	}
	return h
}

func isWBEnterpriseDenial(status int, payload map[string]any) bool {
	if status == http.StatusForbidden || status == http.StatusBadRequest {
		code := asInt64(payload["code"])
		msg := strings.ToLower(firstNonEmpty(asString(payload["msg"]), asString(payload["message"])))
		if code == 10001 && (strings.Contains(msg, "企业") || strings.Contains(msg, "enterprise")) {
			return true
		}
		if strings.Contains(msg, "only available for personal users") || strings.Contains(msg, "企业账号不支持") {
			return true
		}
	}
	return false
}

func isWBRestricted(payload map[string]any) (bool, string) {
	code := asString(payload["code"])
	msg := firstNonEmpty(asString(payload["msg"]), asString(payload["message"]))
	low := strings.ToLower(msg)
	if code == "11140" || strings.Contains(low, "request illegal") {
		return true, "账号受限 (11140 / request illegal)，本轮停止且不重试"
	}
	if strings.Contains(low, "11-128") || strings.Contains(low, "unapproved channel") {
		return true, "渠道指纹拦截 (11-128)，本轮停止且不重试"
	}
	return false, ""
}

func wbCreditAmount(data map[string]any) float64 {
	if data == nil {
		return 0
	}
	if c, ok := asFloat(data["credit"]); ok && c > 0 {
		return c
	}
	d, okD := asFloat(data["daily_credit"])
	b, okB := asFloat(data["bonus_credit"])
	if okD || okB {
		return d + b
	}
	for _, k := range []string{"credits", "reward", "amount", "reward_credit"} {
		if c, ok := asFloat(data[k]); ok && c > 0 {
			return c
		}
	}
	return 0
}

func wbFetchCreditSummary(client *http.Client, base string, hdr map[string]string, warnDays int) (remaining float64, text string, warn string) {
	st, _, payload, err := doJSONRequest(client, http.MethodPost, base+"/billing/meter/get-user-resource-summary", hdr, map[string]any{})
	if err == nil && st >= 200 && st < 300 && apiCodeOK(payload["code"]) {
		if d := asMap(payload["data"]); d != nil {
			rem := 0.0
			used := 0.0
			tot := 0.0
			if pkgs := asSlice(d["Packages"]); len(pkgs) > 0 {
				for _, item := range pkgs {
					pm := asMap(item)
					if pm == nil {
						continue
					}
					if v, ok := asFloat(pm["CycleRemainCapacity"]); ok {
						rem += v
					}
					if v, ok := asFloat(pm["CycleUsedCapacity"]); ok {
						used += v
					}
					if v, ok := asFloat(pm["CycleTotalCapacity"]); ok {
						tot += v
					}
				}
			} else {
				if v, ok := asFloat(d["remaining"]); ok {
					rem = v
				} else if v, ok := asFloat(d["total_remaining"]); ok {
					rem = v
				} else if v, ok := asFloat(d["remain"]); ok {
					rem = v
				} else if v, ok := asFloat(d["balance"]); ok {
					rem = v
				}
				if v, ok := asFloat(d["used"]); ok {
					used = v
				} else if v, ok := asFloat(d["total_used"]); ok {
					used = v
				}
				if v, ok := asFloat(d["total"]); ok {
					tot = v
				} else if rem > 0 || used > 0 {
					tot = rem + used
				}
			}
			if tot > 0 || rem > 0 {
				remaining = rem
				text = fmt.Sprintf("余 %s / 池 %s (已用 %s)", formatFloatCompact(rem), formatFloatCompact(tot), formatFloatCompact(used))
			}
		}
	}
	// Query resource packages for exact expiring-soon credits
	now := time.Now().In(loadLocation("Asia/Shanghai"))
	cutoff := now.AddDate(0, 0, warnDays)
	body := map[string]any{
		"PageNumber":             1,
		"PageSize":               100,
		"Status":                 []int{0},
		"PackageEndTimeRangeBegin": now.Format("2006-01-02 15:04:05"),
		"PackageEndTimeRangeEnd":   now.AddDate(0, 0, 90).Format("2006-01-02 15:04:05"),
	}
	st2, _, p2, err2 := doJSONRequest(client, http.MethodPost, base+"/v2/billing/meter/get-user-resource", hdr, body)
	if err2 == nil && st2 >= 200 && st2 < 300 && apiCodeOK(p2["code"]) {
		d := asMap(p2["data"])
		var rows []any
		if d != nil {
			if resp := asMap(d["Response"]); resp != nil {
				if inner := asMap(resp["Data"]); inner != nil {
					rows = asSlice(inner["Accounts"])
				}
			}
			if len(rows) == 0 {
				rows = asSlice(d["Accounts"])
			}
			if len(rows) == 0 {
				rows = asSlice(d["accounts"])
			}
		}
		if len(rows) > 0 {
			expSoon := 0.0
			var earliest time.Time
			for _, item := range rows {
				m := asMap(item)
				if m == nil {
					continue
				}
				rem := 0.0
				if v, ok := asFloat(m["CycleCapacityRemainPrecise"]); ok {
					rem = v
				} else if v, ok := asFloat(m["CycleCapacityRemain"]); ok {
					rem = v
				} else if v, ok := asFloat(m["CapacityRemainPrecise"]); ok {
					rem = v
				} else if v, ok := asFloat(m["CapacityRemain"]); ok {
					rem = v
				}
				if rem > 0 {
					endStr := firstNonEmpty(asString(m["CycleEndTime"]), asString(m["EndTime"]), asString(m["expiredAt"]), asString(m["expire_time"]))
					if t := parseLooseTime(endStr); !t.IsZero() && t.After(now) && !t.After(cutoff) {
						expSoon += rem
						if earliest.IsZero() || t.Before(earliest) {
							earliest = t
						}
					}
				}
			}
			if expSoon > 0 {
				warn = fmt.Sprintf("%s 积分将于 %s 到期", formatFloatCompact(expSoon), earliest.Format("2006-01-02"))
			}
		}
	}
	return remaining, text, warn
}

func parseLooseTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if t, err := time.ParseInLocation(layout, s, loadLocation("Asia/Shanghai")); err == nil {
			return t
		}
	}
	return time.Time{}
}

func wbActivityEvent(uid string) map[string]any {
	nowMs := time.Now().UnixMilli()
	convID := newUUIDv4()
	reqID := fmt.Sprintf("%012x%s", nowMs, strings.ReplaceAll(newUUIDv4(), "-", "")[:20])
	return map[string]any{
		"eventCode":             "chat_request_send",
		"conversationId":        convID,
		"requestId":             reqID,
		"messageId":             reqID,
		"requestModelName":      "DeepSeek V4.1 Flash",
		"isPlan":                false,
		"isAutoExecuteTerminal": false,
		"isAutoModify":          false,
		"codebaseEnable":        false,
		"maxToken":              0,
		"maxSteps":              0,
		"temperature":           0,
		"maxRetries":            0,
		"mentionContexts":       []any{},
		"knowledgeId":           []any{},
		"knowledgeName":         []any{},
		"codebaseId":            "",
		"mentionContextCount":   0,
		"command":               "",
		"expertId":              "",
		"recommendId":           "",
		"skillId":               "",
		"skillCount":            0,
		"totalCount":            0,
		"fileUri":               "",
		"presentAt":             nowMs,
		"traceId":               "",
		"rootRequestId":         convID,
		"parentConversationId":  convID,
		"agentName":             "default",
		"agentType":             "conversation",
		"userId":                uid,
	}
}

func wbFetchHeatmapTodayScore(client *http.Client, base string, hdr map[string]string, isIntl bool) (int64, error) {
	path := "/v2/activity/growth/heatmap"
	if isIntl {
		path = "/activity/growth/heatmap"
	}
	st, _, payload, err := doJSONRequest(client, http.MethodGet, base+path, hdr, nil)
	if err != nil {
		return 0, err
	}
	if st < 200 || st >= 300 || !apiCodeOK(payload["code"]) {
		return 0, fmt.Errorf("HTTP %d code=%s", st, asString(payload["code"]))
	}
	today := todayKey()
	data := asMap(payload["data"])
	if data == nil {
		return 0, nil
	}
	for _, key := range []string{"days", "heatmap", "items", "cells", "records"} {
		for _, item := range asSlice(data[key]) {
			m := asMap(item)
			if m == nil {
				continue
			}
			dt := firstNonEmpty(asString(m["date"]), asString(m["day"]))
			if strings.HasPrefix(dt, today) {
				return asInt64(m["score"]), nil
			}
		}
	}
	return 0, nil
}

func wbFetchStreak(client *http.Client, base string, hdr map[string]string, isIntl bool) (map[string]any, error) {
	path := "/v2/activity/growth/streak"
	if isIntl {
		path = "/activity/growth/streak"
	}
	st, _, payload, err := doJSONRequest(client, http.MethodGet, base+path, hdr, nil)
	if err != nil {
		return nil, err
	}
	if st < 200 || st >= 300 || !apiCodeOK(payload["code"]) {
		return nil, fmt.Errorf("HTTP %d", st)
	}
	return asMap(payload["data"]), nil
}

func wbFetchCheckinStatus(client *http.Client, base string, hdr map[string]string, isIntl bool) (map[string]any, bool, error) {
	paths := []string{"/v2/billing/meter/checkin-activity-status", "/v2/billing/meter/checkin-status"}
	if isIntl {
		paths = []string{"/billing/meter/checkin-activity-status", "/v2/billing/meter/checkin-activity-status"}
	}
	var lastErr error
	for _, p := range paths {
		st, _, payload, err := doJSONRequest(client, http.MethodPost, base+p, hdr, map[string]any{})
		if err != nil {
			lastErr = err
			continue
		}
		if restr, rmsg := isWBRestricted(payload); restr {
			return payload, false, fmt.Errorf("RESTRICTED:%s", rmsg)
		}
		if isWBEnterpriseDenial(st, payload) {
			return payload, false, fmt.Errorf("ENTERPRISE")
		}
		if st >= 200 && st < 300 && (payload["code"] == nil || apiCodeOK(payload["code"])) {
			return asMap(payload["data"]), true, nil
		}
		lastErr = fmt.Errorf("HTTP %d code=%s msg=%s", st, asString(payload["code"]), asString(payload["msg"]))
	}
	return nil, false, lastErr
}

func runWorkBuddyAccount(acc *DiscoveredAccount, settings PluginSettings, readOnly bool) AccountResult {
	isIntl := acc.Region == "intl"
	base := wbCNBase
	if isIntl {
		base = wbIntlBase
	}
	res := AccountResult{
		Platform:   "workbuddy",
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
	if acc.ExpiresMs > 0 && time.Now().UnixMilli() >= acc.ExpiresMs && !settings.Schedule.AllowTokenRefresh {
		res.Status = "failed"
		res.StatusText = "Token 已过期"
		res.Error = "凭据已过期，请等待 OMC 刷新或重新登录"
		return res
	}

	client := newHTTPClient(effectiveProxyURL(settings.Schedule), 25*time.Second)
	hdr := wbHeaders(acc, base)
	wbCfg := settings.WorkBuddy

	// Credit balance before (for Intl delta or CN summary)
	remBefore, balText, expWarn := wbFetchCreditSummary(client, base, hdr, settings.Schedule.ExpiryWarnDays)
	res.BalanceText = balText
	res.ExpiryWarn = expWarn

	// Step 1: Check-in status precheck (read-only)
	statusData, statusOK, statusErr := wbFetchCheckinStatus(client, base, hdr, isIntl)
	if statusErr != nil {
		msg := statusErr.Error()
		if strings.HasPrefix(msg, "RESTRICTED:") {
			res.Status = "restricted"
			res.StatusText = "账号/渠道受限"
			res.Error = strings.TrimPrefix(msg, "RESTRICTED:")
			return res
		}
		if msg == "ENTERPRISE" {
			res.Status = "skipped"
			res.StatusText = "企业版不支持签到"
			res.Details = append(res.Details, "企业版账号：上游不支持每日签到与个人成长任务")
			return res
		}
		res.Details = append(res.Details, "状态查询失败: "+truncate(msg, 80))
	}

	active := true
	if statusOK && statusData != nil {
		if v, exists := statusData["active"]; exists {
			active = asBool(v)
		}
		res.CheckedIn = asBool(statusData["today_checked_in"]) || asBool(statusData["todayCheckedIn"])
		res.DailyCredit, _ = asFloat(statusData["daily_credit"])
		if res.DailyCredit == 0 {
			res.DailyCredit, _ = asFloat(statusData["today_credit"])
		}
		res.StreakDays = asInt64(statusData["streak_days"])
		res.TotalDays = asInt64(statusData["cumulative_days"])
		res.TotalCredits, _ = asFloat(statusData["total_credits"])
		res.CanCheckIn = active && !res.CheckedIn
	}

	doCheckin := (!isIntl && wbCfg.CNCheckin) || (isIntl && wbCfg.IntlCheckin)
	if !readOnly && doCheckin {
		if statusOK && !active {
			res.Status = "skipped"
			res.StatusText = "签到活动未开启"
			res.Details = append(res.Details, "上游返回 active=false")
		} else if res.CheckedIn {
			res.Status = "already"
			res.StatusText = "今日已签到"
			res.Details = append(res.Details, fmt.Sprintf("签到连签 %d 天，累计 %s 积分", res.StreakDays, formatFloatCompact(res.TotalCredits)))
		} else {
			// Perform daily check-in (idempotent endpoint)
			st, _, payload, err := doJSONRequest(client, http.MethodPost, base+"/v2/billing/meter/daily-checkin", hdr, map[string]any{})
			if err != nil {
				res.Status = "failed"
				res.StatusText = "签到请求失败"
				res.Error = truncate(err.Error(), 120)
			} else if restr, rmsg := isWBRestricted(payload); restr {
				res.Status = "restricted"
				res.StatusText = "账号/渠道受限"
				res.Error = rmsg
				return res
			} else if isWBEnterpriseDenial(st, payload) {
				res.Status = "skipped"
				res.StatusText = "企业版不支持签到"
				return res
			} else if st >= 200 && st < 300 && apiCodeOK(payload["code"]) {
				d := asMap(payload["data"])
				gained := wbCreditAmount(d)
				if d != nil && (asBool(d["credit_delayed"]) || asBool(d["creditDelayed"])) {
					res.Status = "claimed"
					res.StatusText = "签到成功(待入账)"
					res.CheckedIn = true
					res.Details = append(res.Details, "每日签到: 领取成功，积分延迟入账")
				} else {
					res.Status = "claimed"
					res.StatusText = "签到成功"
					res.CheckedIn = true
					if gained > 0 {
						res.GainedCredits += gained
						res.Details = append(res.Details, fmt.Sprintf("每日签到: +%s 积分", formatFloatCompact(gained)))
					} else {
						res.Details = append(res.Details, "每日签到: 领取成功")
					}
				}
				// Read back updated streak
				if sd2, ok2, _ := wbFetchCheckinStatus(client, base, hdr, isIntl); ok2 && sd2 != nil {
					res.StreakDays = asInt64(sd2["streak_days"])
					res.TotalDays = asInt64(sd2["cumulative_days"])
					res.TotalCredits, _ = asFloat(sd2["total_credits"])
				}
			} else {
				code := asInt64(payload["code"])
				msg := firstNonEmpty(asString(payload["msg"]), asString(payload["message"]), fmt.Sprintf("HTTP %d", st))
				dup := code == 1001 || ((st == 400 || st == 409) && isWBAlreadyCheckedMsg(msg)) || isWBAlreadyCheckedMsg(msg)
				if dup {
					res.Status = "already"
					res.StatusText = "今日已签到"
					res.CheckedIn = true
					res.Details = append(res.Details, "每日签到: 回执确认今日已签 ("+msg+")")
				} else if st == 429 {
					// 429 readback check
					if sd2, ok2, _ := wbFetchCheckinStatus(client, base, hdr, isIntl); ok2 && sd2 != nil && (asBool(sd2["today_checked_in"]) || asBool(sd2["todayCheckedIn"])) {
						res.Status = "already"
						res.StatusText = "今日已签到"
						res.CheckedIn = true
						res.Details = append(res.Details, "429 回查确认已签到")
					} else {
						res.Status = "pending"
						res.StatusText = "限流待重试(429)"
						res.Error = msg
					}
				} else {
					res.Status = "failed"
					res.StatusText = "签到失败"
					res.Error = truncate(msg, 120)
				}
			}
		}
	} else {
		if statusOK && !active {
			res.Status = "skipped"
			res.StatusText = "活动未开启"
		} else if res.CheckedIn {
			res.Status = "already"
			res.StatusText = "今日已签到"
		} else if statusOK && active {
			res.Status = "pending"
			res.StatusText = fmt.Sprintf("今日待签 (+%s)", formatFloatCompact(res.DailyCredit))
		} else {
			res.Status = "failed"
			res.StatusText = "状态查询失败"
		}
	}

	// Step 2: Platform-specific extras
	if isIntl {
		runWorkBuddyIntlExtras(client, base, hdr, acc, wbCfg, readOnly, remBefore, &res)
	} else {
		runWorkBuddyCNExtras(client, base, hdr, acc, wbCfg, readOnly, &res)
	}

	// Refresh balance summary after claims
	if !readOnly && (res.GainedCredits > 0 || (isIntl && wbCfg.IntlCreditDelta)) {
		remAfter, balTextAfter, expWarnAfter := wbFetchCreditSummary(client, base, hdr, settings.Schedule.ExpiryWarnDays)
		if balTextAfter != "" {
			res.BalanceText = balTextAfter
		}
		if expWarnAfter != "" {
			res.ExpiryWarn = expWarnAfter
		}
		if isIntl && remBefore > 0 && remAfter > remBefore {
			res.Details = append(res.Details, fmt.Sprintf("积分变化: %s → %s (+%s)", formatFloatCompact(remBefore), formatFloatCompact(remAfter), formatFloatCompact(remAfter-remBefore)))
		}
	}

	if res.Status == "pending" && readOnly {
		res.StatusText = fmt.Sprintf("待签到 (+%s)", formatFloatCompact(res.DailyCredit))
	}
	return res
}

func runWorkBuddyIntlExtras(client *http.Client, base string, hdr map[string]string, acc *DiscoveredAccount, cfg WorkBuddyConfig, readOnly bool, _ float64, res *AccountResult) {
	// Heatmap & daily activity report
	score, err := wbFetchHeatmapTodayScore(client, base, hdr, true)
	if err == nil {
		if score > 0 {
			res.Details = append(res.Details, fmt.Sprintf("活跃热力图: 今日已点亮 (score=%d)", score))
		} else if !readOnly && cfg.IntlActivity && acc.UID != "" {
			st, _, p, err2 := doJSONRequest(client, http.MethodPost, base+"/v2/report", hdr, []any{wbActivityEvent(acc.UID)})
			if err2 == nil && st >= 200 && st < 300 && apiCodeOK(p["code"]) {
				res.Details = append(res.Details, "活跃上报: 已发送 (点亮热力图/Bonus Pack)")
				if sd, err3 := wbFetchStreak(client, base, hdr, true); err3 == nil {
					if sk := asMap(sd["streak"]); sk != nil {
						res.Details = append(res.Details, fmt.Sprintf("活跃连登: %d 天", asInt64(sk["days"])))
					}
				}
			} else {
				res.Details = append(res.Details, fmt.Sprintf("活跃上报未确认: HTTP %d", st))
			}
		} else {
			res.Details = append(res.Details, "活跃热力图: 今日未点亮")
		}
	}

	// Read-only growth tasks (official Intl provider has growth:false — never spoof CN events!)
	if cfg.IntlReadOnlyTasks {
		st, _, p, err := doJSONRequest(client, http.MethodGet, base+"/v2/activity/growth/tasks", hdr, nil)
		if err == nil && st >= 200 && st < 300 && apiCodeOK(p["code"]) {
			d := asMap(p["data"])
			var rows []any
			if d != nil {
				rows = asSlice(d["tasks"])
				if len(rows) == 0 {
					rows = asSlice(d["list"])
				}
			}
			for _, item := range rows {
				m := asMap(item)
				if m == nil {
					continue
				}
				res.Tasks = append(res.Tasks, TaskStatusItem{
					Code:   firstNonEmpty(asString(m["code"]), asString(m["task_code"])),
					Title:  firstNonEmpty(asString(m["title"]), asString(m["name"]), asString(m["code"])),
					Status: asString(m["status"]),
					Note:   "国际版只读",
				})
			}
		}
	}
}

func runWorkBuddyCNExtras(client *http.Client, base string, hdr map[string]string, acc *DiscoveredAccount, cfg WorkBuddyConfig, readOnly bool, res *AccountResult) {
	// Streak & heatmap info
	var streakData map[string]any
	if sd, err := wbFetchStreak(client, base, hdr, false); err == nil && sd != nil {
		streakData = sd
		if sk := asMap(sd["streak"]); sk != nil {
			days := asInt64(sk["days"])
			if days > 0 {
				res.Details = append(res.Details, fmt.Sprintf("成长活跃连登: %d 天", days))
			}
		}
	}
	if score, err := wbFetchHeatmapTodayScore(client, base, hdr, false); err == nil {
		if score > 0 {
			res.Details = append(res.Details, fmt.Sprintf("活跃热力图: 今日已点亮 (score=%d)", score))
		} else if !readOnly && cfg.CNActivityReport && acc.UID != "" {
			st, _, p, err2 := doJSONRequest(client, http.MethodPost, base+"/v2/report", hdr, []any{wbActivityEvent(acc.UID)})
			if err2 == nil && st >= 200 && st < 300 && apiCodeOK(p["code"]) {
				res.Details = append(res.Details, "活跃上报: 已点亮今日热力图")
			}
		} else {
			res.Details = append(res.Details, "活跃热力图: 今日未点亮")
		}
	}

	// Growth tasks: list (always), accept & claim ready (when not readOnly)
	if cfg.CNGrowthTasks {
		st, _, p, err := doJSONRequest(client, http.MethodGet, base+"/v2/activity/growth/tasks", hdr, nil)
		if err == nil && st >= 200 && st < 300 && apiCodeOK(p["code"]) {
			d := asMap(p["data"])
			var rows []any
			if d != nil {
				rows = asSlice(d["tasks"])
				if len(rows) == 0 {
					rows = asSlice(d["list"])
				}
			}
			accepted := 0
			claimed := 0
			for _, item := range rows {
				m := asMap(item)
				if m == nil {
					continue
				}
				code := firstNonEmpty(asString(m["task_code"]), asString(m["code"]))
				title := firstNonEmpty(asString(m["title"]), asString(m["name"]), code)
				status := strings.ToLower(asString(m["status"]))
				cur := asInt64(m["current"])
				tgt := asInt64(m["target"])
				prog := ""
				if tgt > 0 {
					prog = fmt.Sprintf("%d/%d", cur, tgt)
				}
				reward := ""
				if rw, ok := asFloat(m["credit"]); ok && rw > 0 {
					reward = "+" + formatFloatCompact(rw)
				}
				if !readOnly && code != "" {
					if status == "unaccepted" || status == "not_accepted" {
						if ast, _, ap, aerr := doJSONRequest(client, http.MethodPost, base+"/v2/activity/growth/tasks/accept", hdr, map[string]any{"task_code": code}); aerr == nil && ast >= 200 && ast < 300 && apiCodeOK(ap["code"]) {
							accepted++
							status = "accepted"
						}
					}
					if status == "ready" || status == "claimable" || status == "completed" || status == "reward_available" {
						if cst, _, cp, cerr := doJSONRequest(client, http.MethodPost, base+"/activity/growth/tasks/"+code+"/claim", hdr, map[string]any{}); cerr == nil && cst >= 200 && cst < 300 && apiCodeOK(cp["code"]) {
							claimed++
							status = "claimed"
							if cd := asMap(cp["data"]); cd != nil {
								res.GainedCredits += wbCreditAmount(cd)
							}
						}
					}
				}
				res.Tasks = append(res.Tasks, TaskStatusItem{
					Code:     code,
					Title:    title,
					Status:   status,
					Progress: prog,
					Reward:   reward,
				})
			}
			if accepted > 0 || claimed > 0 {
				res.Details = append(res.Details, fmt.Sprintf("成长任务: 接取 %d 项，领奖 %d 项", accepted, claimed))
			}
		}
	}

	if readOnly {
		return
	}

	// Pet travel (claim arrived -> verify idle -> blindbox -> depart)
	travelState := ""
	if cfg.CNTravel || cfg.CNBlindbox {
		st, _, vis, err := doJSONRequest(client, http.MethodGet, base+"/v2/activity/growth/buddy/visible", hdr, nil)
		hasBuddy := true
		if err == nil && st >= 200 && st < 300 && apiCodeOK(vis["code"]) {
			if vd := asMap(vis["data"]); vd != nil {
				if hb, exists := vd["has_buddy"]; exists {
					hasBuddy = asBool(hb)
				}
			}
		}
		if hasBuddy {
			st2, _, tr, err2 := doJSONRequest(client, http.MethodGet, base+"/v2/activity/growth/buddy/travel/status", hdr, nil)
			if err2 == nil && st2 >= 200 && st2 < 300 && apiCodeOK(tr["code"]) {
				sd := asMap(tr["data"])
				travelState = strings.ToLower(asString(sd["state"]))
				dailyLimit := asBool(sd["daily_limit_reached"])
				if travelState == "arrived" && cfg.CNTravel {
					recID := sd["record_id"]
					if recID != nil {
						cst, _, cp, cerr := doJSONRequest(client, http.MethodPost, base+"/v2/activity/growth/buddy/travel/claim", hdr, map[string]any{"record_id": recID})
						if cerr == nil && cst >= 200 && cst < 300 && apiCodeOK(cp["code"]) {
							rw := 0.0
							if cd := asMap(cp["data"]); cd != nil {
								rw, _ = asFloat(cd["reward_credit"])
							}
							res.GainedCredits += rw
							res.Details = append(res.Details, fmt.Sprintf("宠物旅行: 领取礼物 +%s 积分", formatFloatCompact(rw)))
							// Re-read status to confirm idle before blindbox/depart
							if st3, _, tr3, err3 := doJSONRequest(client, http.MethodGet, base+"/v2/activity/growth/buddy/travel/status", hdr, nil); err3 == nil && st3 >= 200 && st3 < 300 && apiCodeOK(tr3["code"]) {
								sd = asMap(tr3["data"])
								travelState = strings.ToLower(asString(sd["state"]))
								dailyLimit = asBool(sd["daily_limit_reached"])
							}
						}
					}
				}
				// Blindbox (only when confirmed idle)
				if cfg.CNBlindbox && travelState == "idle" {
					if qst, _, qp, qerr := doJSONRequest(client, http.MethodGet, base+"/v2/activity/growth/buddy/quota", hdr, nil); qerr == nil && qst >= 200 && qst < 300 && apiCodeOK(qp["code"]) {
						qd := asMap(qp["data"])
						aff := asInt64(qd["affordable"])
						if aff > 5 {
							aff = 5
						}
						opened := 0
						for i := int64(0); i < aff; i++ {
							ost, _, op, oerr := doJSONRequest(client, http.MethodPost, base+"/v2/activity/growth/buddy/open", hdr, map[string]any{"count": 1})
							if oerr != nil || ost < 200 || ost >= 300 || !apiCodeOK(op["code"]) {
								break
							}
							opened++
							time.Sleep(800 * time.Millisecond)
						}
						if opened > 0 {
							res.Details = append(res.Details, fmt.Sprintf("盲盒: 已开启 %d 个", opened))
						}
					}
				}
				// Travel depart
				if cfg.CNTravel && travelState == "idle" && !dailyLimit {
					if cst, _, cfgResp, cerr := doJSONRequest(client, http.MethodGet, base+"/v2/activity/growth/buddy/travel/config", hdr, nil); cerr == nil && cst >= 200 && cst < 300 && apiCodeOK(cfgResp["code"]) {
						if cd := asMap(cfgResp["data"]); cd != nil {
							if locs := asSlice(cd["locations"]); len(locs) > 0 {
								if l0 := asMap(locs[0]); l0 != nil {
									dst, _, dp, derr := doJSONRequest(client, http.MethodPost, base+"/v2/activity/growth/buddy/travel/depart", hdr, map[string]any{"location_id": l0["id"]})
									if derr == nil && dst >= 200 && dst < 300 && apiCodeOK(dp["code"]) {
										res.Details = append(res.Details, "宠物旅行: 已出发")
									}
								}
							}
						}
					}
				} else if travelState == "traveling" {
					remainMin := (asInt64(sd["arrive_at"]) - asInt64(sd["server_now"])) / 60
					if remainMin < 0 {
						remainMin = 0
					}
					res.Details = append(res.Details, fmt.Sprintf("宠物旅行: 旅行中 (约 %d 分钟到达)", remainMin))
				}
			}
		}
	}

	// Lottery
	if cfg.CNLottery {
		chances := int64(0)
		if st, _, p, err := doJSONRequest(client, http.MethodGet, base+"/v2/activity/growth/lottery/chances", hdr, nil); err == nil && st >= 200 && st < 300 {
			cd := asMap(p["data"])
			chances = asInt64(cd["balance"])
			if chances == 0 {
				chances = asInt64(cd["chances"])
			}
			if chances == 0 {
				chances = asInt64(cd["remaining"])
			}
		}
		if chances <= 0 {
			if st, _, p, err := doJSONRequest(client, http.MethodGet, base+"/v2/activity/growth/lottery/summary", hdr, nil); err == nil && st >= 200 && st < 300 {
				cd := asMap(p["data"])
				chances = asInt64(cd["chances"])
				if chances == 0 {
					chances = asInt64(cd["balance"])
				}
			}
		}
		if chances > 0 {
			if chances > 20 {
				chances = 20
			}
			var won []string
			for i := int64(0); i < chances; i++ {
				if i > 0 {
					time.Sleep(1200 * time.Millisecond)
				}
				dst, _, dp, derr := doJSONRequest(client, http.MethodPost, base+"/v2/activity/growth/lottery/draw", hdr, map[string]any{"client_token": "draw-" + newUUIDv4()})
				if derr != nil || dst < 200 || dst >= 300 || !apiCodeOK(dp["code"]) {
					break
				}
				dd := asMap(dp["data"])
				name := firstNonEmpty(asString(dd["prize_name"]), asString(dd["name"]), "奖品")
				if asString(dd["prize_type"]) == "physical" {
					name += "(实物需填地址)"
				}
				won = append(won, name)
			}
			if len(won) > 0 {
				res.Details = append(res.Details, "抽奖: "+strings.Join(won, "、"))
			}
		}
	}

	// Streak Redemption (7d / 14d / 28d)
	if cfg.CNRedeem {
		tierStatus := map[string]string{}
		if streakData != nil {
			if rs := asMap(streakData["redemption_status"]); rs != nil {
				tierStatus["7d"] = asString(rs["tier_7d_status"])
				tierStatus["14d"] = asString(rs["tier_14d_status"])
				tierStatus["28d"] = asString(rs["tier_28d_status"])
			}
		}
		if tierStatus["7d"] == "" && tierStatus["14d"] == "" && tierStatus["28d"] == "" {
			if st, _, p, err := doJSONRequest(client, http.MethodGet, base+"/v2/activity/growth/redeem/summary", hdr, nil); err == nil && st >= 200 && st < 300 {
				if rm := asMap(p["data"]); rm != nil {
					tierStatus["7d"] = asString(rm["starter_status"])
					tierStatus["14d"] = asString(rm["advanced_status"])
					tierStatus["28d"] = asString(rm["legendary_status"])
				}
			}
		}
		for _, t := range []struct {
			code  string
			label string
		}{{"7d", "7天档"}, {"14d", "14天档"}, {"28d", "28天档"}} {
			if tierStatus[t.code] != "available" {
				continue
			}
			rst, _, rp, rerr := doJSONRequest(client, http.MethodPost, base+"/v2/activity/growth/redeem", hdr, map[string]any{
				"tier":         t.code,
				"client_token": "redeem-" + t.code + "-" + newUUIDv4(),
			})
			if rerr == nil && rst >= 200 && rst < 300 && apiCodeOK(rp["code"]) {
				dd := asMap(rp["data"])
				cg, _ := asFloat(dd["credit_granted"])
				res.GainedCredits += cg
				res.Details = append(res.Details, fmt.Sprintf("连登兑换(%s): +%s 积分", t.label, formatFloatCompact(cg)))
			}
		}
	}

	// One-time compensation & newcomer gift (deduped via local BenefitGuards)
	if cfg.CNGiftsComp {
		wbClaimOneTimeBenefit(client, base, hdr, acc.UID, "compensation", "/billing/meter/compensation-status", "/billing/meter/claim-compensation", "补偿积分", res)
		wbClaimOneTimeBenefit(client, base, hdr, acc.UID, "gift", "/billing/meter/check-gift-claimed", "/billing/meter/claim-gift", "新手礼包", res)
	}

	// Makeup cards (opt-in only)
	if cfg.CNMakeupCards && streakData != nil {
		cards := asInt64(asMap(streakData["makeup_cards"])["balance"])
		if cards > 0 {
			if st, _, hm, err := doJSONRequest(client, http.MethodGet, base+"/v2/activity/growth/heatmap", hdr, nil); err == nil && st >= 200 && st < 300 && apiCodeOK(hm["code"]) {
				today := todayKey()
				var missed string
				for _, key := range []string{"days", "heatmap", "items", "cells"} {
					for _, item := range asSlice(asMap(hm["data"])[key]) {
						m := asMap(item)
						if m == nil {
							continue
						}
						dt := firstNonEmpty(asString(m["date"]), asString(m["day"]))
						if dt != "" && dt < today && asInt64(m["score"]) == 0 && (asBool(m["can_makeup"]) || asBool(m["missed"])) {
							if dt > missed {
								missed = dt
							}
						}
					}
				}
				if missed != "" {
					mst, _, mp, merr := doJSONRequest(client, http.MethodPost, base+"/v2/activity/growth/makeup-cards/use", hdr, map[string]any{"date": missed})
					if merr == nil && mst >= 200 && mst < 300 && apiCodeOK(mp["code"]) {
						res.Details = append(res.Details, "补签卡: 已补签 "+missed)
					}
				}
			}
		}
	}
}

func wbClaimOneTimeBenefit(client *http.Client, base string, hdr map[string]string, uid, kind, statusPath, claimPath, label string, res *AccountResult) {
	st, _, p, err := doJSONRequest(client, http.MethodPost, base+statusPath, hdr, map[string]any{})
	if err != nil || st < 200 || st >= 300 || !apiCodeOK(p["code"]) {
		return
	}
	d := asMap(p["data"])
	if d == nil || !asBool(d["active"]) || asBool(d["claimed"]) {
		return
	}
	creditNum, _ := asFloat(d["credit_num"])
	if creditNum <= 0 {
		return
	}
	deadline := asString(d["end_time"])
	gKey := kind + ":" + uid + ":" + deadline
	if getBenefitGuard(gKey) != "" {
		return
	}
	cst, _, cp, cerr := doJSONRequest(client, http.MethodPost, base+claimPath, hdr, map[string]any{})
	if cerr != nil {
		return
	}
	if cst >= 200 && cst < 300 && apiCodeOK(cp["code"]) {
		setBenefitGuard(gKey, "processed")
		actual := wbCreditAmount(asMap(cp["data"]))
		if actual == 0 {
			actual = creditNum
		}
		res.GainedCredits += actual
		res.Details = append(res.Details, fmt.Sprintf("%s: +%s 积分", label, formatFloatCompact(actual)))
		return
	}
	msg := strings.ToLower(firstNonEmpty(asString(cp["msg"]), asString(cp["message"])))
	if strings.Contains(msg, "already") || strings.Contains(msg, "已领取") {
		setBenefitGuard(gKey, "already")
	}
}
