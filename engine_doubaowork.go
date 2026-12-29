package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	doubaoBase         = "https://www.doubao.com"
	doubaoLaunchPath   = "/alice/user/launch"
	doubaoV3DetailPath = "/alice/ug/campaign/v3/detail/"
	doubaoLandingPath  = "/alice/ug/campaign/landing/checkin"
	doubaoRewardPath   = "/alice/ug/campaign/item/reward/claim/"
	doubaoEventPath        = "/alice/ug/event/report"
	doubaoQuotaSummaryPath = "/alice/commerce/sale/subscription/quota/summary/"
	doubaoAID              = "497858"
)

func doubaoQuery(acc *DiscoveredAccount, cfg DoubaoWorkConfig) string {
	ver := firstNonEmpty(cfg.ClientVersion, "2.33.5")
	q := url.Values{}
	q.Set("aid", doubaoAID)
	q.Set("device_platform", "web")
	if acc.DeviceID != "" {
		q.Set("device_id", acc.DeviceID)
	}
	if acc.WebID != "" {
		q.Set("web_id", acc.WebID)
		q.Set("tea_uuid", acc.WebID)
	} else if acc.DeviceID != "" {
		q.Set("tea_uuid", acc.DeviceID)
	}
	q.Set("region", "CN")
	q.Set("samantha_web", "1")
	q.Set("use-olympus-account", "1")
	q.Set("version_code", "20800")
	q.Set("pc_version", ver)
	return q.Encode()
}

func doubaoHeaders(acc *DiscoveredAccount, cfg DoubaoWorkConfig) map[string]string {
	ua := firstNonEmpty(cfg.UserAgent, defaultSettings().DoubaoWork.UserAgent)
	return map[string]string{
		"Cookie":       acc.CookieHeader,
		"Content-Type": "application/json",
		"Origin":       doubaoBase,
		"Referer":      doubaoBase + "/pc/agent-explore",
		"User-Agent":   ua,
		"Agw-Js-Conv":  "str",
	}
}

func parseDoubaoNumber(v any) float64 {
	s := strings.ReplaceAll(strings.TrimSpace(asString(v)), ",", "")
	if s == "" {
		f, _ := asFloat(v)
		return f
	}
	f, _ := asFloat(s)
	return f
}

func sumDoubaoSectionRemaining(sec map[string]any) float64 {
	if sec == nil {
		return 0
	}
	total := 0.0
	for _, grp := range asSlice(sec["window_limit_groups"]) {
		gm := asMap(grp)
		if gm == nil {
			continue
		}
		for _, wl := range asSlice(gm["window_limits"]) {
			wm := asMap(wl)
			if wm == nil {
				continue
			}
			t := parseDoubaoNumber(wm["total_amount"])
			u := parseDoubaoNumber(wm["used_amount"])
			rem := t - u
			if rem > 0 {
				total += rem
			}
		}
	}
	return total
}

func fetchDoubaoQuotaBalance(client *http.Client, hdr map[string]string, qs string) (string, float64) {
	st, _, qp, err := doJSONRequest(client, http.MethodPost, doubaoBase+doubaoQuotaSummaryPath+"?"+qs, hdr, map[string]any{
		"product_line": "membership",
	})
	if err != nil || st < 200 || st >= 300 || asInt64(qp["code"]) != 0 {
		return "", 0
	}
	d := asMap(qp["data"])
	if d == nil {
		return "", 0
	}
	monthly := sumDoubaoSectionRemaining(asMap(d["window_limit_section"]))
	incentive := sumDoubaoSectionRemaining(asMap(d["incentive_quota_section"]))
	enterprise := sumDoubaoSectionRemaining(asMap(d["enterprise_window_limit_section"]))
	rem := parseDoubaoNumber(d["quota_remaining_amount"])
	if rem == 0 {
		rem = monthly + incentive + enterprise
	}
	if rem <= 0 && monthly <= 0 && incentive <= 0 && enterprise <= 0 {
		return "", 0
	}
	var parts []string
	if monthly > 0 {
		parts = append(parts, "月度 "+formatFloatCompact(monthly))
	}
	if incentive > 0 {
		parts = append(parts, "活动 "+formatFloatCompact(incentive))
	}
	if enterprise > 0 {
		parts = append(parts, "企业 "+formatFloatCompact(enterprise))
	}
	if len(parts) > 0 {
		return fmt.Sprintf("余 %s (%s)", formatFloatCompact(rem), strings.Join(parts, " + ")), rem
	}
	return fmt.Sprintf("余 %s 额度", formatFloatCompact(rem)), rem
}

