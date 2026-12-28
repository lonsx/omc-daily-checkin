# OMC 每日签到中心 (`omc-daily-checkin`)

<p align="center">
  <img src="assets/logo.svg" width="96" height="96" alt="OMC Daily Check-in Hub Logo" />
</p>

<p align="center">
  专为 <strong>Oh-My-CPA (OMC) / CLIProxyAPI v8+</strong> 打造的多平台多账号定时自动签到与额度监控原生插件（纯 Go 标准库，零外部依赖）。
</p>

---

## ✨ 功能特性

- **复用 OMC 登录凭据**：通过 CPA `host.auth.*` RPC 自动发现已登录账号（只读回退扫描 `auth_dir`），未登录平台提示前往 OMC 对应插件登录。
- **多平台独立配置与面板**：内置离线中文 Web UI（注册于 CPA 侧边栏「每日签到中心」），分平台展示账号状态、余额、到期预警、任务/钱包明细与执行历史。
- **默认继承 CPA 代理**：支持 `inherit`（自动读取 CPA `requests.proxy-url`）/ `direct` / `custom` 三种模式。
- **安全护栏**：
  - 写接口启用每进程随机 CSRF 令牌保护（同时支持请求头 `X-Omc-Checkin-Token` 与 `?_t=` 查询参数，兼容 OMC 反代）。
  - 持久化状态写入 `/CLIProxyAPI/plugins/.omc-daily-checkin/state.json`，不触发 CPA 凭据文件监听器。
  - 默认关闭 `allow_token_refresh`，避免与 OMC 插件抢占 `refreshToken` 轮换链。
- **多渠道推送通知**：支持企业微信应用消息（`QYWX_AM`）、企业微信群机器人 Webhook、PushPlus、Bark、WxPusher、Server酱、钉钉、飞书（含加签）、Telegram，支持「仅变更/失败 / 每次 / 仅失败」三种策略。

---

## 🧩 支持平台与实测策略

| 平台 | 凭据兼容性 | 核心能力 | 关键避坑与保护 |
| :--- | :--- | :--- | :--- |
| **WorkBuddy（国内 / 国际）** | 同时兼容 `omc-workbuddy-oauth`、`codebuddy-intl-cpa` 与通用格式 | 国内版：每日签到、热力图活跃上报、成长任务接取/领奖、宠物旅行（领奖→校验 idle→盲盒→出发）、抽奖、7/14/28d 连登兑换、新手礼包/补偿（本地防重）、可选补签卡；国际版：每日签到、活跃上报、积分前后对比、只读任务状态 | 国际版遵守 `growth:false` 不伪造国内事件；遇 `11140` / `11-128` 立即停止且不重试；支持企业版账号识别跳过 |
| **Trae 国内版** | `omc-trae-oauth` | 先查状态再单次 `claim`、领取后回读确认、积分包余量与到期提醒、可选 ECDSA P-256 设备证明续期 | `9004` / `9095` 视为今日已签；遇 `9074` 按账号记录冷却（默认平时 55m / 高峰 12m），可选全局熔断 |
| **Qoder 国内 / 国际** | `omc-qoder-oauth` | 使用 `cosy-clienttype: 10` / `User-Agent: Qoder` 拉取 `/sash/api/v1/me/campaigns` 动态活动、配额监控、可选 Pro 升级活动、CN 最小头回退 | 严格过滤 `actionType == "CLAIM_BENEFIT"`，避免误点推广弹窗；正确区分旧接口 `DISABLED` 与免费版基础额度 0（未获配） |
| **豆包工作 DoubaoWork** | `omc-doubaowork-oauth` | 只读查询 `v3/detail` 活动与每日签到状态 + **配套 Chrome/Edge 浏览器扩展（`v1.3.0`）** 后台静默真实 SDK 点击签到 + NAS 自动只读回查闭环 | **710010702 安全锁**：默认禁止纯 HTTP `landing/checkin`（避免不可逆消耗当日额度）；扩展同时伪装 HTTP UA 与 JS `navigator.userAgent`（`SamanthaDoubao/2.33.5`） |
| **千问办公 QwenWork** | `omc-qwenwork-oauth` | 定时访问 `account-context` 与 `wallets` 维持登录态（保活），分桶展示 **每日 / 月度 / 长期** 积分与钱包到期预警 | 个人版当前无公开 HTTP 签到/任务领奖接口，仅保留只读「查状态」按钮 |

---

## 📦 在 Oh-My-CPA / CLIProxyAPI 中安装

### 方式一：通过 GitHub 插件源安装（推荐）

