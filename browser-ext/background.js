const ALARM_NAME = 'omc_doubao_checkin_poll';
const TARGET_URL = 'https://www.doubao.com/pc/agent-explore';
const ALREADY_WORDS = ['今日已签到', '今日已领', '今天已签', '已签到', '明日再来', '明天再来', '已领取'];
const CLICK_WORDS = ['立即签到', '立即领取', '签到领额度', '去签到', '签到', '领取'];
const NOT_LOGIN_WORDS = ['立即登录', '手机号登录', '扫码登录', '登录后'];

let isRunning = false;

function todayStr() {
  const now = new Date();
  const y = now.getFullYear();
  const m = String(now.getMonth() + 1).padStart(2, '0');
  const d = String(now.getDate()).padStart(2, '0');
  return `${y}-${m}-${d}`;
}

function buildBridgeUrl(base, params) {
  const u = new URL(base);
  for (const [k, v] of Object.entries(params)) {
    u.searchParams.set(k, String(v ?? ''));
  }
  return u.toString();
}

async function getConfig() {
  const data = await chrome.storage.local.get([
    'bridgeUrl',
    'autoEnabled',
    'lastRunAt',
    'lastStatus',
    'lastMsg',
    'lastDoneDay',
  ]);
  return {
    bridgeUrl: (data.bridgeUrl || '').trim(),
    autoEnabled: data.autoEnabled !== false,
    lastRunAt: data.lastRunAt || '',
    lastStatus: data.lastStatus || '',
    lastMsg: data.lastMsg || '',
    lastDoneDay: data.lastDoneDay || '',
  };
}

async function saveStatus(status, msg, doneDay = null) {
  const patch = {
    lastRunAt: new Date().toISOString(),
    lastStatus: status,
    lastMsg: msg,
  };
  if (doneDay !== null) patch.lastDoneDay = doneDay;
  await chrome.storage.local.set(patch);
}

async function reportToPlugin(bridgeUrl, status, msg) {
  if (!bridgeUrl) return;
  try {
    const url = buildBridgeUrl(bridgeUrl, { action: 'report', status, msg });
    await fetch(url, { method: 'GET', cache: 'no-store' });
  } catch (e) {
    // Keep silent; local popup still shows the result
  }
}

async function waitTabComplete(tabId, timeoutMs = 25000) {
  return new Promise((resolve) => {
    let settled = false;
    const done = () => {
      if (settled) return;
      settled = true;
      chrome.tabs.onUpdated.removeListener(onUpdate);
      clearTimeout(timer);
      resolve();
    };
    const onUpdate = (id, info) => {
      if (id === tabId && info.status === 'complete') done();
    };
    const timer = setTimeout(done, timeoutMs);
    chrome.tabs.onUpdated.addListener(onUpdate);
  });
}

