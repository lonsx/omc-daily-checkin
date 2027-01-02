package main

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultStatePath = "/CLIProxyAPI/plugins/.omc-daily-checkin/state.json"
	defaultAuthDir   = "/root/.cli-proxy-api"
	maxHistoryItems  = 200
)

func randRead(b []byte) {
	_, _ = rand.Read(b)
}

type ScheduleConfig struct {
	Enabled           bool   `json:"enabled"`
	Hours             []int  `json:"hours"`
	Minutes           []int  `json:"minutes"`
	Timezone          string `json:"timezone"`
	JitterMinutes     int    `json:"jitter_minutes"`
	Concurrency       int    `json:"concurrency"`
	ProxyMode         string `json:"proxy_mode"` // "inherit" | "direct" | "custom"
	ProxyURL          string `json:"proxy_url"`
	AllowTokenRefresh bool   `json:"allow_token_refresh"`
	ReadOnlyOnStartup bool   `json:"readonly_on_startup"`
	ExpiryWarnDays    int    `json:"expiry_warn_days"`
}

type WorkBuddyConfig struct {
	Enabled           bool `json:"enabled"`
	CNCheckin         bool `json:"cn_checkin"`
	CNActivityReport  bool `json:"cn_activity_report"`
	CNGrowthTasks     bool `json:"cn_growth_tasks"`
	CNTravel          bool `json:"cn_travel"`
	CNBlindbox        bool `json:"cn_blindbox"`
	CNLottery         bool `json:"cn_lottery"`
	CNRedeem          bool `json:"cn_redeem"`
	CNGiftsComp       bool `json:"cn_gifts_comp"`
	CNMakeupCards     bool `json:"cn_makeup_cards"`
	IntlCheckin       bool `json:"intl_checkin"`
	IntlActivity      bool `json:"intl_activity"`
	IntlReadOnlyTasks bool `json:"intl_readonly_tasks"`
	IntlCreditDelta   bool `json:"intl_credit_delta"`
}

type TraeConfig struct {
	Enabled        bool   `json:"enabled"`
	CheckinEnabled bool   `json:"checkin_enabled"`
	CooldownMin    int    `json:"cooldown_min"`
	PeakCooldown   int    `json:"peak_cooldown_min"`
	PeakHours      []int  `json:"peak_hours"`
	CircuitBreaker bool   `json:"circuit_breaker"`
	ReadbackVerify bool   `json:"readback_verify"`
	MonitorCredits bool   `json:"monitor_credits"`
	ClientVersion  string `json:"client_version"`
}

type QoderConfig struct {
	Enabled           bool   `json:"enabled"`
	DailyClaim        bool   `json:"daily_claim"`
	ProUpgrade        bool   `json:"pro_upgrade"`
	CampaignTasks     bool   `json:"campaign_tasks"`
	LegacyCheckin     bool   `json:"legacy_checkin"`
	MonitorQuota      bool   `json:"monitor_quota"`
	CNMinimalFallback bool   `json:"cn_minimal_fallback"`
	UseUMIDIfPresent  bool   `json:"use_umid_if_present"`
	UMIDDir           string `json:"umid_dir"`
}

type DoubaoWorkConfig struct {
	Enabled            bool   `json:"enabled"`
	HTTPCheckinEnabled bool   `json:"http_checkin_enabled"` // Safe default FALSE (710010702 pitfall)
	SendAgwParam       bool   `json:"send_agw_param"`
	TasksEnabled       bool   `json:"tasks_enabled"`
	SelectWorkFields   bool   `json:"select_work_fields"`
	CampaignGroup      string `json:"campaign_group"`
	ClientVersion      string `json:"client_version"`
	UserAgent          string `json:"user_agent"`
	BrowserWebhookURL  string `json:"browser_webhook_url"`
	BridgeToken        string `json:"bridge_token"`
	PendingRetryMax    int    `json:"pending_retry_max"`
}

type QwenWorkConfig struct {
	Enabled      bool `json:"enabled"`
	MonitorQuota bool `json:"monitor_quota"`
}

