//go:build cgo

package main

/*
#include <stdint.h>
#include <stdlib.h>

typedef struct {
	void* ptr;
	size_t len;
} cliproxy_buffer;

typedef int (*cliproxy_host_call_fn)(void*, const char*, const uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_host_free_fn)(void*, size_t);

typedef struct {
	uint32_t abi_version;
	void* host_ctx;
	cliproxy_host_call_fn call;
	cliproxy_host_free_fn free_buffer;
} cliproxy_host_api;

typedef int (*cliproxy_plugin_call_fn)(char*, uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_plugin_free_fn)(void*, size_t);
typedef void (*cliproxy_plugin_shutdown_fn)(void);

typedef struct {
	uint32_t abi_version;
	cliproxy_plugin_call_fn call;
	cliproxy_plugin_free_fn free_buffer;
	cliproxy_plugin_shutdown_fn shutdown;
} cliproxy_plugin_api;

extern int cliproxyPluginCall(char*, uint8_t*, size_t, cliproxy_buffer*);
extern void cliproxyPluginFree(void*, size_t);
extern void cliproxyPluginShutdown(void);

static const cliproxy_host_api* stored_host;

static void store_host_api(const cliproxy_host_api* host) {
	stored_host = host;
}

static int call_host_api(const char* method, const uint8_t* request, size_t request_len, cliproxy_buffer* response) {
	if (stored_host == NULL || stored_host->call == NULL) {
		return 1;
	}
	return stored_host->call(stored_host->host_ctx, method, request, request_len, response);
}

static void free_host_buffer(void* ptr, size_t len) {
	if (stored_host != NULL && stored_host->free_buffer != NULL && ptr != NULL) {
		stored_host->free_buffer(ptr, len);
	}
}
*/
import "C"

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"
)

const (
	pluginID                = "omc-daily-checkin"
	pluginName              = "OMC Daily Check-in Hub"
	pluginVersion           = "0.3.9"
	abiVersion              = 1
	dashboardTokenHeader    = "X-Omc-Checkin-Token"
	dashboardTokenPlaceholder = "__OMC_CHECKIN_TOKEN__"
	pluginLogoURL           = "https://raw.githubusercontent.com/lonsx/omc-daily-checkin/main/assets/logo.svg"
)

//go:embed dashboard.html
var dashboardHTML []byte

//go:embed assets/logo.svg
var pluginLogoSVG []byte

//go:embed assets/omc.json
var omcDescriptorJSON []byte

//go:embed assets/registry.json
var storeRegistryJSON []byte

//go:embed assets/omc-doubao-helper.zip
var doubaoExtZIP []byte

var (
	dashTokenOnce  sync.Once
	dashTokenValue string
)

func getDashToken() string {
	dashTokenOnce.Do(func() {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			dashTokenValue = fmt.Sprintf("%x", time.Now().UnixNano())
			return
		}
		dashTokenValue = hex.EncodeToString(b[:])
	})
	return dashTokenValue
}

func validDashToken(headers map[string][]string, query map[string][]string) bool {
	tok := getDashToken()
	for k, vals := range headers {
		if !strings.EqualFold(k, dashboardTokenHeader) {
			continue
		}
		for _, v := range vals {
			if subtle.ConstantTimeCompare([]byte(v), []byte(tok)) == 1 {
				return true
			}
		}
	}
	if query != nil {
		for _, v := range query["_t"] {
			if subtle.ConstantTimeCompare([]byte(v), []byte(tok)) == 1 {
				return true
			}
		}
	}
	return false
}

type pluginEnvelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *pluginError    `json:"error,omitempty"`
}

type pluginError struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	HTTPStatus int    `json:"http_status,omitempty"`
}

type managementRegistrationResponse struct {
	Routes    []managementRoute `json:"routes,omitempty"`
	Resources []resourceRoute   `json:"resources,omitempty"`
}

type resourceRoute struct {
	Path        string `json:"path"`
	Menu        string `json:"menu,omitempty"`
	Description string `json:"description,omitempty"`
}