func parseDoubaoClaimError(cp map[string]any, httpStatus int) string {
	if httpStatus < 200 || httpStatus >= 300 {
		return fmt.Sprintf("HTTP %d", httpStatus)
	}
	if code := asInt64(cp["code"]); code != 0 {
		msg := firstNonEmpty(asString(cp["msg"]), asString(cp["message"]))
		return firstNonEmpty(msg, fmt.Sprintf("code=%d", code))
	}
	if data := asMap(cp["data"]); data != nil {
		if be := asMap(data["biz_error"]); be != nil {
			bcode := asInt64(be["code"])
			bmsg := asString(be["message"])
			if bcode != 0 || bmsg != "" {
				return firstNonEmpty(bmsg, fmt.Sprintf("biz_error=%d", bcode))
			}
		}
	}
	return ""
}

func doubaoAgwCommonParam(acc *DiscoveredAccount, cfg DoubaoWorkConfig) map[string]any {
	ver := firstNonEmpty(cfg.ClientVersion, "2.33.5")
	m := map[string]any{
		"version_code":           "0",
		"language":               "zh",
		"device_platform":        "web",
		"doubao_device_platform": "web",
		"os":                     "windows",
		"real_aid":               497858,
		"aid":                    497858,
		"pkg_type":               "web",
		"pc_version":             ver,
		"doubao_pc_version":      ver,
		"region":                 "cn",
		"sys_region":             "cn",
		"samantha_web":           1,
		"web_platform":           "web",
		"use-olympus-account":    1,
	}
	if acc.DeviceID != "" {
		m["device_id"] = acc.DeviceID
	}
	if acc.WebID != "" {
		m["web_id"] = acc.WebID
		m["tea_uuid"] = acc.WebID
	}
	return m
}