在 CPA `config.yaml` 中添加本仓库的 `registry.json` 作为插件源：

```yaml
plugins:
  enabled: true
  dir: /CLIProxyAPI/plugins
  store-sources:
    - "https://raw.githubusercontent.com/lonsx/omc-daily-checkin/main/registry.json"
```

然后在 OMC「设置 → 插件 → 插件商店」中搜索 **`OMC 每日签到中心`**（`omc-daily-checkin`）一键安装并启用。

### 方式二：手动下载 Release 安装

从 [Releases](https://github.com/lonsx/omc-daily-checkin/releases) 下载对应系统架构的压缩包（`linux_amd64` / `linux_arm64` / `darwin_amd64` / `darwin_arm64` / `windows_amd64` / `windows_arm64`），解压到 CPA 插件目录（如 `/CLIProxyAPI/plugins/linux/arm64/`），并在 `config.yaml` 启用：

```yaml
plugins:
  configs:
    omc-daily-checkin:
      enabled: true
```

---

## 🫘 豆包工作浏览器扩展安装（推荐）

由于豆包活动页 `/alice/ug/campaign/landing/checkin` 需要官方页面 SDK 生成 `biz_params`，插件内已内嵌配套扩展 **`omc-doubao-helper.zip`**（`v1.3.0`，也可从 Release 下载）：

1. 打开「OMC 每日签到中心 → 豆包工作」标签页，点击 **「⬇️ 下载浏览器插件 (ZIP)」** 并解压到固定目录。
2. 在 Chrome / Edge 打开 `chrome://extensions`（或 `edge://extensions`），开启 **「开发者模式」**，点击 **「加载已解压的扩展程序」** 选择解压目录。
3. 回到插件页面点击 **「📋 复制插件连接地址」**，粘贴到扩展弹窗并点击 **「保存并测试连接」**。
4. 扩展每 30 分钟先只读询问 NAS；仅当今天未签到时，才会在后台静默打开 `https://www.doubao.com/pc/agent-explore` 并精准点击 `<button>「立即签到」`，随后主动轮询 NAS 回查最终状态（`claimed` / `already`）。

> 前提：安装扩展的浏览器已登录过 `www.doubao.com`。

---

## 🔔 推送配置说明（含 `QYWX_AM`）

- **企业微信应用消息 (`QYWX_AM`)**：格式为 `corpid,corpsecret,touser,agentid[,media_id]`（密钥在接口和界面中自动脱敏显示）。
- 同时也支持：企业微信群机器人 Webhook、PushPlus、Bark、WxPusher、Server酱、钉钉、飞书（支持加签 Secret）、Telegram。

---

## 🛠️ 本地构建

需要 Go 1.24+（启用 CGO）、GCC 与 Python 3：

```bash
make package-ext   # 打包豆包浏览器扩展到 assets/omc-doubao-helper.zip
make vet           # 静态检查
make build         # 构建当前平台原生插件 (.so / .dylib / .dll)
make package       # 生成 Release 压缩包及 SHA256
```

推送 `v*` 标签后，GitHub Actions（[`.github/workflows/release.yml`](.github/workflows/release.yml)）会自动构建全 6 平台二进制包、`omc-daily-checkin.omc.json`、`omc-doubao-helper.zip` 与 `checksums.txt` 并发布 Release。

---

## 🙏 致谢与参考

感谢以下开源项目提供协议与设计参考：

- [L0NE-6/WorkBuddy-Daily](https://github.com/L0NE-6/WorkBuddy-Daily)
- [L0NE-6/DoubaoWork-Daily](https://github.com/L0NE-6/DoubaoWork-Daily)
- [L0NE-6/Qoder-Daily](https://github.com/L0NE-6/Qoder-Daily)
- [L0NE-6/Trae-AutoCheckin](https://github.com/L0NE-6/Trae-AutoCheckin)
- [canyexuanfan/agent-checkin-automation](https://github.com/canyexuanfan/agent-checkin-automation)
- [AIcivilization/dsh-checkin-all](https://github.com/AIcivilization/dsh-checkin-all)
- [sjzsdu/signhub](https://github.com/sjzsdu/signhub)
- [smart-open/TraeWorkAssistant](https://github.com/smart-open/TraeWorkAssistant)
- [lv_370z/dsh-sign-hub](https://gitee.com/lv_370z/dsh-sign-hub)
- [techysy/CreditDaddy](https://github.com/techysy/CreditDaddy)
- [omc-community](https://github.com/omc-community)

## 📄 License

[MIT](LICENSE) © 2026 lonsx