type NotifyConfig struct {
	Enabled          bool   `json:"enabled"`
	Mode             string `json:"mode"` // "always" | "change_or_fail" | "fail_only"
	PushPlusToken    string `json:"pushplus_token"`
	BarkURL          string `json:"bark_url"`
	WxPusherAppToken string `json:"wxpusher_app_token"`
	WxPusherUID      string `json:"wxpusher_uid"`
	ServerChanKey    string `json:"serverchan_key"`
	WeComWebhook     string `json:"wecom_webhook"`
	QywxAM           string `json:"qywx_am"`
	DingTalkWebhook  string `json:"dingtalk_webhook"`
	FeishuWebhook    string `json:"feishu_webhook"`
	FeishuSecret     string `json:"feishu_secret"`
	TelegramBotToken string `json:"telegram_bot_token"`
	TelegramChatID   string `json:"telegram_chat_id"`
}

type PluginSettings struct {
	Schedule   ScheduleConfig   `json:"schedule"`
	WorkBuddy  WorkBuddyConfig  `json:"workbuddy"`
	Trae       TraeConfig       `json:"trae"`
	Qoder      QoderConfig      `json:"qoder"`
	DoubaoWork DoubaoWorkConfig `json:"doubaowork"`
	QwenWork   QwenWorkConfig   `json:"qwenwork"`
	Notify     NotifyConfig     `json:"notify"`
	AuthDir    string           `json:"auth_dir"`
}

func defaultSettings() PluginSettings {
	return PluginSettings{
		AuthDir: defaultAuthDir,
		Schedule: ScheduleConfig{
			Enabled:           true,
			Hours:             []int{9, 16, 21, 23},
			Minutes:           []int{5, 5, 5, 30},
			Timezone:          "Asia/Shanghai",
			JitterMinutes:     3,
			Concurrency:       3,
			ProxyMode:         "inherit",
			ProxyURL:          "",
			AllowTokenRefresh: false,
			ReadOnlyOnStartup: true,
			ExpiryWarnDays:    7,
		},
		WorkBuddy: WorkBuddyConfig{
			Enabled:           true,
			CNCheckin:         true,
			CNActivityReport:  true,
			CNGrowthTasks:     true,
			CNTravel:          true,
			CNBlindbox:        true,
			CNLottery:         true,
			CNRedeem:          true,
			CNGiftsComp:       true,
			CNMakeupCards:     false,
			IntlCheckin:       true,
			IntlActivity:      true,
			IntlReadOnlyTasks: true,
			IntlCreditDelta:   true,
		},
		Trae: TraeConfig{
			Enabled:        true,
			CheckinEnabled: true,
			CooldownMin:    55,
			PeakCooldown:   12,
			PeakHours:      []int{0, 1, 8, 9},
			CircuitBreaker: false,
			ReadbackVerify: true,
			MonitorCredits: true,
			ClientVersion:  "1.0.0",
		},
		Qoder: QoderConfig{
			Enabled:           true,
			DailyClaim:        true,
			ProUpgrade:        false,
			CampaignTasks:     true,
			LegacyCheckin:     true,
			MonitorQuota:      true,
			CNMinimalFallback: true,
			UseUMIDIfPresent:  true,
			UMIDDir:           "/CLIProxyAPI/plugins/.omc-daily-checkin/umid",
		},
		DoubaoWork: DoubaoWorkConfig{
			Enabled:            true,
			HTTPCheckinEnabled: false,
			SendAgwParam:       false,
			TasksEnabled:       false,
			SelectWorkFields:   false,
			CampaignGroup:      "pc_incentive_task_mvp_v3",
			ClientVersion:      "2.33.5",
			UserAgent:          "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36 SamanthaDoubao/2.33.5",
			BrowserWebhookURL:  "",
			PendingRetryMax:    4,
		},
		QwenWork: QwenWorkConfig{
			Enabled:      true,
			MonitorQuota: true,
		},
		Notify: NotifyConfig{
			Enabled: false,
			Mode:    "change_or_fail",
		},
	}
}

