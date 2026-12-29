package main

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	traeUGHost      = "https://api.trae.cn"
	traeStatusPath  = "/trae/api/v2/ug/checkin_credits/status"
	traeClaimPath   = "/trae/api/v2/ug/checkin_credits/claim"
	traeEntitlePath = "/trae/api/v2/pay/user_current_entitlement_list"
	traeUsagePath   = "/trae/api/v2/pay/ide_user_ent_usage"
	traeRefreshPath = "/trae/api/v3/oauth/ExchangeToken"
	traeUA          = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Trae/1.0"
)

func traeHeaders(token, deviceID, clientVer string) map[string]string {
	if clientVer == "" {
		clientVer = "1.0.0"
	}
	h := map[string]string{
		"Authorization": "Cloud-IDE-JWT " + token,
		"X-User-Region": "CN",
		"User-Agent":    traeUA,
		"Content-Type":  "application/json",
		"Origin":        "https://www.trae.cn",
		"Referer":       "https://www.trae.cn/",
		"x-device-type": "Windows",
		"x-os-version":  "10.0.19045",
		"x-app-version": clientVer,
	}
	if deviceID != "" {
		h["x-device-id"] = deviceID
	}
	return h
}

func traeSignDeviceProof(privPEM, canonical string) (string, error) {
	block, _ := pem.Decode([]byte(strings.ReplaceAll(privPEM, `\n`, "\n")))
	if block == nil {
		return "", fmt.Errorf("invalid PEM private key")
	}
	var ecKey *ecdsa.PrivateKey
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if ek, ok := k.(*ecdsa.PrivateKey); ok {
			ecKey = ek
		}
	}
	if ecKey == nil {
		if k, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
			ecKey = k
		}
	}
	if ecKey == nil {
		return "", fmt.Errorf("not an ECDSA private key")
	}
	sum := sha256.Sum256([]byte(canonical))
	sig, err := ecdsa.SignASN1(rand.Reader, ecKey, sum[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

func traeTryRefresh(client *http.Client, acc *DiscoveredAccount, clientVer string) error {
	if acc.RefreshToken == "" || acc.DevicePrivateKey == "" || acc.DevicePublicKey == "" {
		return fmt.Errorf("缺少 refreshToken 或设备密钥，无法续期")
	}
	ts := time.Now().Unix()
	var nb [16]byte
	randRead(nb[:])
	nonce := fmt.Sprintf("%x", nb[:])
	clientID := firstNonEmpty(acc.ClientID, "ono9krqynydwx5")
	canonical := strings.Join([]string{"POST", traeRefreshPath, clientID, acc.RefreshToken, fmt.Sprintf("%d", ts), nonce}, "\n")
	sig, err := traeSignDeviceProof(acc.DevicePrivateKey, canonical)
	if err != nil {
		return err
	}
	pubPEM := strings.ReplaceAll(acc.DevicePublicKey, `\n`, "\n")
	body := map[string]any{
		"ClientID":     clientID,
		"RefreshToken": acc.RefreshToken,
		"DeviceProof": map[string]any{
			"Timestamp": ts,
			"Nonce":     nonce,
			"Signature": sig,
		},
		"DeviceInfo": map[string]any{
			"DeviceID":        acc.DeviceID,
			"MachineID":       acc.MachineID,
			"PlatformCode":    "IDE_PC",
			"DeviceType":      "PC",
			"DeviceName":      "PC",
			"ClientVersion":   clientVer,
			"DevicePublicKey": pubPEM,
			"OSInfo":          "Windows",
		},
	}
	st, _, p, err := doJSONRequest(client, http.MethodPost, traeUGHost+traeRefreshPath, map[string]string{
		"User-Agent":   traeUA,
		"Content-Type": "application/json",
	}, body)
	if err != nil {
		return err
	}
	if st < 200 || st >= 300 || !apiCodeOK(p["code"]) {
		return fmt.Errorf("ExchangeToken HTTP %d code=%s %s", st, asString(p["code"]), asString(p["message"]))
	}
	res := asMap(p["Result"])
	if res == nil {
		res = asMap(p["data"])
	}
	if res == nil {
		return fmt.Errorf("ExchangeToken 响应缺 Result")
	}
	newAT := firstNonEmpty(asString(res["Token"]), asString(res["AccessToken"]), asString(res["access_token"]))
	newRT := firstNonEmpty(asString(res["RefreshToken"]), asString(res["refresh_token"]))
	if newAT == "" {
		return fmt.Errorf("ExchangeToken 未返回新 Token")
	}
	acc.AccessToken = newAT
	if newRT != "" {
		acc.RefreshToken = newRT
		acc.Raw["refresh"] = newRT
	}
	acc.Raw["access"] = newAT
	if exp := asInt64(res["TokenExpireAt"]); exp > 0 {
		acc.ExpiresMs = normalizeExpiresMs(exp)
		acc.Raw["expires"] = acc.ExpiresMs
	}
	// CRITICAL: persist rotated refresh token back into CPA auth file immediately!
	if err := saveAuthFile(acc); err != nil {
		return fmt.Errorf("续期成功但回写凭据失败: %w", err)
	}
	return nil
}

func traeFetchCredits(client *http.Client, token, deviceID, clientVer string, warnDays int) (string, string) {
	hdr := traeHeaders(token, deviceID, clientVer)
	st, _, p, err := doJSONRequest(client, http.MethodPost, traeUGHost+traeEntitlePath, hdr, map[string]any{})
	if err != nil || st < 200 || st >= 300 || p == nil {
		return "", ""
	}
	now := time.Now()
	cutoff := now.AddDate(0, 0, warnDays)
	var expWarn string

	// Check new top-level total_balance / total_quota + credit_category_summaries
	if bal, okB := asFloat(p["total_balance"]); okB {
		quota, _ := asFloat(p["total_quota"])
		used := quota - bal
		if used < 0 {
			used = 0
		}
		for _, item := range asSlice(p["credit_category_summaries"]) {
			cm := asMap(item)
			if cm == nil {
				continue
			}
			expMs := normalizeExpiresMs(cm["earliest_expire_time_ms"])
			expCred, _ := asFloat(cm["earliest_expiring_credits"])
			if expMs > 0 && expCred > 0 {
				t := time.UnixMilli(expMs)
				if t.After(now) && !t.After(cutoff) && expWarn == "" {
					expWarn = fmt.Sprintf("%s 积分将于 %s 到期", formatFloatCompact(expCred), t.In(loadLocation("Asia/Shanghai")).Format("2006-01-02"))
				}
			}
		}
		return fmt.Sprintf("余 %s / 总 %s (已用 %s)", formatFloatCompact(bal), formatFloatCompact(quota), formatFloatCompact(used)), expWarn
	}

	// Fallback: legacy user_entitlement_pack_list
	packs := asSlice(p["user_entitlement_pack_list"])
	if len(packs) == 0 {
		if d := asMap(p["data"]); d != nil {
			packs = asSlice(d["user_entitlement_pack_list"])
		}
	}
	if len(packs) == 0 {
		return "", ""
	}
	totalLimit := 0.0
	totalUsed := 0.0
	for _, item := range packs {
		m := asMap(item)
		if m == nil {
			continue
		}
		base := asMap(m["entitlement_base_info"])
		usage := asMap(m["usage"])
		quota := asMap(base["quota"])
		lim, _ := asFloat(quota["basic_usage_limit"])
		if lim == 0 {
			lim, _ = asFloat(quota["advanced_model_request_limit"])
		}
		used, _ := asFloat(usage["basic_usage_amount"])
		if used == 0 {
			used, _ = asFloat(usage["advanced_model_amount"])
		}
		if bl, ok := asFloat(quota["bonus_credit_limit"]); ok {
			lim += bl
		}
		if bu, ok := asFloat(usage["bonus_credit_used"]); ok {
			used += bu
		}
		totalLimit += lim
		totalUsed += used
		endTs := asInt64(base["end_time"])
		if endTs > 0 && lim-used > 0 {
			t := time.UnixMilli(normalizeExpiresMs(endTs))
			if t.After(now) && !t.After(cutoff) && expWarn == "" {
				expWarn = fmt.Sprintf("%s 积分将于 %s 到期", formatFloatCompact(lim-used), t.In(loadLocation("Asia/Shanghai")).Format("2006-01-02"))
			}
		}
	}
	if totalLimit > 0 {
		rem := totalLimit - totalUsed
		if rem < 0 {
			rem = 0
		}
		return fmt.Sprintf("余 %s / 总 %s (已用 %s)", formatFloatCompact(rem), formatFloatCompact(totalLimit), formatFloatCompact(totalUsed)), expWarn
	}
	return "", expWarn
}

func traeCooldownMinutes(cfg TraeConfig) int {
	h := nowLocal().Hour()
	for _, ph := range cfg.PeakHours {
		if ph == h {
			return cfg.PeakCooldown
		}
	}
	return cfg.CooldownMin
}

func runTraeAccount(acc *DiscoveredAccount, settings PluginSettings, readOnly bool) (AccountResult, bool) {
	cfg := settings.Trae
	res := AccountResult{
		Platform:   "trae",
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
		return res, false
	}
	if acc.Region == "intl" {
		res.Status = "skipped"
		res.StatusText = "Trae 国际版暂无每日签到"
		return res, false
	}
	if acc.DeviceID == "" {
		res.Details = append(res.Details, "警告: 凭据缺 device_id，易触发 9074")
	}

	// Check 9074 cooldown
	cdKey := firstNonEmpty(acc.UID, acc.AccountID)
	nowSec := time.Now().Unix()
	if until := getTraeCooldown(cdKey); until > nowSec && !readOnly {
		remMin := (until - nowSec + 59) / 60
		res.Status = "cooldown"
		res.CooldownUntil = until
		res.StatusText = fmt.Sprintf("9074 冷却中 (%d 分钟)", remMin)
		res.Details = append(res.Details, "上次触发 9074 限流，等待冷却窗口结束后补签")
		return res, false
	}

	client := newHTTPClient(effectiveProxyURL(settings.Schedule), 20*time.Second)
	hdr := traeHeaders(acc.AccessToken, acc.DeviceID, cfg.ClientVersion)

	// Step 1: status-before-claim (always use account's real device_id!)
	st, _, p, err := doJSONRequest(client, http.MethodPost, traeUGHost+traeStatusPath, hdr, map[string]any{})
	if err != nil {
		res.Status = "failed"
		res.StatusText = "状态查询失败"
		res.Error = truncate(err.Error(), 120)
		return res, false
	}
	code := asInt64(p["code"])
	if st == 401 || st == 403 || code == 1001 || code == 1002 {
		if !readOnly && settings.Schedule.AllowTokenRefresh {
			if rerr := traeTryRefresh(client, acc, cfg.ClientVersion); rerr == nil {
				hdr = traeHeaders(acc.AccessToken, acc.DeviceID, cfg.ClientVersion)
				st, _, p, err = doJSONRequest(client, http.MethodPost, traeUGHost+traeStatusPath, hdr, map[string]any{})
				code = asInt64(p["code"])
				if err != nil {
					res.Status = "failed"
					res.StatusText = "续期后查询失败"
					res.Error = err.Error()
					return res, false
				}
			} else {
				res.Status = "failed"
				res.StatusText = "鉴权失效且续期失败"
				res.Error = rerr.Error()
				return res, false
			}
		} else {
			res.Status = "failed"
			res.StatusText = "登录凭据已失效"
			res.Error = "请在 OMC 中重新登录 Trae 或刷新凭据"
			return res, false
		}
	}

	if st < 200 || st >= 300 || code != 0 {
		msg := firstNonEmpty(asString(p["message"]), asString(p["msg"]), fmt.Sprintf("HTTP %d code=%d", st, code))
		res.Status = "failed"
		res.StatusText = "状态查询异常"
		res.Error = msg
		return res, false
	}

	enabled := asBool(p["enable"])
	checked := asBool(p["checked_in"]) || asBool(p["did_checked_in"])
	baseCredit, _ := asFloat(p["credits"])
	extraCredit, _ := asFloat(p["extra_credits"])
	// Note: Trae credits pack actually grants `credits` (e.g. 50); `extra_credits` is a conditional bonus field, not guaranteed on ordinary daily check-in.
	res.DailyCredit = baseCredit
	res.CheckedIn = checked
	res.CanCheckIn = enabled && !checked

	if cfg.MonitorCredits {
		bal, warn := traeFetchCredits(client, acc.AccessToken, acc.DeviceID, cfg.ClientVersion, settings.Schedule.ExpiryWarnDays)
		res.BalanceText = bal
		res.ExpiryWarn = warn
	}

	if !enabled {
		res.Status = "skipped"
		res.StatusText = "签到活动未开启"
		return res, false
	}
	if checked {
		res.Status = "already"
		res.StatusText = "今日已签到"
		if extraCredit > 0 {
			res.Details = append(res.Details, fmt.Sprintf("每日签到 +%s (接口另标 extra %s)", formatFloatCompact(baseCredit), formatFloatCompact(extraCredit)))
		} else {
			res.Details = append(res.Details, fmt.Sprintf("每日签到 +%s 积分", formatFloatCompact(baseCredit)))
		}
		setTraeCooldown(cdKey, 0)
		return res, false
	}
	if readOnly || !cfg.CheckinEnabled {
		res.Status = "pending"
		res.StatusText = fmt.Sprintf("待签到 (+%s)", formatFloatCompact(res.DailyCredit))
		if extraCredit > 0 {
			res.Details = append(res.Details, fmt.Sprintf("可领 +%s (接口另标 extra %s)", formatFloatCompact(baseCredit), formatFloatCompact(extraCredit)))
		} else {
			res.Details = append(res.Details, fmt.Sprintf("可领 +%s 积分", formatFloatCompact(baseCredit)))
		}
		return res, false
	}

	// Step 2: Single claim request (never retry immediately on 9074!)
	cst, _, cp, cerr := doJSONRequest(client, http.MethodPost, traeUGHost+traeClaimPath, hdr, map[string]any{})
	if cerr != nil {
		res.Status = "failed"
		res.StatusText = "签到请求失败"
		res.Error = truncate(cerr.Error(), 120)
		return res, false
	}
	ccode := asInt64(cp["code"])
	cmsg := firstNonEmpty(asString(cp["message"]), asString(cp["msg"]))
	if cst == 200 && ccode == 0 {
		gained := baseCredit
		if g, ok := asFloat(cp["credits"]); ok && g > 0 {
			gained = g
		}
		if gained <= 0 {
			gained = res.DailyCredit
		}
		res.Status = "claimed"
		res.StatusText = "签到成功"
		res.CheckedIn = true
		res.GainedCredits = gained
		setTraeCooldown(cdKey, 0)
		if extraCredit > 0 {
			res.Details = append(res.Details, fmt.Sprintf("签到成功: +%s 积分 (接口另标 extra %s)", formatFloatCompact(gained), formatFloatCompact(extraCredit)))
		} else {
			res.Details = append(res.Details, fmt.Sprintf("签到成功: +%s 积分", formatFloatCompact(gained)))
		}
		if cfg.ReadbackVerify {
			if rst, _, rp, rerr := doJSONRequest(client, http.MethodPost, traeUGHost+traeStatusPath, hdr, map[string]any{}); rerr == nil && rst == 200 && asInt64(rp["code"]) == 0 {
				if asBool(rp["checked_in"]) || asBool(rp["did_checked_in"]) {
					res.Details = append(res.Details, "回读确认: checked_in=true")
				}
			}
		}
		return res, false
	}
	if ccode == 9004 || ccode == 9095 {
		res.Status = "already"
		res.StatusText = "今日已签到"
		res.CheckedIn = true
		setTraeCooldown(cdKey, 0)
		res.Details = append(res.Details, fmt.Sprintf("本设备今日已签到 (code=%d)", ccode))
		return res, false
	}
	if ccode == 9074 || cst == 429 || cst >= 500 {
		cdMin := traeCooldownMinutes(cfg)
		until := time.Now().Unix() + int64(cdMin*60)
		setTraeCooldown(cdKey, until)
		res.Status = "cooldown"
		res.CooldownUntil = until
		res.StatusText = fmt.Sprintf("排队限流 9074 (冷却 %d 分钟)", cdMin)
		res.Details = append(res.Details, fmt.Sprintf("参与用户太多 (code=%d HTTP %d)，已设置 %d 分钟冷却", ccode, cst, cdMin))
		return res, ccode == 9074 || cst == 429
	}
	res.Status = "failed"
	res.StatusText = fmt.Sprintf("签到失败 (code=%d)", ccode)
	res.Error = firstNonEmpty(cmsg, fmt.Sprintf("HTTP %d code=%d", cst, ccode))
	return res, false
}

func asFloatVal(v any) float64 {
	f, _ := asFloat(v)
	return f
}
