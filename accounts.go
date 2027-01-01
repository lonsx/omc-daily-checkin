package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type DiscoveredAccount struct {
	Platform   string         `json:"platform"`
	Region     string         `json:"region"`
	AccountID  string         `json:"account_id"`
	FileName   string         `json:"file_name"`
	FilePath   string         `json:"file_path"`
	AuthIndex  string         `json:"auth_index"`
	Name       string         `json:"name"`
	UID        string         `json:"uid"`
	Email      string         `json:"email"`
	CredFormat string         `json:"cred_format"`
	Disabled   bool           `json:"disabled"`
	Raw        map[string]any `json:"-"`
	RawBytes   []byte         `json:"-"`

	AccessToken      string
	RefreshToken     string
	ExpiresMs        int64
	Domain           string
	EnterpriseID     string
	EnterpriseName   string
	Origin           string
	DeviceID         string
	WebID            string
	InstallID        string
	MachineID        string
	ClientID         string
	DevicePrivateKey string
	DevicePublicKey  string
	CookieHeader     string
	Cookies          []map[string]any
}

func jwtSubAndNick(tok string) (string, string) {
	parts := strings.Split(tok, ".")
	if len(parts) < 2 {
		return "", ""
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return "", ""
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return "", ""
	}
	uid := firstNonEmpty(asString(m["sub"]), asString(m["uid"]), asString(m["user_id"]))
	nick := firstNonEmpty(asString(m["preferred_username"]), asString(m["name"]), asString(m["nickname"]), asString(m["email"]))
	return uid, nick
}

func normalizeExpiresMs(v any) int64 {
	n := asInt64(v)
	if n <= 0 {
		return 0
	}
	if n < 10_000_000_000 {
		return n * 1000
	}
	return n
}

func classifyWorkBuddyRegion(site, domain string) string {
	s := strings.ToLower(strings.TrimSpace(site))
	d := strings.ToLower(strings.TrimSpace(domain))
	if strings.Contains(s, "ai") || strings.Contains(s, "intl") || strings.Contains(s, "global") {
		return "intl"
	}
	if strings.Contains(d, "workbuddy.ai") || strings.Contains(d, "codebuddy.ai") {
		return "intl"
	}
	return "cn"
}

func classifyQoderRegion(site, domain string) string {
	s := strings.ToLower(strings.TrimSpace(site))
	d := strings.ToLower(strings.TrimSpace(domain))
	if strings.Contains(s, "cn") || strings.Contains(d, ".com.cn") {
		return "cn"
	}
	if strings.Contains(s, "intl") || strings.Contains(s, "global") || strings.Contains(d, "qoder.sh") {
		return "intl"
	}
	return "cn"
}