type AccountResult struct {
	Platform      string           `json:"platform"`
	Region        string           `json:"region"`
	AccountID     string           `json:"account_id"`
	FileName      string           `json:"file_name"`
	Name          string           `json:"name"`
	UID           string           `json:"uid"`
	CredFormat    string           `json:"cred_format"`
	Disabled      bool             `json:"disabled"`
	Status        string           `json:"status"` // claimed | already | pending | skipped | cooldown | restricted | readonly | failed | not_logged_in
	StatusText    string           `json:"status_text"`
	CheckedIn     bool             `json:"checked_in"`
	CanCheckIn    bool             `json:"can_check_in"`
	GainedCredits float64          `json:"gained_credits,omitempty"`
	GainedDay     string           `json:"gained_day,omitempty"`
	DailyCredit   float64          `json:"daily_credit,omitempty"`
	StreakDays    int64            `json:"streak_days,omitempty"`
	TotalDays     int64            `json:"total_days,omitempty"`
	TotalCredits  float64          `json:"total_credits,omitempty"`
	BalanceText   string           `json:"balance_text,omitempty"`
	ExpiryWarn    string           `json:"expiry_warn,omitempty"`
	CooldownUntil int64            `json:"cooldown_until,omitempty"`
	Details       []string         `json:"details,omitempty"`
	Extra         map[string]any   `json:"extra,omitempty"`
	Error         string           `json:"error,omitempty"`
	ReadOnly      bool             `json:"read_only"`
	UpdatedAt     time.Time        `json:"updated_at"`
	Tasks         []TaskStatusItem `json:"tasks,omitempty"`
}

type TaskStatusItem struct {
	Code     string `json:"code"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Progress string `json:"progress,omitempty"`
	Reward   string `json:"reward,omitempty"`
	Note     string `json:"note,omitempty"`
}

type HistoryEntry struct {
	Time     time.Time `json:"time"`
	Trigger  string    `json:"trigger"`
	Platform string    `json:"platform"`
	Account  string    `json:"account"`
	Status   string    `json:"status"`
	Gained   float64   `json:"gained,omitempty"`
	Message  string    `json:"message"`
}

type DoubaoPending struct {
	Day       string `json:"day"`
	Group     string `json:"group"`
	Rounds    int    `json:"rounds"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
	LastCode  string `json:"last_code,omitempty"`
	LastMsg   string `json:"last_msg,omitempty"`
}

type PersistedState struct {
	Settings      PluginSettings           `json:"settings"`
	Results       map[string]AccountResult `json:"results"`
	History       []HistoryEntry           `json:"history"`
	TraeCooldowns map[string]int64         `json:"trae_cooldowns"`
	BenefitGuards map[string]string        `json:"benefit_guards"`
	DoubaoPending map[string]DoubaoPending `json:"doubao_pending"`
	LastRunAt     time.Time                `json:"last_run_at,omitempty"`
	LastRunMode   string                   `json:"last_run_mode,omitempty"`
	NextRunAt     time.Time                `json:"next_run_at,omitempty"`
}

var (
	stateMu      sync.RWMutex
	appState     PersistedState
	stateLoaded  bool
	statePathVar = defaultStatePath
)

func loadLocation(tz string) *time.Location {
	if strings.TrimSpace(tz) == "" {
		tz = "Asia/Shanghai"
	}
	if loc, err := time.LoadLocation(tz); err == nil {
		return loc
	}
	return time.FixedZone("CST", 8*3600)
}

func nowLocal() time.Time {
	stateMu.RLock()
	tz := appState.Settings.Schedule.Timezone
	stateMu.RUnlock()
	return time.Now().In(loadLocation(tz))
}

func todayKey() string {
	return nowLocal().Format("2006-01-02")
}

