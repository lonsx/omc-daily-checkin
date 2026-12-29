function setStatus(html) {
  document.getElementById('statusBox').innerHTML = html;
}

function fmtTime(iso) {
  if (!iso) return '未执行';
  const d = new Date(iso);
  return isNaN(d.getTime()) ? iso : d.toLocaleString('zh-CN', { hour12: false });
}

function esc(s) {
  return String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
}

async function load() {
  const data = await chrome.storage.local.get([
    'bridgeUrl',
    'autoEnabled',
    'lastRunAt',
    'lastStatus',
    'lastMsg',
  ]);
  document.getElementById('bridgeUrl').value = data.bridgeUrl || '';
  document.getElementById('autoEnabled').checked = data.autoEnabled !== false;
  if (data.lastMsg) {
    const cls = ['claimed', 'already'].includes(data.lastStatus) ? 'ok' : ['error', 'restricted', 'not_logged_in'].includes(data.lastStatus) ? 'err' : 'warn';
    setStatus(`<div>状态：<strong class="${cls}">${esc(data.lastStatus)}</strong></div><div>${esc(data.lastMsg)}</div><div style="color:#94a3b8;font-size:11px;margin-top:2px;">时间：${esc(fmtTime(data.lastRunAt))}</div>`);
  }
  // Silently sync latest confirmed status from NAS whenever popup opens
  if (data.bridgeUrl) {
    chrome.runtime.sendMessage({ type: 'TEST_CONN', bridgeUrl: data.bridgeUrl }, (resp) => {
      if (resp && resp.ok && resp.data) {
        if (resp.data.checked_in_today) {
          const creditTxt = resp.data.daily_credit ? ` (+${resp.data.daily_credit} 额度)` : '';
          const rwTxt = resp.data.claimable_rewards ? ` · 另有 ${resp.data.claimable_rewards} 项待领/待做奖励` : '';
          setStatus(`<div>状态：<strong class="ok">already / 已完成</strong></div><div>NAS 实时确认：今日已签到${esc(creditTxt)}${esc(rwTxt)}</div><div style="color:#94a3b8;font-size:11px;margin-top:2px;">账号：${esc(resp.data.account || '')}</div>`);
        } else if (data.lastStatus === 'clicked') {
          setStatus(`<div>状态：<strong class="warn">pending</strong></div><div>已点击，但 NAS 回查暂未显示已签，请稍后再试或到豆包页确认</div>`);
        }
      }
    });
  }
}

document.getElementById('btnSave').addEventListener('click', async () => {
  const url = document.getElementById('bridgeUrl').value.trim();
  const autoEnabled = document.getElementById('autoEnabled').checked;
  await chrome.storage.local.set({ bridgeUrl: url, autoEnabled });
  if (!url) {
    setStatus('<span class="warn">已清空连接地址</span>');
    return;
  }
  const btn = document.getElementById('btnSave');
  btn.disabled = true;
  setStatus('正在测试连接…');
  chrome.runtime.sendMessage({ type: 'TEST_CONN', bridgeUrl: url }, (resp) => {
    btn.disabled = false;
    if (resp && resp.ok) {
      setStatus(`<span class="ok">✅ ${esc(resp.msg)}</span>`);
    } else {
      setStatus(`<span class="err">❌ ${esc((resp && resp.msg) || '连接失败')}</span>`);
    }
  });
});

document.getElementById('btnRun').addEventListener('click', () => {
  const btn = document.getElementById('btnRun');
  btn.disabled = true;
  setStatus('正在后台打开豆包活动页并执行签到（约需 5~25 秒）…');
  chrome.runtime.sendMessage({ type: 'RUN_NOW' }, (resp) => {
    btn.disabled = false;
    if (!resp) {
      setStatus('<span class="err">无响应，请重试</span>');
      return;
    }
    const cls = ['claimed', 'already'].includes(resp.status) ? 'ok' : ['error', 'restricted', 'not_logged_in'].includes(resp.status) ? 'err' : 'warn';
    setStatus(`<div>结果：<strong class="${cls}">${esc(resp.status)}</strong></div><div>${esc(resp.msg || '')}</div>`);
  });
});

document.getElementById('btnOpen').addEventListener('click', () => {
  chrome.tabs.create({ url: 'https://www.doubao.com/pc/agent-explore' });
});

load();