func runDoubaoWorkAccount(acc *DiscoveredAccount, settings PluginSettings, readOnly bool) AccountResult {
	cfg := settings.DoubaoWork
	res := AccountResult{
		Platform:   "doubaowork",
		Region:     "cn",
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
	if !strings.Contains(acc.CookieHeader, "sessionid") {
		res.Status = "failed"
		res.StatusText = "Cookie 缺 sessionid"
		res.Error = "请在 OMC 中重新扫码登录豆包工作"
		return res
	}

	client := newHTTPClient(effectiveProxyURL(settings.Schedule), 20*time.Second)
	hdr := doubaoHeaders(acc, cfg)
	qs := doubaoQuery(acc, cfg)
	group := firstNonEmpty(cfg.CampaignGroup, "pc_incentive_task_mvp_v3")

	// Step 1: Launch (read-only)
	lst, _, lp, lerr := doJSONRequest(client, http.MethodPost, doubaoBase+doubaoLaunchPath+"?"+qs, hdr, map[string]any{})
	if lerr != nil {
		res.Status = "failed"
		res.StatusText = "Launch 查询失败"
		res.Error = truncate(lerr.Error(), 120)
		return res
	}
	lcode := asInt64(lp["code"])
	if lcode == 710012001 || lst == 401 || lst == 403 {
		res.Status = "failed"
		res.StatusText = "登录状态已失效"
		res.Error = fmt.Sprintf("code=%d，请在 OMC 中重新扫码登录豆包工作", lcode)
		return res
	}

	// Step 2: Campaign v3 detail (read-only)
	dst, _, dp, derr := doJSONRequest(client, http.MethodPost, doubaoBase+doubaoV3DetailPath+"?"+qs, hdr, map[string]any{
		"campaign_group_code": group,
	})
	if derr != nil || dst < 200 || dst >= 300 {
		res.Status = "failed"
		res.StatusText = "活动详情查询失败"
		if derr != nil {
			res.Error = truncate(derr.Error(), 120)
		} else {
			res.Error = fmt.Sprintf("HTTP %d", dst)
		}
		return res
	}
	dcode := asInt64(dp["code"])
	if dcode == 710012001 {
		res.Status = "failed"
		res.StatusText = "登录状态已失效"
		res.Error = "code=710012001，请在 OMC 中重新登录"
		return res
	}
	if dcode != 0 {
		res.Status = "failed"
		res.StatusText = fmt.Sprintf("详情异常 (code=%d)", dcode)
		res.Error = firstNonEmpty(asString(dp["msg"]), asString(dp["message"]))
		return res
	}

	data := asMap(dp["data"])
	if data == nil {
		res.Status = "skipped"
		res.StatusText = "无活动数据"
		return res
	}
	if prog := asMap(data["progress"]); prog != nil {
		amt, _ := asFloat(prog["total_amount"])
		res.TotalCredits = amt
		res.BalanceText = fmt.Sprintf("探索累计 %s 额度", formatFloatCompact(amt))
	}
	if qText, qRem := fetchDoubaoQuotaBalance(client, hdr, qs); qText != "" {
		res.BalanceText = qText
		if qRem > 0 {
			res.TotalCredits = qRem
		}
	}

	var dailyTasks []map[string]any
	var otherTasks []map[string]any
	for _, item := range asSlice(data["tasks"]) {
		m := asMap(item)
		if m == nil {
			continue
		}
		code := asString(m["campaign_code"])
		kind := asString(m["task_kind"])
		if kind == "daily_signin" || kind == "daily_checkin" || code == "daily_signin" || code == "daily_checkin" || asMap(m["daily_checkin"]) != nil {
			dailyTasks = append(dailyTasks, m)
		} else {
			otherTasks = append(otherTasks, m)
		}
		tStatus := fmt.Sprintf("status=%d", asInt64(m["task_status"]))
		reward := ""
		if dc := asMap(m["daily_checkin"]); dc != nil {
			if asBool(dc["checked_in_today"]) {
				tStatus = "今日已签"
			} else {
				tStatus = "今日待签"
			}
			if rw := asMap(dc["reward"]); rw != nil {
				reward = "+" + formatFloatCompact(asFloatVal(rw["reward_amount"]))
			}
		}
		res.Tasks = append(res.Tasks, TaskStatusItem{
			Code:   code,
			Title:  firstNonEmpty(asString(m["title"]), code),
			Status: tStatus,
			Reward: reward,
			Note:   truncate(asString(m["subtitle"]), 40),
		})
	}
	for _, item := range asSlice(data["milestones"]) {
		m := asMap(item)
		if m == nil {
			continue
		}
		res.Tasks = append(res.Tasks, TaskStatusItem{
			Code:   asString(m["campaign_code"]),
			Title:  asString(m["title"]),
			Status: fmt.Sprintf("status=%d", asInt64(m["task_status"])),
			Reward: asString(m["subtitle"]),
		})
		if !readOnly && cfg.TasksEnabled && asInt64(m["task_status"]) == 2 {
			// Safe milestone claim with biz_error inspection (HTTP 200 + code=0 can still carry data.biz_error!)
			claimBody := map[string]any{
				"campaign_group_code": group,
				"campaign_item_code":  asString(m["campaign_code"]),
			}
			title := firstNonEmpty(asString(m["title"]), asString(m["campaign_code"]))
			cst, _, cp, cerr := doJSONRequest(client, http.MethodPost, doubaoBase+doubaoRewardPath+"?"+qs, hdr, claimBody)
			if cerr != nil {
				res.Details = append(res.Details, fmt.Sprintf("里程碑领取异常(%s): %s", title, truncate(cerr.Error(), 80)))
			} else if errMsg := parseDoubaoClaimError(cp, cst); errMsg != "" {
				res.Details = append(res.Details, fmt.Sprintf("里程碑未领成(%s): %s", title, errMsg))
			} else {
				res.Details = append(res.Details, "里程碑领取成功: "+title)
			}
		}
	}

	if len(dailyTasks) != 1 {
		res.Status = "skipped"
		res.StatusText = fmt.Sprintf("未定位到唯一每日签到 (%d)", len(dailyTasks))
		return res
	}
	dt := dailyTasks[0]
	dc := asMap(dt["daily_checkin"])
	if dc == nil {
		res.Status = "skipped"
		res.StatusText = "每日签到字段缺失"
		return res
	}
	checkedToday := asBool(dc["checked_in_today"])
	res.CheckedIn = checkedToday
	res.StreakDays = asInt64(dc["continuous_days"])
	res.TotalDays = asInt64(dc["total_days"])
	if rw := asMap(dc["reward"]); rw != nil {
		res.DailyCredit, _ = asFloat(rw["reward_amount"])
	}
	res.CanCheckIn = !checkedToday

	pendingKey := firstNonEmpty(acc.UID, acc.AccountID)
	today := todayKey()
	if pend, ok := getDoubaoPending(pendingKey); ok {
		if checkedToday {
			setDoubaoPending(pendingKey, nil)
		} else if pend.Day == today {
			res.Status = "pending"
			res.StatusText = "待确认 (已停止重试)"
			res.Details = append(res.Details, fmt.Sprintf("已有待确认记录 (%s)，仅只读回查，不再发写请求", firstNonEmpty(pend.LastCode, "pending")))
			return res
		}
	}

	if checkedToday {
		res.Status = "already"
		res.StatusText = "今日已签到"
		res.Details = append(res.Details, fmt.Sprintf("连续签到 %d 天，累计 %d 天", res.StreakDays, res.TotalDays))
		return res
	}

	// Optional exploration task center (never touches daily_signin!)
	if !readOnly && cfg.TasksEnabled {
		for _, m := range otherTasks {
			code := asString(m["campaign_code"])
			ts := asInt64(m["task_status"])
			if code == "select_work_fields" && ts == 1 && cfg.SelectWorkFields {
				body := map[string]any{
					"event_type": "user_operate",
					"biz_event_name": "select_work_fields",
					"work_field_ids": []string{"office"},
				}
				if est, _, ep, eerr := doJSONRequest(client, http.MethodPost, doubaoBase+doubaoEventPath+"?"+qs, hdr, body); eerr == nil && est == 200 && asInt64(ep["code"]) == 0 {
					res.Details = append(res.Details, "已上报工作领域选择 (office)")
				}
			} else if ts == 2 && asString(m["task_kind"]) != "schema_jump" && asString(m["task_kind"]) != "invite" {
				claimBody := map[string]any{
					"campaign_group_code": group,
					"campaign_item_code":  code,
				}
				title := firstNonEmpty(asString(m["title"]), code)
				cst, _, cp, cerr := doJSONRequest(client, http.MethodPost, doubaoBase+doubaoRewardPath+"?"+qs, hdr, claimBody)
				if cerr != nil {
					res.Details = append(res.Details, fmt.Sprintf("任务领奖异常(%s): %s", title, truncate(cerr.Error(), 80)))
				} else if errMsg := parseDoubaoClaimError(cp, cst); errMsg != "" {
					res.Details = append(res.Details, fmt.Sprintf("任务未领成(%s): %s", title, errMsg))
				} else {
					res.Details = append(res.Details, "任务领奖成功: "+title)
				}
			}
		}
	}

	// Optional external browser webhook (for real browser clicking)
	if !readOnly && cfg.BrowserWebhookURL != "" {
		res.Details = append(res.Details, "已配置外部浏览器 Webhook，尝试触发签到")
		bst, _, bp, berr := doJSONRequest(client, http.MethodPost, cfg.BrowserWebhookURL, map[string]string{"Content-Type": "application/json"}, map[string]any{
			"platform":   "doubaowork",
			"account_id": acc.AccountID,
			"name":       acc.Name,
			"uid":        acc.UID,
		})
		if berr == nil && bst >= 200 && bst < 300 {
			res.Status = "pending"
			res.StatusText = "已触发浏览器签到(待回查)"
			if m := asString(bp["status"]); m != "" {
				res.Details = append(res.Details, "Webhook 响应: "+m)
			}
			return res
		}
		res.Details = append(res.Details, "浏览器 Webhook 调用失败")
	}

	// SAFETY GUARD: pure HTTP landing/checkin is OFF by default due to 710010702 irreversibly burning daily quota!
	if readOnly || !cfg.HTTPCheckinEnabled {
		res.Status = "readonly"
		res.StatusText = fmt.Sprintf("待签到(+%s) · 安全只读", formatFloatCompact(res.DailyCredit))
		res.Details = append(res.Details, "⚠️ 已启用 710010702 安全保护：默认不发送纯 HTTP landing/checkin。请在豆包电脑版官方活动页签到，或配置浏览器 Webhook。")
		return res
	}

	// Explicit opt-in HTTP landing/checkin (atomic pending ledger BEFORE write!)
	pend := &DoubaoPending{
		Day:       today,
		Group:     group,
		Rounds:    1,
		CreatedAt: time.Now().Unix(),
		UpdatedAt: time.Now().Unix(),
	}
	setDoubaoPending(pendingKey, pend)

	body := map[string]any{"scene": group}
	if cfg.SendAgwParam {
		body["AgwCommonParam"] = doubaoAgwCommonParam(acc, cfg)
	}
	cst, _, cp, cerr := doJSONRequest(client, http.MethodPost, doubaoBase+doubaoLandingPath+"?"+qs, hdr, body)
	if cerr != nil {
		pend.LastMsg = truncate(cerr.Error(), 80)
		setDoubaoPending(pendingKey, pend)
		res.Status = "pending"
		res.StatusText = "请求异常(待回查)"
		res.Error = pend.LastMsg
		return res
	}
	ccode := asInt64(cp["code"])
	cmsg := firstNonEmpty(asString(cp["msg"]), asString(cp["message"]))
	if ccode == 710010702 {
		pend.LastCode = "710010702"
		pend.LastMsg = "需要官方活动页 SDK 风控字段"
		setDoubaoPending(pendingKey, pend)
		res.Status = "restricted"
		res.StatusText = "受限 710010702 (已停止重试)"
		res.Error = "landing/checkin 返回 710010702：需要官方活动页 SDK 生成 biz_params，已锁定今日不再重试！"
		return res
	}
	if cst == 200 && ccode == 0 {
		cd := asMap(cp["data"])
		if cd != nil && asBool(cd["checked_in"]) {
			// Mandatory readback verification!
			time.Sleep(2 * time.Second)
			if _, _, vp, verr := doJSONRequest(client, http.MethodPost, doubaoBase+doubaoV3DetailPath+"?"+qs, hdr, map[string]any{"campaign_group_code": group}); verr == nil {
				for _, item := range asSlice(asMap(vp["data"])["tasks"]) {
					m := asMap(item)
					if dc2 := asMap(m["daily_checkin"]); dc2 != nil && asBool(dc2["checked_in_today"]) {
						setDoubaoPending(pendingKey, nil)
						res.Status = "claimed"
						res.StatusText = "签到成功(已回读)"
						res.CheckedIn = true
						res.GainedCredits = res.DailyCredit
						res.Details = append(res.Details, fmt.Sprintf("回读确认 checked_in_today=true (+%s)", formatFloatCompact(res.DailyCredit)))
						return res
					}
				}
			}
		}
	}
	pend.LastCode = fmt.Sprintf("%d", ccode)
	pend.LastMsg = cmsg
	setDoubaoPending(pendingKey, pend)
	res.Status = "pending"
	res.StatusText = fmt.Sprintf("未确认 (code=%d)", ccode)
	res.Error = firstNonEmpty(cmsg, fmt.Sprintf("HTTP %d", cst))
	return res
}