function pageCheckinScript(alreadyWords, clickWords, notLoginWords) {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const isVisible = (el) => {
    if (!el) return false;
    const rect = el.getBoundingClientRect();
    const st = window.getComputedStyle(el);
    return rect.width > 0 && rect.height > 0 && st.visibility !== 'hidden' && st.display !== 'none';
  };
  const bodyHas = (words) => {
    const txt = (document.body && document.body.innerText) || '';
    return words.find((w) => txt.includes(w)) || '';
  };
  const findButton = (words) => {
    const pickBest = (candidates, word, exact) => {
      const matched = [];
      for (const el of candidates) {
        if (!isVisible(el)) continue;
        if (el.disabled || el.getAttribute('aria-disabled') === 'true') continue;
        const t = (el.innerText || '').trim();
        if (!t || t.length > 24) continue;
        const hit = exact ? t === word : (word.length >= 2 && t.includes(word));
        if (!hit) continue;
        // Skip outer wrapper elements that contain a matching descendant
        const hasChildMatch = Array.from(el.querySelectorAll('*')).some((ch) => {
          if (!isVisible(ch)) return false;
          const ct = (ch.innerText || '').trim();
          return ct && ct !== t && (exact ? ct === word : ct.includes(word));
        });
        if (hasChildMatch) continue;
        matched.push({ el, text: t, lines: (t.match(/\n/g) || []).length, len: t.length });
      }
      if (!matched.length) return null;
      matched.sort((a, b) => a.lines - b.lines || a.len - b.len);
      return matched[0];
    };

    const interactive = Array.from(document.querySelectorAll('button, [role="button"], a'));
    const allEls = Array.from(document.querySelectorAll('button, [role="button"], a, div, span'));
    for (const w of words) {
      const hit = pickBest(interactive, w, true) || pickBest(allEls, w, true);
      if (hit) return hit;
    }
    for (const w of words) {
      const hit = pickBest(interactive, w, false) || pickBest(allEls, w, false);
      if (hit) return hit;
    }
    return null;
  };

  const dispatchRealClick = (el) => {
    el.scrollIntoView({ behavior: 'instant', block: 'center' });
    const rect = el.getBoundingClientRect();
    const x = rect.left + rect.width / 2;
    const y = rect.top + rect.height / 2;
    for (const type of ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click']) {
      el.dispatchEvent(new MouseEvent(type, {
        bubbles: true, cancelable: true, view: window, clientX: x, clientY: y, button: 0,
      }));
    }
  };

  return (async () => {
    const deadline = Date.now() + 20000;
    while (Date.now() < deadline) {
      const hasUA = navigator.userAgent.includes('SamanthaDoubao');
      if (bodyHas(['仅支持在豆包电脑版参与', '仅支持豆包电脑版'])) {
        return {
          status: 'restricted',
          msg: `页面仍提示仅支持电脑版（jsUA含Samantha=${hasUA}；请确认扩展已更新到 v1.2.0）`,
        };
      }
      const already = bodyHas(alreadyWords);
      if (already) {
        return { status: 'already', msg: `页面显示已签到 (${already})` };
      }
      const btn = findButton(clickWords);
      if (btn) {
        const tag = btn.el.tagName.toLowerCase();
        dispatchRealClick(btn.el);
        await sleep(5000);
        const afterAlready = bodyHas(alreadyWords);
        if (afterAlready) {
          return { status: 'claimed', msg: `已点击 <${tag}>「${btn.text}」，页面确认已签到 (${afterAlready})` };
        }
        const failTip = bodyHas(['暂不符合领取条件', '系统错误', '请稍后再试', '活动已结束', '请先登录', '立即登录']);
        if (failTip) {
          return { status: 'restricted', msg: `已点击 <${tag}>「${btn.text}」，但页面提示：${failTip}` };
        }
        const netLog = window.__omcDoubaoLastCheckin ? ` | 接口=${window.__omcDoubaoLastCheckin}` : '';
        return { status: 'clicked', msg: `已点击 <${tag}>「${btn.text}」${netLog}，等待 NAS 只读回查确认` };
      }
      const nl = bodyHas(notLoginWords);
      if (nl && Date.now() + 10000 > deadline) {
        return { status: 'not_logged_in', msg: `检测到未登录状态 (${nl})，请先在浏览器打开豆包并登录` };
      }
      await sleep(1000);
    }
    const finalNl = bodyHas(notLoginWords);
    if (finalNl) {
      return { status: 'not_logged_in', msg: `浏览器未登录豆包 (${finalNl})` };
    }
    return { status: 'unknown', msg: '未找到签到按钮（可能活动未开放或页面改版）' };
  })();
}