func ensureStateLoaded() {
	stateMu.Lock()
	defer stateMu.Unlock()
	if stateLoaded {
		return
	}
	appState = PersistedState{
		Settings:      defaultSettings(),
		Results:       map[string]AccountResult{},
		History:       []HistoryEntry{},
		TraeCooldowns: map[string]int64{},
		BenefitGuards: map[string]string{},
		DoubaoPending: map[string]DoubaoPending{},
	}
	if raw, err := os.ReadFile(statePathVar); err == nil && len(raw) > 0 {
		var loaded PersistedState
		if json.Unmarshal(raw, &loaded) == nil {
			if loaded.Results != nil {
				appState.Results = loaded.Results
			}
			if loaded.History != nil {
				appState.History = loaded.History
			}
			if loaded.TraeCooldowns != nil {
				appState.TraeCooldowns = loaded.TraeCooldowns
			}
			if loaded.BenefitGuards != nil {
				appState.BenefitGuards = loaded.BenefitGuards
			}
			if loaded.DoubaoPending != nil {
				appState.DoubaoPending = loaded.DoubaoPending
			}
			appState.LastRunAt = loaded.LastRunAt
			appState.LastRunMode = loaded.LastRunMode
			appState.NextRunAt = loaded.NextRunAt
			defBytes, _ := json.Marshal(defaultSettings())
			var merged map[string]any
			_ = json.Unmarshal(defBytes, &merged)
			rawMap, _ := json.Marshal(loaded.Settings)
			var loadedMap map[string]any
			_ = json.Unmarshal(rawMap, &loadedMap)
			mergeMaps(merged, loadedMap)
			if mb, err := json.Marshal(merged); err == nil {
				_ = json.Unmarshal(mb, &appState.Settings)
			}
		}
	}
	normalizeSettings(&appState.Settings)
	stateLoaded = true
}

func normalizeSettings(next *PluginSettings) {
	if next.Schedule.Concurrency < 1 {
		next.Schedule.Concurrency = 1
	}
	if next.Schedule.Concurrency > 8 {
		next.Schedule.Concurrency = 8
	}
	if len(next.Schedule.Hours) == 0 {
		next.Schedule.Hours = []int{9, 16, 21, 23}
	}
	if next.Schedule.Timezone == "" {
		next.Schedule.Timezone = "Asia/Shanghai"
	}
	if next.Schedule.ExpiryWarnDays <= 0 {
		next.Schedule.ExpiryWarnDays = 7
	}
	if next.Trae.CooldownMin <= 0 {
		next.Trae.CooldownMin = 55
	}
	if next.Trae.PeakCooldown <= 0 {
		next.Trae.PeakCooldown = 12
	}
	if next.Trae.ClientVersion == "" {
		next.Trae.ClientVersion = "1.0.0"
	}
	if next.DoubaoWork.CampaignGroup == "" {
		next.DoubaoWork.CampaignGroup = "pc_incentive_task_mvp_v3"
	}
	if next.DoubaoWork.ClientVersion == "" {
		next.DoubaoWork.ClientVersion = "2.33.5"
	}
	if next.DoubaoWork.UserAgent == "" {
		next.DoubaoWork.UserAgent = defaultSettings().DoubaoWork.UserAgent
	}
	if next.DoubaoWork.PendingRetryMax <= 0 {
		next.DoubaoWork.PendingRetryMax = 4
	}
	if strings.TrimSpace(next.DoubaoWork.BridgeToken) == "" {
		var b [12]byte
		randRead(b[:])
		const hexChars = "0123456789abcdef"
		out := make([]byte, 24)
		for i, c := range b {
			out[i*2] = hexChars[c>>4]
			out[i*2+1] = hexChars[c&0x0f]
		}
		next.DoubaoWork.BridgeToken = string(out)
	}
	if strings.TrimSpace(next.AuthDir) == "" {
		next.AuthDir = defaultAuthDir
	}
	if next.Notify.Mode == "" {
		next.Notify.Mode = "change_or_fail"
	}
	if next.Schedule.ProxyMode == "" {
		next.Schedule.ProxyMode = "inherit"
	}
}

func mergeMaps(dst, src map[string]any) {
	for k, v := range src {
		if sm, ok := v.(map[string]any); ok {
			if dm, ok2 := dst[k].(map[string]any); ok2 {
				mergeMaps(dm, sm)
				continue
			}
		}
		dst[k] = v
	}
}

func saveStateLocked() error {
	dir := filepath.Dir(statePathVar)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(appState, "", "  ")
	if err != nil {
		return err
	}
	tmp := statePathVar + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, statePathVar)
}

func getSettings() PluginSettings {
	ensureStateLoaded()
	stateMu.RLock()
	defer stateMu.RUnlock()
	return appState.Settings
}

