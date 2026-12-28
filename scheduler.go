package main

import (
	"fmt"
	"math/rand"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	schedulerOnce sync.Once
	rescheduleCh  = make(chan struct{}, 1)
	runMu         sync.Mutex
	isRunning     atomic.Bool
)

func rescheduleSignal() {
	select {
	case rescheduleCh <- struct{}{}:
	default:
	}
}

func startScheduler() {
	schedulerOnce.Do(func() {
		ensureStateLoaded()
		go func() {
			// Safe read-only status refresh shortly after plugin boot
			if getSettings().Schedule.ReadOnlyOnStartup {
				time.Sleep(5 * time.Second)
				runCheckinJob("startup", "", "", true)
			}
			schedulerLoop()
		}()
	})
}

func nextScheduledTime(now time.Time, cfg ScheduleConfig) time.Time {
	loc := loadLocation(cfg.Timezone)
	localNow := now.In(loc)
	var earliest time.Time
	for i, h := range cfg.Hours {
		if h < 0 || h > 23 {
			continue
		}
		m := 0
		if i < len(cfg.Minutes) {
			m = cfg.Minutes[i]
		}
		if m < 0 || m > 59 {
			m = 0
		}
		t := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), h, m, 0, 0, loc)
		if !t.After(localNow) {
			t = t.Add(24 * time.Hour)
		}
		if earliest.IsZero() || t.Before(earliest) {
			earliest = t
		}
	}
	if earliest.IsZero() {
		earliest = time.Date(localNow.Year(), localNow.Month(), localNow.Day()+1, 9, 5, 0, 0, loc)
	}
	if cfg.JitterMinutes > 0 {
		earliest = earliest.Add(time.Duration(rand.Intn(cfg.JitterMinutes*60+1)) * time.Second)
	}
	return earliest
}

func schedulerLoop() {
	for {
		cfg := getSettings().Schedule
		next := nextScheduledTime(time.Now(), cfg)
		stateMu.Lock()
		appState.NextRunAt = next
		_ = saveStateLocked()
		stateMu.Unlock()

		wait := time.Until(next)
		if wait < 5*time.Second {
			wait = 5 * time.Second
		}
		timer := time.NewTimer(wait)
		select {
		case <-rescheduleCh:
			timer.Stop()
			continue
		case <-timer.C:
			if getSettings().Schedule.Enabled {
				runCheckinJob("schedule", "", "", false)
			}
		}
	}
}

func platformEnabled(settings PluginSettings, platform string) bool {
	switch platform {
	case "workbuddy":
		return settings.WorkBuddy.Enabled
	case "trae":
		return settings.Trae.Enabled
	case "qoder":
		return settings.Qoder.Enabled
	case "doubaowork":
		return settings.DoubaoWork.Enabled
	case "qwenwork":
		return settings.QwenWork.Enabled
	default:
		return false
	}
}

func runCheckinJob(trigger, onlyPlatform, onlyAccountID string, readOnly bool) ([]AccountResult, error) {
	if !runMu.TryLock() {
		return nil, fmt.Errorf("已有签到任务正在执行中，请稍后再试")
	}
	isRunning.Store(true)
	defer func() {
		isRunning.Store(false)
		runMu.Unlock()
	}()

	settings := getSettings()
	accounts, err := discoverAccounts()
	if err != nil {
		return nil, err
	}

	var targets []*DiscoveredAccount
	for _, acc := range accounts {
		if onlyPlatform != "" && acc.Platform != onlyPlatform {
			continue
		}
		if onlyAccountID != "" && acc.AccountID != onlyAccountID {
			continue
		}
		if onlyPlatform == "" && onlyAccountID == "" && !readOnly && !platformEnabled(settings, acc.Platform) {
			continue
		}
		targets = append(targets, acc)
	}

	results := make([]AccountResult, len(targets))
	conc := settings.Schedule.Concurrency
	if conc < 1 {
		conc = 1
	}
	sem := make(chan struct{}, conc)
	var wg sync.WaitGroup
	var traeBreaker atomic.Bool
	var traeClaimMu sync.Mutex

	for i, acc := range targets {
		i, acc := i, acc
		// Serialize Trae accounts slightly to respect rate limits / circuit breaker
		if acc.Platform == "trae" {
			wg.Add(1)
			go func() {
				defer wg.Done()
				traeClaimMu.Lock()
				defer traeClaimMu.Unlock()
				if traeBreaker.Load() && settings.Trae.CircuitBreaker && !readOnly {
					r := AccountResult{
						Platform:   "trae",
						Region:     acc.Region,
						AccountID:  acc.AccountID,
						FileName:   acc.FileName,
						Name:       acc.Name,
						UID:        acc.UID,
						CredFormat: acc.CredFormat,
						Status:     "cooldown",
						StatusText: "熔断跳过(前号9074)",
						ReadOnly:   readOnly,
					}
					results[i] = r
					setAccountResult(r)
					return
				}
				r, hitRate := runTraeAccount(acc, settings, readOnly)
				if hitRate {
					traeBreaker.Store(true)
				}
				results[i] = r
				setAccountResult(r)
				if r.Status == "claimed" {
					time.Sleep(time.Duration(10+rand.Intn(8)) * time.Second)
				}
			}()
			continue
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			var r AccountResult
			switch acc.Platform {
			case "workbuddy":
				r = runWorkBuddyAccount(acc, settings, readOnly)
			case "qoder":
				r = runQoderAccount(acc, settings, readOnly)
			case "doubaowork":
				r = runDoubaoWorkAccount(acc, settings, readOnly)
			case "qwenwork":
				r = runQwenWorkAccount(acc, settings)
			default:
				return
			}
			results[i] = r
			setAccountResult(r)
		}()
	}
	wg.Wait()

	stateMu.Lock()
	appState.LastRunAt = time.Now()
	if readOnly {
		appState.LastRunMode = trigger + " (只读)"
	} else {
		appState.LastRunMode = trigger
	}
	_ = saveStateLocked()
	stateMu.Unlock()

	for _, r := range results {
		if r.AccountID == "" {
			continue
		}
		if trigger != "startup" || r.Status == "failed" || r.Status == "restricted" {
			msg := r.StatusText
			if r.Error != "" {
				msg += " | " + truncate(r.Error, 80)
			}
			appendHistory(HistoryEntry{
				Time:     time.Now(),
				Trigger:  trigger,
				Platform: r.Platform,
				Account:  r.Name,
				Status:   r.Status,
				Gained:   r.GainedCredits,
				Message:  msg,
			})
		}
	}

	if !readOnly && settings.Notify.Enabled && len(results) > 0 {
		title, body, hasChange, hasFail := buildRunReport(trigger, results)
		shouldSend := false
		switch settings.Notify.Mode {
		case "always":
			shouldSend = true
		case "fail_only":
			shouldSend = hasFail
		default:
			shouldSend = hasChange || hasFail
		}
		if shouldSend {
			errs := sendNotification(settings.Notify, effectiveProxyURL(settings.Schedule), title, body)
			if len(errs) > 0 {
				fmt.Fprintf(os.Stderr, "[omc-daily-checkin] notify errors: %s\n", strings.Join(errs, "; "))
			}
		}
	}
	return results, nil
}