async function runCheckinFlow(manual = false) {
  if (isRunning) return { ok: false, status: 'busy', msg: '正在执行中，请稍候' };
  const cfg = await getConfig();
  if (!cfg.bridgeUrl) {
    const msg = '请先粘贴并保存 OMC 插件连接地址';
    await saveStatus('error', msg);
    return { ok: false, status: 'error', msg };
  }
  const today = todayStr();
  if (!manual && !cfg.autoEnabled) {
    return { ok: true, status: 'disabled', msg: '自动执行已关闭' };
  }
  if (!manual && cfg.lastDoneDay === today) {
    return { ok: true, status: 'already', msg: '今日已完成' };
  }

  isRunning = true;
  let tabId = null;
  try {
    // 1. Ask OMC plugin whether DoubaoWork actually needs check-in today (read-only!)
    if (!manual) {
      try {
        const stRes = await fetch(buildBridgeUrl(cfg.bridgeUrl, { action: 'status' }), { cache: 'no-store' });
        const stData = await stRes.json();
        if (!stData || stData.ok === false) {
          const msg = (stData && stData.error && stData.error.message) || '连接地址校验失败';
          await saveStatus('error', msg);
          return { ok: false, status: 'error', msg };
        }
        if (stData.checked_in_today) {
          const msg = 'NAS 回查确认今日已签到，无需重复点击';
          await saveStatus('already', msg, today);
          return { ok: true, status: 'already', msg };
        }
        if (stData.need_checkin === false) {
          const msg = stData.reason || '当前无需签到';
          await saveStatus('skipped', msg);
          return { ok: true, status: 'skipped', msg };
        }
      } catch (e) {
        const msg = '无法连接 OMC 插件：' + (e && e.message ? e.message : String(e));
        await saveStatus('error', msg);
        return { ok: false, status: 'error', msg };
      }
    }

    // 2. Open DoubaoWork activity page in a background tab (UA modified by declarativeNetRequest + document_start ua_spoof.js)
    const tab = await chrome.tabs.create({ url: TARGET_URL, active: false });
    tabId = tab.id;
    // Also attach a tab-scoped session header rule using the real UA + SamanthaDoubao token
    const spoofedHeaderUA = navigator.userAgent.includes('SamanthaDoubao')
      ? navigator.userAgent
      : navigator.userAgent + ' SamanthaDoubao/2.33.5';
    try {
      await chrome.declarativeNetRequest.updateSessionRules({
        removeRuleIds: [9001],
        addRules: [{
          id: 9001,
          priority: 2,
          action: {
            type: 'modifyHeaders',
            requestHeaders: [{ header: 'User-Agent', operation: 'set', value: spoofedHeaderUA }],
          },
          condition: {
            tabIds: [tabId],
            urlFilter: '||www.doubao.com/',
            resourceTypes: ['main_frame', 'sub_frame', 'xmlhttprequest', 'script'],
          },
        }],
      });
    } catch (_) {}
    await waitTabComplete(tabId, 25000);
    // Give SPA a short moment to bootstrap SDK
    await new Promise((r) => setTimeout(r, 2500));

    const [{ result }] = await chrome.scripting.executeScript({
      target: { tabId },
      world: 'MAIN',
      func: pageCheckinScript,
      args: [ALREADY_WORDS, CLICK_WORDS, NOT_LOGIN_WORDS],
    });
    let out = result || { status: 'unknown', msg: '脚本未返回结果' };
    await reportToPlugin(cfg.bridgeUrl, out.status, out.msg);

    // If clicked or claimed, actively poll NAS read-only status (2s, 4s, 6s) to confirm final state
    if (out.status === 'clicked' || out.status === 'claimed') {
      for (const waitMs of [2500, 4000, 6000]) {
        await new Promise((r) => setTimeout(r, waitMs));
        try {
          const stRes = await fetch(buildBridgeUrl(cfg.bridgeUrl, { action: 'status' }), { cache: 'no-store' });
          const stData = await stRes.json();
          if (stData && stData.ok && stData.checked_in_today) {
            const creditTxt = stData.daily_credit ? ` (+${stData.daily_credit} 额度)` : '';
            out = {
              status: 'claimed',
              msg: `签到成功！NAS 回读确认今日已签到${creditTxt}`,
            };
            break;
          }
        } catch (_) {}
      }
    }

    const doneDay = out.status === 'claimed' || out.status === 'already' ? today : null;
    await saveStatus(out.status, out.msg, doneDay);
    return { ok: true, ...out };
  } catch (e) {
    const msg = '执行异常：' + (e && e.message ? e.message : String(e));
    await saveStatus('error', msg);
    await reportToPlugin(cfg.bridgeUrl, 'error', msg);
    return { ok: false, status: 'error', msg };
  } finally {
    try {
      await chrome.declarativeNetRequest.updateSessionRules({ removeRuleIds: [9001] });
    } catch (_) {}
    if (tabId !== null) {
      try {
        await chrome.tabs.remove(tabId);
      } catch (_) {}
    }
    isRunning = false;
  }
}

function ensureAlarm() {
  chrome.alarms.create(ALARM_NAME, {
    delayInMinutes: 1,
    periodInMinutes: 30,
  });
}

chrome.runtime.onInstalled.addListener(() => ensureAlarm());
chrome.runtime.onStartup.addListener(() => ensureAlarm());
chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm.name === ALARM_NAME) {
    runCheckinFlow(false);
  }
});

chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
  if (!msg || !msg.type) return false;
  if (msg.type === 'RUN_NOW') {
    runCheckinFlow(true).then(sendResponse);
    return true;
  }
  if (msg.type === 'TEST_CONN') {
    (async () => {
      const url = (msg.bridgeUrl || '').trim();
      if (!url) return sendResponse({ ok: false, msg: '请输入连接地址' });
      try {
        const res = await fetch(buildBridgeUrl(url, { action: 'status' }), { cache: 'no-store' });
        const d = await res.json();
        if (!d || d.ok === false) {
          return sendResponse({ ok: false, msg: (d && d.error && d.error.message) || '校验失败' });
        }
        if (d.checked_in_today) {
          const msg = `今日已签到${d.daily_credit ? ' (+' + d.daily_credit + ' 额度)' : ''}`;
          await saveStatus('already', 'NAS 实时确认：' + msg, todayStr());
        }
        sendResponse({
          ok: true,
          msg: d.checked_in_today ? '连接正常 · 今日已签到' : '连接正常 · 今日待签到',
          data: d,
        });
      } catch (e) {
        sendResponse({ ok: false, msg: '连接失败：' + e.message });
      }
    })();
    return true;
  }
  return false;
});
