package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func sendNotification(cfg NotifyConfig, proxyURL, title, body string) []string {
	client := newHTTPClient(proxyURL, 15*time.Second)
	var errs []string
	var sent int

	if cfg.PushPlusToken != "" {
		st, _, p, err := doJSONRequest(client, http.MethodPost, "https://www.pushplus.plus/send", nil, map[string]any{
			"token":    cfg.PushPlusToken,
			"title":    title,
			"content":  body,
			"template": "txt",
		})
		if err != nil || st < 200 || st >= 300 || (p != nil && asInt64(p["code"]) != 200) {
			errs = append(errs, "PushPlus 失败")
		} else {
			sent++
		}
	}
	if cfg.BarkURL != "" {
		u := strings.TrimRight(cfg.BarkURL, "/") + "/" + url.PathEscape(title) + "/" + url.PathEscape(truncate(body, 600))
		st, _, _, err := doJSONRequest(client, http.MethodGet, u, nil, nil)
		if err != nil || st < 200 || st >= 300 {
			errs = append(errs, "Bark 失败")
		} else {
			sent++
		}
	}
	if cfg.WxPusherAppToken != "" && cfg.WxPusherUID != "" {
		st, _, _, err := doJSONRequest(client, http.MethodPost, "https://wxpusher.zjiecode.com/api/send/message", nil, map[string]any{
			"appToken":    cfg.WxPusherAppToken,
			"content":     title + "\n\n" + body,
			"contentType": 1,
			"uids":        []string{cfg.WxPusherUID},
		})
		if err != nil || st < 200 || st >= 300 {
			errs = append(errs, "WxPusher 失败")
		} else {
			sent++
		}
	}
	if cfg.ServerChanKey != "" {
		u := fmt.Sprintf("https://sctapi.ftqq.com/%s.send", url.PathEscape(cfg.ServerChanKey))
		st, _, _, err := doJSONRequest(client, http.MethodPost, u, nil, map[string]any{
			"title": title,
			"desp":  body,
		})
		if err != nil || st < 200 || st >= 300 {
			errs = append(errs, "Server酱 失败")
		} else {
			sent++
		}
	}
	if cfg.WeComWebhook != "" {
		st, _, _, err := doJSONRequest(client, http.MethodPost, cfg.WeComWebhook, nil, map[string]any{
			"msgtype": "text",
			"text":    map[string]any{"content": title + "\n" + body},
		})
		if err != nil || st < 200 || st >= 300 {
			errs = append(errs, "企业微信群机器人失败")
		} else {
			sent++
		}
	}
	if cfg.QywxAM != "" {
		if err := sendQywxAM(client, cfg.QywxAM, title+"\n\n"+body); err != nil {
			errs = append(errs, "企业微信应用消息失败: "+err.Error())
		} else {
			sent++
		}
	}
	if cfg.DingTalkWebhook != "" {
		st, _, _, err := doJSONRequest(client, http.MethodPost, cfg.DingTalkWebhook, nil, map[string]any{
			"msgtype": "text",
			"text":    map[string]any{"content": title + "\n" + body},
		})
		if err != nil || st < 200 || st >= 300 {
			errs = append(errs, "钉钉失败")
		} else {
			sent++
		}
	}
	if cfg.FeishuWebhook != "" {
		payload := map[string]any{
			"msg_type": "text",
			"content":  map[string]any{"text": title + "\n" + body},
		}
		if cfg.FeishuSecret != "" {
			ts := fmt.Sprintf("%d", time.Now().Unix())
			strToSign := ts + "\n" + cfg.FeishuSecret
			mac := hmac.New(sha256.New, []byte(strToSign))
			payload["timestamp"] = ts
			payload["sign"] = base64.StdEncoding.EncodeToString(mac.Sum(nil))
		}
		st, _, _, err := doJSONRequest(client, http.MethodPost, cfg.FeishuWebhook, nil, payload)
		if err != nil || st < 200 || st >= 300 {
			errs = append(errs, "飞书失败")
		} else {
			sent++
		}
	}
	if cfg.TelegramBotToken != "" && cfg.TelegramChatID != "" {
		u := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", cfg.TelegramBotToken)
		st, _, _, err := doJSONRequest(client, http.MethodPost, u, nil, map[string]any{
			"chat_id": cfg.TelegramChatID,
			"text":    title + "\n\n" + body,
		})
		if err != nil || st < 200 || st >= 300 {
			errs = append(errs, "Telegram 失败")
		} else {
			sent++
		}
	}
	if sent == 0 && len(errs) == 0 {
		return []string{"未配置任何推送渠道"}
	}
	return errs
}