func parseAuthDocument(fileName, filePath, authIndex string, disabled bool, rawBytes []byte) *DiscoveredAccount {
	var m map[string]any
	if err := json.Unmarshal(rawBytes, &m); err != nil || len(m) == 0 {
		return nil
	}
	baseName := strings.ToLower(strings.TrimSpace(fileName))
	if strings.HasPrefix(baseName, ".") {
		return nil
	}
	typ := strings.ToLower(firstNonEmpty(asString(m["type"]), asString(m["provider"]), asString(m["oauth_provider"])))
	acc := &DiscoveredAccount{
		FileName:  fileName,
		FilePath:  filePath,
		AuthIndex: authIndex,
		Disabled:  disabled || asBool(m["disabled"]),
		Raw:       m,
		RawBytes:  rawBytes,
		AccountID: strings.TrimSuffix(fileName, ".json"),
	}

	// 1. WorkBuddy: omc-workbuddy-oauth, codebuddy-intl-cpa, and generic fallback
	isWB := typ == "workbuddy" || typ == "workbuddy-ai" || typ == "codebuddy" ||
		strings.HasPrefix(baseName, "workbuddy-") || baseName == "workbuddy.json" ||
		strings.HasPrefix(baseName, "codebuddy-")
	if isWB {
		acc.Platform = "workbuddy"
		authObj := asMap(m["auth"])
		accountObj := asMap(m["account"])
		if authObj != nil && (asString(authObj["accessToken"]) != "" || asString(authObj["refreshToken"]) != "") {
			acc.CredFormat = "codebuddy-intl"
			acc.AccessToken = firstNonEmpty(asString(authObj["accessToken"]), asString(authObj["access_token"]))
			acc.RefreshToken = firstNonEmpty(asString(authObj["refreshToken"]), asString(authObj["refresh_token"]))
			acc.ExpiresMs = normalizeExpiresMs(authObj["expiresAt"])
			acc.Domain = firstNonEmpty(asString(authObj["domain"]), asString(m["domain"]))
			if accountObj != nil {
				acc.UID = firstNonEmpty(asString(accountObj["uid"]), asString(m["uid"]))
				acc.EnterpriseID = firstNonEmpty(asString(accountObj["enterpriseId"]), asString(m["enterprise_id"]))
				acc.Name = firstNonEmpty(asString(accountObj["nickname"]), asString(accountObj["name"]), asString(m["name"]))
			}
			acc.Region = classifyWorkBuddyRegion(asString(m["site"]), acc.Domain)
		} else if asString(m["site"]) != "" && (asString(m["access"]) != "" || asString(m["refresh"]) != "") {
			acc.CredFormat = "omc"
			acc.AccessToken = asString(m["access"])
			acc.RefreshToken = asString(m["refresh"])
			acc.ExpiresMs = normalizeExpiresMs(m["expires"])
			acc.Domain = asString(m["domain"])
			acc.UID = asString(m["uid"])
			acc.Email = asString(m["email"])
			acc.EnterpriseID = asString(m["enterprise_id"])
			acc.EnterpriseName = asString(m["enterprise_name"])
			acc.Name = firstNonEmpty(asString(m["name"]), asString(m["phone"]), acc.Email, acc.UID)
			acc.Region = classifyWorkBuddyRegion(asString(m["site"]), acc.Domain)
		} else {
			acc.CredFormat = "generic"
			acc.AccessToken = firstNonEmpty(asString(m["access"]), asString(m["access_token"]), asString(m["accessToken"]), asString(m["token"]))
			acc.RefreshToken = firstNonEmpty(asString(m["refresh"]), asString(m["refresh_token"]), asString(m["refreshToken"]))
			acc.ExpiresMs = normalizeExpiresMs(m["expires"])
			if acc.ExpiresMs == 0 {
				acc.ExpiresMs = normalizeExpiresMs(m["expiresAt"])
			}
			acc.Domain = asString(m["domain"])
			acc.UID = firstNonEmpty(asString(m["uid"]), asString(m["user_id"]))
			acc.Name = firstNonEmpty(asString(m["name"]), asString(m["nickname"]), asString(m["email"]), acc.UID)
			acc.Region = classifyWorkBuddyRegion(firstNonEmpty(asString(m["site"]), typ), acc.Domain)
		}
		if acc.UID == "" || acc.Name == "" {
			ju, jn := jwtSubAndNick(acc.AccessToken)
			if acc.UID == "" {
				acc.UID = ju
			}
			if acc.Name == "" {
				acc.Name = firstNonEmpty(jn, maskID(acc.UID), acc.FileName)
			}
		}
		if acc.EnterpriseID != "" {
			team := acc.EnterpriseName
			if team == "" {
				tail := acc.EnterpriseID
				if len(tail) > 6 {
					tail = tail[len(tail)-6:]
				}
				team = "企业 " + tail
			}
			if !strings.Contains(acc.Name, team) {
				acc.Name = acc.Name + " · " + team
			}
		}
		if acc.Domain == "" {
			if acc.Region == "intl" {
				acc.Domain = "www.workbuddy.ai"
			} else {
				acc.Domain = "copilot.tencent.com"
			}
		}
		if acc.AccessToken == "" && acc.RefreshToken == "" {
			return nil
		}
		return acc
	}

	// 2. Trae (omc-trae-oauth)
	if typ == "trae" || typ == "trae-cn" || strings.HasPrefix(baseName, "trae-") {
		acc.Platform = "trae"
		acc.CredFormat = "omc"
		acc.AccessToken = firstNonEmpty(asString(m["access"]), asString(m["access_token"]), asString(m["accessToken"]), asString(m["token"]))
		acc.RefreshToken = firstNonEmpty(asString(m["refresh"]), asString(m["refresh_token"]), asString(m["refreshToken"]))
		acc.ExpiresMs = normalizeExpiresMs(m["expires"])
		acc.DeviceID = firstNonEmpty(asString(m["device_id"]), asString(m["deviceId"]))
		acc.MachineID = firstNonEmpty(asString(m["machine_id"]), asString(m["machineId"]))
		acc.ClientID = firstNonEmpty(asString(m["client_id"]), asString(m["clientId"]), "ono9krqynydwx5")
		acc.DevicePrivateKey = asString(m["device_private_key"])
		acc.DevicePublicKey = asString(m["device_public_key"])
		acc.UID = firstNonEmpty(asString(m["uid"]), asString(m["user_id"]))
		acc.Email = asString(m["email"])
		acc.Name = firstNonEmpty(asString(m["name"]), acc.Email, maskID(acc.UID), acc.FileName)
		site := strings.ToLower(firstNonEmpty(asString(m["site"]), asString(m["region"]), typ))
		if strings.Contains(site, "cn") || site == "" {
			acc.Region = "cn"
		} else {
			acc.Region = "intl"
		}
		if acc.AccessToken == "" && acc.RefreshToken == "" {
			return nil
		}
		return acc
	}

	// 3. Qoder (omc-qoder-oauth)
	if typ == "qoder" || typ == "qoder-cn" || strings.HasPrefix(baseName, "qoder-") {
		acc.Platform = "qoder"
		acc.CredFormat = "omc"
		acc.AccessToken = firstNonEmpty(asString(m["device_token"]), asString(m["access"]), asString(m["access_token"]), asString(m["token"]))
		acc.RefreshToken = firstNonEmpty(asString(m["device_refresh"]), asString(m["refresh"]), asString(m["refresh_token"]))
		acc.ExpiresMs = normalizeExpiresMs(m["expires"])
		acc.MachineID = asString(m["machine_id"])
		acc.UID = firstNonEmpty(asString(m["uid"]), asString(m["user_id"]))
		acc.Email = asString(m["email"])
		acc.Name = firstNonEmpty(asString(m["name"]), asString(m["phone"]), acc.Email, maskID(acc.UID), acc.FileName)
		acc.Region = classifyQoderRegion(firstNonEmpty(asString(m["site"]), asString(m["oauth_provider"])), "")
		if acc.AccessToken == "" && acc.RefreshToken == "" {
			return nil
		}
		return acc
	}

	// 4. DoubaoWork (omc-doubaowork-oauth)
	if typ == "doubaowork" || strings.HasPrefix(baseName, "doubaowork-") {
		acc.Platform = "doubaowork"
		acc.CredFormat = "omc"
		acc.Region = "cn"
		acc.UID = asString(m["uid"])
		acc.Email = asString(m["email"])
		acc.Name = firstNonEmpty(asString(m["name"]), acc.Email, maskID(acc.UID), acc.FileName)
		acc.DeviceID = asString(m["device_id"])
		acc.WebID = asString(m["web_id"])
		acc.InstallID = asString(m["install_id"])
		if cs := asSlice(m["cookies"]); len(cs) > 0 {
			parts := make([]string, 0, len(cs))
			for _, item := range cs {
				if cm := asMap(item); cm != nil {
					cn := asString(cm["name"])
					cv := asString(cm["value"])
					if cn != "" {
						parts = append(parts, cn+"="+cv)
						acc.Cookies = append(acc.Cookies, cm)
					}
				}
			}
			acc.CookieHeader = strings.Join(parts, "; ")
		} else if cs := asString(m["cookie"]); cs != "" {
			acc.CookieHeader = cs
		}
		if acc.CookieHeader == "" {
			return nil
		}
		return acc
	}

	// 5. QwenWork (omc-qwenwork-oauth)
	if typ == "qwenwork" || typ == "qwenwork-cn" || strings.HasPrefix(baseName, "qwenwork-") {
		acc.Platform = "qwenwork"
		acc.CredFormat = "omc"
		acc.AccessToken = firstNonEmpty(asString(m["token"]), asString(m["access_token"]), asString(m["access"]))
		acc.RefreshToken = firstNonEmpty(asString(m["refresh_token"]), asString(m["refresh"]))
		acc.Origin = strings.TrimRight(firstNonEmpty(asString(m["origin"]), "https://gateway.qwenwork.cn"), "/")
		if strings.Contains(strings.ToLower(acc.Origin), "qwenwork.ai") {
			acc.Region = "intl"
		} else {
			acc.Region = "cn"
		}
		acc.MachineID = asString(m["machine_id"])
		acc.UID = firstNonEmpty(asString(m["uid"]), asString(m["account_id"]))
		acc.Name = firstNonEmpty(asString(m["display_name"]), asString(m["name"]), asString(m["label"]), maskID(acc.UID), acc.FileName)
		if acc.AccessToken == "" {
			return nil
		}
		return acc
	}

	return nil
}