func updateSettings(next PluginSettings) error {
	ensureStateLoaded()
	stateMu.Lock()
	existing := appState.Settings
	next.Notify.PushPlusToken = preserveMaskedSecret(next.Notify.PushPlusToken, existing.Notify.PushPlusToken)
	next.Notify.WxPusherAppToken = preserveMaskedSecret(next.Notify.WxPusherAppToken, existing.Notify.WxPusherAppToken)
	next.Notify.ServerChanKey = preserveMaskedSecret(next.Notify.ServerChanKey, existing.Notify.ServerChanKey)
	next.Notify.TelegramBotToken = preserveMaskedSecret(next.Notify.TelegramBotToken, existing.Notify.TelegramBotToken)
	next.Notify.FeishuSecret = preserveMaskedSecret(next.Notify.FeishuSecret, existing.Notify.FeishuSecret)
	next.Notify.QywxAM = preserveMaskedSecret(next.Notify.QywxAM, existing.Notify.QywxAM)
	if strings.TrimSpace(next.DoubaoWork.BridgeToken) == "" {
		next.DoubaoWork.BridgeToken = existing.DoubaoWork.BridgeToken
	}
	normalizeSettings(&next)
	appState.Settings = next
	err := saveStateLocked()
	stateMu.Unlock()
	rescheduleSignal()
	return err
}

func todayKeyLocked() string {
	loc := loadLocation(appState.Settings.Schedule.Timezone)
	return time.Now().In(loc).Format("2006-01-02")
}

func mergeTodayRewardLocked(res *AccountResult) {
	loc := loadLocation(appState.Settings.Schedule.Timezone)
	today := time.Now().In(loc).Format("2006-01-02")
	if res.GainedCredits > 0 {
		res.GainedDay = today
		return
	}
	if prev, ok := appState.Results[res.AccountID]; ok {
		if prev.GainedDay == today && prev.GainedCredits > 0 {
			res.GainedCredits = prev.GainedCredits
			res.GainedDay = prev.GainedDay
		} else if res.Status == "already" && prev.GainedCredits > 0 && prev.UpdatedAt.In(loc).Format("2006-01-02") == today {
			res.GainedCredits = prev.GainedCredits
			res.GainedDay = today
		}
	}
}

func setAccountResultNoSave(res AccountResult) {
	ensureStateLoaded()
	stateMu.Lock()
	res.UpdatedAt = time.Now()
	mergeTodayRewardLocked(&res)
	appState.Results[res.AccountID] = res
	stateMu.Unlock()
}

func setAccountResult(res AccountResult) {
	ensureStateLoaded()
	stateMu.Lock()
	res.UpdatedAt = time.Now()
	mergeTodayRewardLocked(&res)
	appState.Results[res.AccountID] = res
	_ = saveStateLocked()
	stateMu.Unlock()
}

func appendHistory(entry HistoryEntry) {
	appendHistoryBatch([]HistoryEntry{entry})
}

func appendHistoryBatch(entries []HistoryEntry) {
	if len(entries) == 0 {
		return
	}
	ensureStateLoaded()
	stateMu.Lock()
	now := time.Now()
	// Prepend in reverse so entries[0] ends up at the head or keep chronological order (newest first).
	for i := range entries {
		if entries[i].Time.IsZero() {
			entries[i].Time = now
		}
	}
	combined := make([]HistoryEntry, 0, len(entries)+len(appState.History))
	combined = append(combined, entries...)
	combined = append(combined, appState.History...)
	if len(combined) > maxHistoryItems {
		combined = combined[:maxHistoryItems]
	}
	appState.History = combined
	_ = saveStateLocked()
	stateMu.Unlock()
}

func setTraeCooldown(key string, until int64) {
	ensureStateLoaded()
	stateMu.Lock()
	if until <= 0 {
		delete(appState.TraeCooldowns, key)
	} else {
		appState.TraeCooldowns[key] = until
	}
	_ = saveStateLocked()
	stateMu.Unlock()
}

func getTraeCooldown(key string) int64 {
	ensureStateLoaded()
	stateMu.RLock()
	defer stateMu.RUnlock()
	return appState.TraeCooldowns[key]
}

func getBenefitGuard(key string) string {
	ensureStateLoaded()
	stateMu.RLock()
	defer stateMu.RUnlock()
	return appState.BenefitGuards[key]
}

func setBenefitGuard(key, val string) {
	ensureStateLoaded()
	stateMu.Lock()
	appState.BenefitGuards[key] = val
	_ = saveStateLocked()
	stateMu.Unlock()
}