func sendQywxAM(client *http.Client, raw, content string) error {
	parts := strings.Split(strings.TrimSpace(raw), ",")
	if len(parts) < 4 {
		return fmt.Errorf("QYWX_AM 格式需为 corpid,corpsecret,touser,agentid[,media_id]")
	}
	corpid := strings.TrimSpace(parts[0])
	corpsecret := strings.TrimSpace(parts[1])
	touser := strings.TrimSpace(parts[2])
	agentid := asInt64(strings.TrimSpace(parts[3]))
	if corpid == "" || corpsecret == "" || touser == "" || agentid <= 0 {
		return fmt.Errorf("QYWX_AM 必填字段不完整")
	}
	tokURL := fmt.Sprintf("https://qyapi.weixin.qq.com/cgi-bin/gettoken?corpid=%s&corpsecret=%s",
		url.QueryEscape(corpid), url.QueryEscape(corpsecret))
	st, _, p, err := doJSONRequest(client, http.MethodGet, tokURL, nil, nil)
	if err != nil || st < 200 || st >= 300 {
		return fmt.Errorf("gettoken HTTP %d", st)
	}
	if asInt64(p["errcode"]) != 0 {
		return fmt.Errorf("gettoken err=%s %s", asString(p["errcode"]), asString(p["errmsg"]))
	}
	tok := asString(p["access_token"])
	if tok == "" {
		return fmt.Errorf("gettoken 返回空 access_token")
	}
	sendURL := "https://qyapi.weixin.qq.com/cgi-bin/message/send?access_token=" + url.QueryEscape(tok)
	payload := map[string]any{
		"touser":  touser,
		"msgtype": "text",
		"agentid": agentid,
		"text":    map[string]any{"content": content},
		"safe":    0,
	}
	st2, _, p2, err2 := doJSONRequest(client, http.MethodPost, sendURL, nil, payload)
	if err2 != nil || st2 < 200 || st2 >= 300 {
		return fmt.Errorf("send HTTP %d", st2)
	}
	if asInt64(p2["errcode"]) != 0 {
		return fmt.Errorf("send err=%s %s", asString(p2["errcode"]), asString(p2["errmsg"]))
	}
	return nil
}

func buildRunReport(trigger string, results []AccountResult) (title, body string, hasChange, hasFail bool) {
	var claimed, already, pending, failed, readonly, restricted int
	var totalGain float64
	var lines []string
	for _, r := range results {
		switch r.Status {
		case "claimed":
			claimed++
			hasChange = true
		case "already":
			already++
		case "pending", "cooldown":
			pending++
		case "failed":
			failed++
			hasFail = true
		case "restricted":
			restricted++
			hasFail = true
		case "readonly":
			readonly++
		}
		totalGain += r.GainedCredits
		line := fmt.Sprintf("[%s/%s] %s: %s", r.Platform, r.Region, r.Name, r.StatusText)
		if r.GainedCredits > 0 {
			line += fmt.Sprintf(" (+%s)", formatFloatCompact(r.GainedCredits))
		}
		if r.BalanceText != "" {
			line += " | " + r.BalanceText
		}
		if r.ExpiryWarn != "" {
			line += " ⚠️" + r.ExpiryWarn
		}
		if r.Error != "" {
			line += " (" + truncate(r.Error, 60) + ")"
		}
		lines = append(lines, line)
	}
	title = fmt.Sprintf("OMC 签到报告 (%s): 成功%d 已签%d 失败%d", trigger, claimed, already, failed)
	if totalGain > 0 {
		title += fmt.Sprintf(" +%s积分", formatFloatCompact(totalGain))
	}
	body = strings.Join(lines, "\n")
	if restricted > 0 || readonly > 0 || pending > 0 {
		body += fmt.Sprintf("\n\n汇总: 成功=%d 已签=%d 待处理=%d 只读=%d 受限=%d 失败=%d", claimed, already, pending, readonly, restricted, failed)
	}
	return title, body, hasChange, hasFail
}