type managementRoute struct {
	Method      string `json:"method"`
	Path        string `json:"path"`
	Description string `json:"description,omitempty"`
}

type managementRequestEnvelope struct {
	Method  string              `json:"method"`
	Path    string              `json:"path"`
	Query   map[string][]string `json:"query,omitempty"`
	Headers map[string][]string `json:"headers,omitempty"`
	Body    []byte              `json:"body,omitempty"`
}

type managementResponseEnvelope struct {
	StatusCode int                 `json:"status_code"`
	Headers    map[string][]string `json:"headers,omitempty"`
	Body       []byte              `json:"body,omitempty"`
}

type hostAuthFileEntry struct {
	ID        string `json:"id"`
	AuthIndex string `json:"auth_index"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Provider  string `json:"provider"`
	Type      string `json:"type"`
	Disabled  bool   `json:"disabled"`
}

type hostAuthListResp struct {
	Files []hostAuthFileEntry `json:"files"`
}

type hostAuthGetResp struct {
	AuthIndex string          `json:"auth_index"`
	Name      string          `json:"name"`
	Path      string          `json:"path"`
	JSON      json.RawMessage `json:"json"`
}

func hostCall(method string, payload []byte) ([]byte, error) {
	cMethod := C.CString(method)
	defer C.free(unsafe.Pointer(cMethod))
	var ptr *C.uint8_t
	if len(payload) > 0 {
		ptr = (*C.uint8_t)(unsafe.Pointer(&payload[0]))
	}
	var out C.cliproxy_buffer
	rc := C.call_host_api(cMethod, ptr, C.size_t(len(payload)), &out)
	if out.ptr != nil {
		defer C.free_host_buffer(out.ptr, out.len)
	}
	if rc != 0 {
		if out.ptr != nil && out.len > 0 {
			return nil, fmt.Errorf("host call %s failed (rc=%d): %s", method, rc, string(C.GoBytes(out.ptr, C.int(out.len))))
		}
		return nil, fmt.Errorf("host call %s failed (rc=%d)", method, rc)
	}
	if out.ptr == nil || out.len == 0 {
		return nil, nil
	}
	buf := make([]byte, int(out.len))
	copy(buf, unsafe.Slice((*byte)(out.ptr), int(out.len)))
	return buf, nil
}

func hostUnwrap(raw []byte, method string) (json.RawMessage, error) {
	var env pluginEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("%s: decode envelope: %w", method, err)
	}
	if !env.OK {
		if env.Error != nil {
			return nil, fmt.Errorf("%s: %s (%s)", method, env.Error.Message, env.Error.Code)
		}
		return nil, fmt.Errorf("%s: host error", method)
	}
	return env.Result, nil
}

func hostAuthListAll() ([]hostAuthFileEntry, error) {
	raw, err := hostCall("host.auth.list", nil)
	if err != nil {
		return nil, err
	}
	res, err := hostUnwrap(raw, "host.auth.list")
	if err != nil {
		return nil, err
	}
	var out hostAuthListResp
	if err := json.Unmarshal(res, &out); err != nil {
		return nil, err
	}
	return out.Files, nil
}

func hostAuthGetRaw(authIndex string) ([]byte, string, error) {
	req, _ := json.Marshal(map[string]string{"auth_index": authIndex})
	raw, err := hostCall("host.auth.get", req)
	if err != nil {
		return nil, "", err
	}
	res, err := hostUnwrap(raw, "host.auth.get")
	if err != nil {
		return nil, "", err
	}
	var out hostAuthGetResp
	if err := json.Unmarshal(res, &out); err != nil {
		return nil, "", err
	}
	return out.JSON, out.Path, nil
}

func saveAuthFile(acc *DiscoveredAccount) error {
	raw, err := json.MarshalIndent(acc.Raw, "", "  ")
	if err != nil {
		return err
	}
	if acc.FileName != "" {
		req, _ := json.Marshal(map[string]any{
			"name": acc.FileName,
			"json": json.RawMessage(raw),
		})
		if respRaw, err := hostCall("host.auth.save", req); err == nil {
			if _, uerr := hostUnwrap(respRaw, "host.auth.save"); uerr == nil {
				return nil
			}
		}
	}
	if acc.FilePath != "" {
		tmp := acc.FilePath + ".tmp"
		if err := os.WriteFile(tmp, raw, 0o600); err != nil {
			return err
		}
		return os.Rename(tmp, acc.FilePath)
	}
	return fmt.Errorf("no target auth file to save")
}

func writeResponse(response *C.cliproxy_buffer, data []byte) {
	if response == nil || len(data) == 0 {
		return
	}
	mem := C.malloc(C.size_t(len(data)))
	if mem == nil {
		return
	}
	copy(unsafe.Slice((*byte)(mem), len(data)), data)
	response.ptr = mem
	response.len = C.size_t(len(data))
}

func okResp(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(pluginEnvelope{OK: true, Result: b})
}

func errEnvelope(code, msg string, status int) []byte {
	b, _ := json.Marshal(pluginEnvelope{
		OK: false,
		Error: &pluginError{
			Code:       code,
			Message:    msg,
			HTTPStatus: status,
		},
	})
	return b
}

func mgmtResp(status int, contentType string, body []byte) ([]byte, error) {
	return okResp(managementResponseEnvelope{
		StatusCode: status,
		Headers: map[string][]string{
			"Content-Type":  {contentType},
			"Cache-Control": {"no-store, no-cache, must-revalidate"},
		},
		Body: body,
	})
}

func mgmtJSON(status int, v any) ([]byte, error) {
	b, _ := json.Marshal(v)
	return mgmtResp(status, "application/json; charset=utf-8", b)
}

func mgmtJSONErr(status int, code, msg string) ([]byte, error) {
	return mgmtJSON(status, map[string]any{
		"ok":    false,
		"error": map[string]any{"code": code, "message": msg},
	})
}

//export cliproxy_plugin_init
func cliproxy_plugin_init(host *C.cliproxy_host_api, plugin *C.cliproxy_plugin_api) C.int {
	if plugin == nil {
		return 1
	}
	C.store_host_api(host)
	plugin.abi_version = C.uint32_t(abiVersion)
	plugin.call = C.cliproxy_plugin_call_fn(C.cliproxyPluginCall)
	plugin.free_buffer = C.cliproxy_plugin_free_fn(C.cliproxyPluginFree)
	plugin.shutdown = C.cliproxy_plugin_shutdown_fn(C.cliproxyPluginShutdown)
	ensureStateLoaded()
	fmt.Fprintf(os.Stderr, "[%s] initialized v%s\n", pluginID, pluginVersion)
	return 0
}

//export cliproxyPluginCall
func cliproxyPluginCall(method *C.char, request *C.uint8_t, requestLen C.size_t, response *C.cliproxy_buffer) C.int {
	if response != nil {
		response.ptr = nil
		response.len = 0
	}
	if method == nil {
		writeResponse(response, errEnvelope("invalid_method", "method is required", 0))
		return 1
	}
	var raw []byte
	if request != nil && requestLen > 0 {
		raw = make([]byte, int(requestLen))
		copy(raw, unsafe.Slice((*byte)(unsafe.Pointer(request)), int(requestLen)))
	}
	out, err := handleMethod(C.GoString(method), raw)
	if err != nil {
		writeResponse(response, errEnvelope("plugin_error", err.Error(), 0))
		return 1
	}
	writeResponse(response, out)
	return 0
}

//export cliproxyPluginFree
func cliproxyPluginFree(ptr unsafe.Pointer, _ C.size_t) {
	if ptr != nil {
		C.free(ptr)
	}
}

//export cliproxyPluginShutdown
func cliproxyPluginShutdown() {
	// Deliberate no-op to avoid SIGSEGV during host teardown of c-shared Go runtime.
}

func handleMethod(method string, raw []byte) ([]byte, error) {
	switch method {
	case "plugin.register", "plugin.reconfigure":
		var regReq struct {
			Config map[string]any `json:"config"`
		}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &regReq)
			applyYamlConfigOverrides(regReq.Config)
		}
		return okResp(map[string]any{
			"schema_version": 6,
			"metadata": map[string]any{
				"Name":             pluginID,
				"Version":          pluginVersion,
				"Author":           "lonsx",
				"GitHubRepository": "https://github.com/lonsx/omc-daily-checkin",
				"Logo":             pluginLogoURL,
				"ConfigFields":     []any{},
			},
			"capabilities": map[string]any{
				"management_api": true,
			},
		})
	case "management.register":
		return handleManagementRegister()
	case "management.handle":
		return handleManagementHandle(raw)
	default:
		return errEnvelope("unknown_method", "unknown method: "+method, 404), nil
	}
}

func handleManagementRegister() ([]byte, error) {
	startScheduler()
	return okResp(managementRegistrationResponse{
		Resources: []resourceRoute{
			{
				Path:        "/dashboard",
				Menu:        "每日签到中心",
				Description: "WorkBuddy / Trae / Qoder / 豆包工作 / 千问办公 多账号自动签到与额度监控",
			},
			{
				Path:        "/logo.svg",
				Description: "OMC Daily Check-in Hub icon",
			},
			{
				Path:        "/omc.json",
				Description: "OMC plugin descriptor metadata",
			},
			{
				Path:        "/registry.json",
				Description: "Local CPA plugin store registry feed for OMC card metadata",
			},
			{
				Path:        "/doubao-ext.zip",
				Description: "Downloadable Chrome/Edge extension for DoubaoWork check-in",
			},
			{
				Path:        "/api/doubao/bridge",
				Description: "Browser extension status polling and check-in result reporting endpoint",
			},
			{
				Path:        "/api/history",
				Description: "按需懒加载签到执行历史记录",
			},
			{
				Path:        "/api/state",
				Description: "获取各平台账号、最新签到结果与配置（精简响应，历史记录按需加载）",
			},
			{
				Path:        "/api/run",
				Description: "手动触发全部/指定平台/指定账号签到或只读刷新",
			},
			{
				Path:        "/api/settings/save",
				Description: "保存多平台签到与推送配置",
			},
			{
				Path:        "/api/notify/test",
				Description: "发送测试推送通知",
			},
		},
	})
}

func buildStatePayload(includeHistory bool, forceRefresh bool) map[string]any {
	ensureStateLoaded()
	var accounts []*DiscoveredAccount
	if forceRefresh {
		accounts, _ = discoverAccounts()
	} else {
		accounts, _ = discoverAccountsCached(5 * time.Second)
	}

	stateMu.RLock()
	resCopy := make(map[string]AccountResult, len(appState.Results))
	for k, v := range appState.Results {
		resCopy[k] = v
	}
	histCount := len(appState.History)
	var histCopy []HistoryEntry
	if includeHistory {
		histCopy = make([]HistoryEntry, len(appState.History))
		copy(histCopy, appState.History)
	}
	rawSettings := appState.Settings
	settingsMasked := maskedSettings(rawSettings)
	lastRunAt := appState.LastRunAt
	lastRunMode := appState.LastRunMode
	nextRunAt := appState.NextRunAt
	pendCount := len(appState.DoubaoPending)
	stateMu.RUnlock()

	inheritedProxy := readCPAProxyURL()
	effectiveProxy := effectiveProxyURLWithInherited(rawSettings.Schedule, inheritedProxy)

	type accountView struct {
		AccountResult
		LoggedIn bool `json:"logged_in"`
	}
	platforms := []string{"workbuddy", "trae", "qoder", "doubaowork", "qwenwork"}
	grouped := map[string][]accountView{}
	for _, p := range platforms {
		grouped[p] = []accountView{}
	}
	counts := map[string]int{
		"total":      len(accounts),
		"claimed":    0,
		"already":    0,
		"pending":    0,
		"readonly":   0,
		"restricted": 0,
		"failed":     0,
		"cooldown":   0,
		"skipped":    0,
	}

	for _, acc := range accounts {
		r, ok := resCopy[acc.AccountID]
		if !ok {
			r = AccountResult{
				Platform:   acc.Platform,
				Region:     acc.Region,
				AccountID:  acc.AccountID,
				FileName:   acc.FileName,
				Name:       acc.Name,
				UID:        acc.UID,
				CredFormat: acc.CredFormat,
				Disabled:   acc.Disabled,
				Status:     "pending",
				StatusText: "尚未检测",
			}
		} else {
			r.CredFormat = acc.CredFormat
			r.Disabled = acc.Disabled
			r.Name = acc.Name
			r.Region = acc.Region
		}
		if r.Status == "cooldown" || r.CooldownUntil > 0 {
			if until := getTraeCooldown(firstNonEmpty(acc.UID, acc.AccountID)); until > time.Now().Unix() {
				r.CooldownUntil = until
			} else if r.Status == "cooldown" {
				r.CooldownUntil = 0
			}
		}
		counts[r.Status]++
		grouped[acc.Platform] = append(grouped[acc.Platform], accountView{
			AccountResult: r,
			LoggedIn:      true,
		})
	}

	payload := map[string]any{
		"plugin_id":       pluginID,
		"version":         pluginVersion,
		"running":         isRunning.Load(),
		"progress":        getJobProgress(),
		"server_time":     nowLocal().Format("2006-01-02 15:04:05"),
		"last_run_at":     lastRunAt,
		"last_run_mode":   lastRunMode,
		"next_run_at":     nextRunAt,
		"doubao_pending":  pendCount,
		"inherited_proxy": inheritedProxy,
		"effective_proxy": effectiveProxy,
		"counts":          counts,
		"platforms":       grouped,
		"settings":        settingsMasked,
		"history_count":   histCount,
	}
	if includeHistory {
		payload["history"] = histCopy
	}
	return payload
}

func decodePayloadParam(req managementRequestEnvelope) ([]byte, error) {
	if len(req.Body) > 0 {
		return req.Body, nil
	}
	q := url.Values(req.Query)
	p := strings.TrimSpace(q.Get("payload"))
	if p == "" {
		return nil, nil
	}
	if b, err := base64.RawURLEncoding.DecodeString(p); err == nil {
		return b, nil
	}
	if b, err := base64.URLEncoding.DecodeString(p); err == nil {
		return b, nil
	}
	return []byte(p), nil
}

func handleManagementHandle(raw []byte) ([]byte, error) {
	var req managementRequestEnvelope
	if err := json.Unmarshal(raw, &req); err != nil {
		return errEnvelope("invalid_request", err.Error(), 400), nil
	}
	path := strings.TrimRight(strings.TrimSpace(req.Path), "/")
	q := url.Values(req.Query)

	if strings.HasSuffix(path, "/logo.svg") {
		return okResp(managementResponseEnvelope{
			StatusCode: http.StatusOK,
			Headers: map[string][]string{
				"Content-Type":  {"image/svg+xml; charset=utf-8"},
				"Cache-Control": {"public, max-age=3600"},
			},
			Body: pluginLogoSVG,
		})
	}
	if strings.HasSuffix(path, "/omc.json") {
		return mgmtResp(http.StatusOK, "application/json; charset=utf-8", omcDescriptorJSON)
	}
	if strings.HasSuffix(path, "/registry.json") {
		return mgmtResp(http.StatusOK, "application/json; charset=utf-8", storeRegistryJSON)
	}
	if strings.HasSuffix(path, "/doubao-ext.zip") {
		return okResp(managementResponseEnvelope{
			StatusCode: http.StatusOK,
			Headers: map[string][]string{
				"Content-Type":        {"application/zip"},
				"Content-Disposition": {`attachment; filename="omc-doubao-helper.zip"`},
				"Cache-Control":       {"no-store"},
			},
			Body: doubaoExtZIP,
		})
	}
	if strings.HasSuffix(path, "/dashboard") || strings.HasSuffix(path, "/index.html") ||
		path == "/v0/resource/plugins/"+pluginID || path == "" {
		page := bytes.ReplaceAll(dashboardHTML, []byte(dashboardTokenPlaceholder), []byte(getDashToken()))
		return mgmtResp(http.StatusOK, "text/html; charset=utf-8", page)
	}

	isMutating := strings.HasSuffix(path, "/api/run") ||
		strings.HasSuffix(path, "/api/settings/save") ||
		strings.HasSuffix(path, "/api/notify/test")
	// Resource routes never carry the CPA Management API key; require our per-process page token.
	isMgmtAPI := strings.HasPrefix(path, "/v0/management/") || strings.HasPrefix(path, "/v8/management/")

	if !isMgmtAPI && isMutating && !validDashToken(req.Headers, req.Query) {
		return mgmtJSONErr(http.StatusForbidden, "forbidden", "缺少有效的页面安全令牌，请刷新页面后重试")
	}

	switch {
	case strings.HasSuffix(path, "/api/state"):
		includeHist := q.Get("full") == "1" || q.Get("history") == "1"
		forceRefresh := q.Get("refresh") == "1"
		return mgmtJSON(http.StatusOK, buildStatePayload(includeHist, forceRefresh))

	case strings.HasSuffix(path, "/api/history"):
		ensureStateLoaded()
		limit := maxHistoryItems
		if lv := strings.TrimSpace(q.Get("limit")); lv != "" {
			if n, err := strconv.Atoi(lv); err == nil && n > 0 && n < maxHistoryItems {
				limit = n
			}
		}
		stateMu.RLock()
		total := len(appState.History)
		n := total
		if limit < n {
			n = limit
		}
		histCopy := make([]HistoryEntry, n)
		copy(histCopy, appState.History[:n])
		stateMu.RUnlock()
		return mgmtJSON(http.StatusOK, map[string]any{
			"ok":      true,
			"total":   total,
			"history": histCopy,
		})

	case strings.HasSuffix(path, "/api/run"):
		platform := strings.TrimSpace(q.Get("platform"))
		accountID := strings.TrimSpace(q.Get("account_id"))
		readOnly := q.Get("readonly") == "1" || q.Get("readonly") == "true"
		runAsync := q.Get("async") == "1" || q.Get("async") == "true"
		if body, _ := decodePayloadParam(req); len(body) > 0 {
			var opts struct {
				Platform  string `json:"platform"`
				AccountID string `json:"account_id"`
				ReadOnly  bool   `json:"readonly"`
				Async     bool   `json:"async"`
			}
			if json.Unmarshal(body, &opts) == nil {
				if opts.Platform != "" {
					platform = opts.Platform
				}
				if opts.AccountID != "" {
					accountID = opts.AccountID
				}
				if opts.ReadOnly {
					readOnly = true
				}
				if opts.Async {
					runAsync = true
				}
			}
		}
		if runAsync {
			if err := startCheckinJobAsync("manual", platform, accountID, readOnly); err != nil {
				return mgmtJSONErr(http.StatusConflict, "busy", err.Error())
			}
			return mgmtJSON(http.StatusOK, map[string]any{
				"ok":       true,
				"async":    true,
				"progress": getJobProgress(),
			})
		}
		results, err := runCheckinJob("manual", platform, accountID, readOnly)
		if err != nil {
			return mgmtJSONErr(http.StatusConflict, "busy", err.Error())
		}
		return mgmtJSON(http.StatusOK, map[string]any{
			"ok":      true,
			"results": results,
			"state":   buildStatePayload(false, false),
		})

	case strings.HasSuffix(path, "/api/settings/save"):
		body, err := decodePayloadParam(req)
		if err != nil || len(body) == 0 {
			return mgmtJSONErr(http.StatusBadRequest, "bad_payload", "缺少配置参数")
		}
		var next PluginSettings
		if err := json.Unmarshal(body, &next); err != nil {
			return mgmtJSONErr(http.StatusBadRequest, "bad_json", "配置 JSON 解析失败: "+err.Error())
		}
		if err := updateSettings(next); err != nil {
			return mgmtJSONErr(http.StatusInternalServerError, "save_failed", err.Error())
		}
		return mgmtJSON(http.StatusOK, map[string]any{
			"ok":    true,
			"state": buildStatePayload(false, false),
		})

	case strings.HasSuffix(path, "/api/doubao/bridge"):
		return handleDoubaoBridge(q)

	case strings.HasSuffix(path, "/api/notify/test"):
		s := getSettings()
		errs := sendNotification(s.Notify, effectiveProxyURL(s.Schedule), "OMC 每日签到中心 - 测试推送", "推送渠道配置正常，时间："+nowLocal().Format("2006-01-02 15:04:05"))
		if len(errs) > 0 {
			return mgmtJSONErr(http.StatusBadRequest, "notify_failed", strings.Join(errs, "; "))
		}
		return mgmtJSON(http.StatusOK, map[string]any{"ok": true, "message": "测试推送发送成功"})

	default:
		return mgmtJSONErr(http.StatusNotFound, "not_found", "unknown route: "+path)
	}
}

func handleDoubaoBridge(q url.Values) ([]byte, error) {
	s := getSettings()
	tok := strings.TrimSpace(q.Get("token"))
	if s.DoubaoWork.BridgeToken == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(s.DoubaoWork.BridgeToken)) != 1 {
		return mgmtJSONErr(http.StatusForbidden, "invalid_bridge_token", "浏览器扩展令牌无效，请从插件页面重新复制连接地址")
	}
	action := strings.ToLower(strings.TrimSpace(firstNonEmpty(q.Get("action"), "status")))
	if action == "status" {
		// Read-only status probe so extension only opens tab when today isn't checked in yet
		accs, _ := discoverAccounts()
		var dbAcc *DiscoveredAccount
		for _, a := range accs {
			if a.Platform == "doubaowork" && !a.Disabled {
				dbAcc = a
				break
			}
		}
		if dbAcc == nil {
			return mgmtJSON(http.StatusOK, map[string]any{
				"ok":               true,
				"need_checkin":     false,
				"checked_in_today": false,
				"reason":           "OMC 中暂无已登录的豆包工作账号",
			})
		}
		res := runDoubaoWorkAccount(dbAcc, s, true)
		setAccountResult(res)
		claimableRewards := 0
		for _, t := range res.Tasks {
			if (strings.HasPrefix(t.Code, "points_milestone_") && t.Status == "status=2") ||
				(t.Code == "select_work_fields" && t.Status == "status=1") {
				claimableRewards++
			}
		}
		return mgmtJSON(http.StatusOK, map[string]any{
			"ok":                true,
			"account":           res.Name,
			"checked_in_today":  res.CheckedIn,
			"need_checkin":      !res.CheckedIn,
			"claimable_rewards": claimableRewards,
			"daily_credit":      res.DailyCredit,
			"status":            res.Status,
			"status_text":       res.StatusText,
		})
	}
	if action == "report" {
		st := strings.TrimSpace(q.Get("status"))
		msg := strings.TrimSpace(q.Get("msg"))
		appendHistory(HistoryEntry{
			Time:     time.Now(),
			Trigger:  "browser-ext",
			Platform: "doubaowork",
			Account:  "浏览器扩展",
			Status:   firstNonEmpty(st, "info"),
			Message:  truncate(msg, 240),
		})
		// Trigger a safe read-only verification against Doubao v3/detail
		if st == "claimed" || st == "clicked" || st == "already" {
			go func() {
				time.Sleep(2 * time.Second)
				_, _ = runCheckinJob("browser-ext", "doubaowork", "", true)
			}()
		}
		return mgmtJSON(http.StatusOK, map[string]any{"ok": true})
	}
	return mgmtJSONErr(http.StatusBadRequest, "bad_action", "unknown action: "+action)
}

func main() {}