func getDoubaoPending(key string) (DoubaoPending, bool) {
	ensureStateLoaded()
	stateMu.RLock()
	defer stateMu.RUnlock()
	p, ok := appState.DoubaoPending[key]
	return p, ok
}

func setDoubaoPending(key string, p *DoubaoPending) {
	ensureStateLoaded()
	stateMu.Lock()
	if p == nil {
		delete(appState.DoubaoPending, key)
	} else {
		appState.DoubaoPending[key] = *p
	}
	_ = saveStateLocked()
	stateMu.Unlock()
}

func applyYamlConfigOverrides(cfg map[string]any) {
	if len(cfg) == 0 {
		return
	}
	if v := asString(cfg["state_path"]); v != "" {
		stateMu.Lock()
		statePathVar = v
		stateLoaded = false
		stateMu.Unlock()
	}
	ensureStateLoaded()
	stateMu.Lock()
	defer stateMu.Unlock()
	if v := asString(cfg["auth_dir"]); v != "" {
		appState.Settings.AuthDir = v
	}
	if v := asString(cfg["proxy_url"]); v != "" && appState.Settings.Schedule.ProxyURL == "" {
		appState.Settings.Schedule.ProxyURL = v
	}
}

func maskedSettings(s PluginSettings) PluginSettings {
	mask := func(v string) string {
		if v == "" {
			return ""
		}
		if len(v) <= 6 {
			return "******"
		}
		return v[:3] + "…" + v[len(v)-3:]
	}
	s.Notify.PushPlusToken = mask(s.Notify.PushPlusToken)
	s.Notify.WxPusherAppToken = mask(s.Notify.WxPusherAppToken)
	s.Notify.ServerChanKey = mask(s.Notify.ServerChanKey)
	s.Notify.TelegramBotToken = mask(s.Notify.TelegramBotToken)
	s.Notify.FeishuSecret = mask(s.Notify.FeishuSecret)
	s.Notify.QywxAM = mask(s.Notify.QywxAM)
	return s
}

var (
	proxyCacheMu  sync.RWMutex
	proxyCacheVal string
	proxyCacheAt  time.Time
)

const proxyCacheTTL = 30 * time.Second

func readCPAProxyURL() string {
	proxyCacheMu.RLock()
	if !proxyCacheAt.IsZero() && time.Since(proxyCacheAt) < proxyCacheTTL {
		val := proxyCacheVal
		proxyCacheMu.RUnlock()
		return val
	}
	proxyCacheMu.RUnlock()

	val := readCPAProxyURLUncached()
	proxyCacheMu.Lock()
	proxyCacheVal = val
	proxyCacheAt = time.Now()
	proxyCacheMu.Unlock()
	return val
}

func readCPAProxyURLUncached() string {
	for _, p := range []string{"/CLIProxyAPI/config.yaml", "config.yaml"} {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		inReq := false
		for _, rawLine := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(rawLine)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			if !strings.HasPrefix(rawLine, " ") && !strings.HasPrefix(rawLine, "\t") {
				inReq = strings.HasPrefix(trimmed, "requests:")
				continue
			}
			if inReq && strings.HasPrefix(trimmed, "proxy-url:") {
				val := strings.TrimSpace(strings.TrimPrefix(trimmed, "proxy-url:"))
				val = strings.Trim(val, `"'`)
				if val != "" {
					return val
				}
			}
		}
	}
	return ""
}

func effectiveProxyURL(sch ScheduleConfig) string {
	return effectiveProxyURLWithInherited(sch, "")
}

func effectiveProxyURLWithInherited(sch ScheduleConfig, inherited string) string {
	switch strings.ToLower(strings.TrimSpace(sch.ProxyMode)) {
	case "direct":
		return ""
	case "custom":
		return strings.TrimSpace(sch.ProxyURL)
	default: // "inherit"
		if strings.TrimSpace(sch.ProxyURL) != "" {
			return strings.TrimSpace(sch.ProxyURL)
		}
		if inherited != "" {
			return inherited
		}
		return readCPAProxyURL()
	}
}

func preserveMaskedSecret(incoming, existing string) string {
	if incoming == "" {
		return ""
	}
	if incoming == "******" || strings.Contains(incoming, "…") {
		return existing
	}
	return incoming
}