var (
	accCacheMu   sync.RWMutex
	accCacheList []*DiscoveredAccount
	accCacheAt   time.Time
)

func discoverAccountsCached(maxAge time.Duration) ([]*DiscoveredAccount, error) {
	if maxAge > 0 {
		accCacheMu.RLock()
		if !accCacheAt.IsZero() && time.Since(accCacheAt) < maxAge {
			cp := make([]*DiscoveredAccount, len(accCacheList))
			copy(cp, accCacheList)
			accCacheMu.RUnlock()
			return cp, nil
		}
		accCacheMu.RUnlock()
	}
	return discoverAccounts()
}

func discoverAccounts() ([]*DiscoveredAccount, error) {
	seen := map[string]bool{}
	var out []*DiscoveredAccount

	if files, err := hostAuthListAll(); err == nil {
		for _, f := range files {
			if f.Name == "" {
				continue
			}
			raw, path, err := hostAuthGetRaw(f.AuthIndex)
			if err != nil || len(raw) == 0 {
				continue
			}
			if acc := parseAuthDocument(f.Name, path, f.AuthIndex, f.Disabled, raw); acc != nil {
				seen[strings.ToLower(f.Name)] = true
				out = append(out, acc)
			}
		}
	}

	authDir := getSettings().AuthDir
	if authDir == "" {
		authDir = defaultAuthDir
	}
	if entries, err := os.ReadDir(authDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
				continue
			}
			if seen[strings.ToLower(e.Name())] {
				continue
			}
			full := filepath.Join(authDir, e.Name())
			b, err := os.ReadFile(full)
			if err != nil {
				continue
			}
			if acc := parseAuthDocument(e.Name(), full, "", false, b); acc != nil {
				seen[strings.ToLower(e.Name())] = true
				out = append(out, acc)
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Platform != out[j].Platform {
			return out[i].Platform < out[j].Platform
		}
		if out[i].Region != out[j].Region {
			return out[i].Region < out[j].Region
		}
		return out[i].Name < out[j].Name
	})
	accCacheMu.Lock()
	accCacheList = make([]*DiscoveredAccount, len(out))
	copy(accCacheList, out)
	accCacheAt = time.Now()
	accCacheMu.Unlock()
	return out, nil
}
