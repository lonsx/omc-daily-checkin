package main

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

func runQwenWorkAccount(acc *DiscoveredAccount, settings PluginSettings) AccountResult {
	res := AccountResult{
		Platform:   "qwenwork",
		Region:     acc.Region,
		AccountID:  acc.AccountID,
		FileName:   acc.FileName,
		Name:       acc.Name,
		UID:        acc.UID,
		CredFormat: acc.CredFormat,
		Disabled:   acc.Disabled,
		ReadOnly:   true,
		Status:     "readonly",
		StatusText: "只读监控 (无公开签到接口)",
	}
	if acc.Disabled {
		res.Status = "skipped"
		res.StatusText = "账号已禁用"
		return res
	}
	origin := strings.TrimRight(firstNonEmpty(acc.Origin, "https://gateway.qwenwork.cn"), "/")
	client := newHTTPClient(effectiveProxyURL(settings.Schedule), 20*time.Second)
	hdr := map[string]string{
		"Authorization":     "Bearer " + acc.AccessToken,
		"X-QwenWork-Client": "desktop",
		"Accept":            "application/json",
	}

	st, _, p, err := doJSONRequest(client, http.MethodGet, origin+"/api/v1/adapter/user/account-context?include=user,plan,quota,page", hdr, nil)
	if err != nil {
		res.Status = "failed"
		res.StatusText = "额度查询失败"
		res.Error = truncate(err.Error(), 120)
		return res
	}
	if st == 401 || st == 403 {
		res.Status = "failed"
		res.StatusText = "登录凭据已失效"
		res.Error = fmt.Sprintf("HTTP %d，请在 OMC 中重新登录千问办公", st)
		return res
	}
	if st < 200 || st >= 300 || !apiCodeOK(p["code"]) {
		res.Status = "failed"
		res.StatusText = "接口返回异常"
		res.Error = fmt.Sprintf("HTTP %d code=%s", st, asString(p["code"]))
		return res
	}
	data := asMap(p["data"])
	planName := ""
	if pl := asMap(data["plan"]); pl != nil {
		planName = asString(pl["name"])
	}
	if q := asMap(data["quota"]); q != nil {
		rem, _ := asFloat(q["remaining"])
		res.TotalCredits = rem
		res.BalanceText = fmt.Sprintf("剩余 %s 积分", formatFloatCompact(rem))
		if planName != "" {
			res.BalanceText = planName + " · " + res.BalanceText
		}
		if asBool(q["exceeded"]) {
			res.BalanceText += " (已用尽)"
		}
	}

	// Fetch wallet details (daily / monthly / longterm buckets) & expiry warning
	wst, _, wp, werr := doJSONRequest(client, http.MethodGet, origin+"/api/v1/adapter/user/wallets", hdr, nil)
	if werr == nil && wst >= 200 && wst < 300 && apiCodeOK(wp["code"]) {
		wd := asMap(wp["data"])
		dailyBal, _ := asFloat(asMap(wd["daily_credits"])["total_balance"])
		monthlyBal, _ := asFloat(asMap(wd["monthly_credits"])["total_balance"])
		longtermBal, _ := asFloat(asMap(wd["longterm_credits"])["total_balance"])
		res.Details = append(res.Details, fmt.Sprintf("钱包分桶: 每日=%s · 月度=%s · 长期=%s",
			formatFloatCompact(dailyBal), formatFloatCompact(monthlyBal), formatFloatCompact(longtermBal)))
		res.Details = append(res.Details, "每日保活: 定时访问 account-context/wallets 维持登录态（若上游当日发放每日积分，余额变化会直接体现）")
		activeW := asMap(wd["active_wallets"])
		now := time.Now()
		cutoff := now.AddDate(0, 0, settings.Schedule.ExpiryWarnDays)
		expSoon := 0.0
		var earliest time.Time
		for _, item := range asSlice(activeW["wallets"]) {
			wm := asMap(item)
			if wm == nil {
				continue
			}
			bal, _ := asFloat(wm["balance"])
			vt := asString(wm["valid_to"])
			t := parseLooseTime(vt)
			expStr := vt
			if !t.IsZero() {
				expStr = t.Format("2006-01-02")
				if bal > 0 && t.After(now) && !t.After(cutoff) {
					expSoon += bal
					if earliest.IsZero() || t.Before(earliest) {
						earliest = t
					}
				}
			}
			res.Tasks = append(res.Tasks, TaskStatusItem{
				Code:   "wallet",
				Title:  "积分钱包",
				Status: "有效",
				Reward: formatFloatCompact(bal) + " 积分",
				Note:   "有效期至 " + expStr,
			})
		}
		if expSoon > 0 {
			res.ExpiryWarn = fmt.Sprintf("%s 积分将于 %s 到期", formatFloatCompact(expSoon), earliest.Format("2006-01-02"))
		}
	}

	if planName != "" {
		res.Details = append(res.Details, fmt.Sprintf("当前套餐: %s · 千问办公暂无公开 HTTP 签到/任务领奖接口。", planName))
	} else {
		res.Details = append(res.Details, "注: 千问办公暂无公开 HTTP 签到/任务领奖接口。")
	}
	return res
}
