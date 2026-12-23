# DJOneHub

DJOneHub 是一款面向**大疆第一代 4G 模块**的第三方 macOS 管理工具。它通过 USB 与模块现有接口通信，让模块无需虚拟机即可在 Mac 上完成短信收发、语音通话、AI Agent 接听/拨打、eSIM Profile 管理、AT 指令调试和 USB 4G 上网。

程序及管理页面均在本机运行，默认只监听 `127.0.0.1:7575`。只有在用户主动启用相应的 Bark 转发时，新短信、未接来电或 AI 接听通话信息才会发送到该通道独立配置的 Bark API。

> [!IMPORTANT]
> DJOneHub 是非官方第三方项目，与 DJI、Quectel、运营商及 eSIM 卡片厂商不存在隶属、授权或合作关系。

远程 iPhone 接听的升级、服务重启、Mac 配对管理与手机扫码操作，见[当前操作指南](docs/REMOTE_OPERATIONS_GUIDE.md)（2026-10-12 / R11）。已有配对通常无需因升级重建。凭据有效期、更新与恢复见[凭据更新指南](docs/CREDENTIAL_UPDATE_GUIDE.md)；本机/局域网 Web 访问地址配置（localhost 别名、局域网密码访问）见[Web 操作指南](docs/REMOTE_WEB_OPERATIONS_GUIDE.md)第 1.1 节。

## 功能概览

| 功能 | 状态 | 说明 |
| --- | --- | --- |
| 模块自动识别 | 已实现 | 识别大疆第一代 4G 模块，并处理拔出、重新连接和换卡 |
| 多模块管理 | 预览 | 通过 USB Hub 同时发现和管理多个模块，短信、来电、eSIM 与 AT 状态按模块隔离 |
| 模块状态 | 已实现 | 显示运营商、信号、网络制式、SIM 状态和当前工作模式 |
| 短信管理 | 已实现 | 接收、发送、自动轮询、验证码提取及模块旧短信清理 |
| 来电监控 | 已实现 | 实时显示语音来电状态，并在 Web 端保留最近 100 条运行期记录 |
| 双向语音通话 | 预览 | 使用原生 macOS 音频宿主接听或拨打电话，支持麦克风、扬声器、静音和录音 |
| AI Voice Agent | 预览 | 支持 Qwen/OpenAI 实时语音，以及 Qwen/OpenAI STT + MiniMax LLM/TTS 级联；包含 Web Profile、实时转写、降级、审计、受控工具与 iPhone App AI 接听记录同步 |
| Bark 通知 | 已实现 | 为短信和来电分别配置 API URL、别名和消息模板；未接及 AI 接听通话均可通知 |
| eSIM Profile | 已实现 | 读取、下载、启用、改名和删除兼容 eUICC 卡片中的 Profile |
| Profile 号码资料 | 已实现 | 将手动填写的号码保存到模块通讯录，并按 ICCID 关联 Profile |
| USB 4G 上网 | 已实现 | 切换 USB 网卡模式，让 macOS 使用 SIM 卡流量上网 |
| 网络与流量 | 已实现 | 查看 USB 网卡、默认出口、代理连通性、实时速度和本次流量 |
| AT 调试 | 已实现 | 在网页中直接向模块发送 AT 指令 |
| 深浅色外观 | 已实现 | 支持浅色、深色和跟随系统 |
| Intel Mac | 尚未发布 | 当前预览发行包仅提供 Apple Silicon 版本 |

## 接入准备

### 硬件

- 大疆第一代 4G 模块
- 可正常使用的实体 SIM，或与当前实现兼容的实体 eUICC/eSIM 卡片
- 支持数据传输的 USB-C 线缆
- 连接多个模块时，建议使用带独立供电的 USB Hub
- Apple Silicon Mac
- 使用人工通话或 AI Agent 时，需要允许随发行包启动的音频宿主访问麦克风

模块的 USB 设备标识通常为 `2ca3:4006`。如果连接后 macOS 完全没有发现 USB 设备，请优先确认线缆支持数据传输。

### 系统

- macOS 13 Ventura 或更新版本
- 当前发行包支持 Apple Silicon，即 M1、M2、M3、M4 及后续 Apple 芯片
- Intel Mac 版本尚未发布和真机验证

发行包已经携带运行所需的 `libusb`。普通用户不需要安装 Homebrew、Go、Node.js 或其他开发环境。

### 指示灯

| 状态 | 常见含义 |
| --- | --- |
| 红色常亮 | 未插入 SIM 卡 |
| 红色闪烁 | SIM 卡未被正常识别 |
| 绿色常亮 | SIM 已识别，蜂窝信号通常较好 |
| 绿色闪烁 | SIM 已识别，蜂窝信号可能较弱或仍在注册 |

不同固件的灯光行为可能存在差异，最终应以网页中的 SIM、信号和网络注册状态为准。

## 接入原理

大疆第一代 4G 模块通过不同的 USB 组合模式向 macOS 暴露管理接口或网络接口。DJOneHub 没有修改模块固件，而是根据模块现有 USB 接口实现本机通信，并预设了常用的短信模式和上网模式。

| 模式 | 页面名称 | 主要用途 |
| --- | --- | --- |
| 模式 0 | 短信模式 | 读取状态、收发短信、管理 eSIM 和发送 AT 指令 |
| 模式 1 | 上网模式 | 向 macOS 暴露 USB 网卡，通过 SIM 卡流量上网 |
| 模式 2 | 实验模式 2 | 用途尚未确认，不建议日常使用 |
| 模式 3 | 实验模式 3 | 用途尚未确认，不建议日常使用 |

切换模式时，模块会重新枚举 USB 接口，页面可能短暂显示设备断开。请等待系统重新识别，不要在 eSIM Profile 写入等关键操作过程中拔出模块或切换模式。

连接多个模块时，页面顶部会出现模块选择器。程序使用模块 IMEI 生成本机 Device ID，并以 USB Hub 端口链跟踪当前连接；可以为每台模块设置本机别名。为避免 macOS 默认路由和模块私网网段冲突，当前版本只允许一台模块被设置为上网模式，其他模块仍可保持短信/管理模式。

## 下载

请前往项目的 **Releases** 页面，下载文件名中包含 `macOS-arm64` 的 ZIP 发行包。

Release 页面还会提供同名的 `.sha256` 文件。它不是程序的一部分，也不是安装必需文件，仅用于确认 ZIP 是否下载完整、是否与发布者生成的文件一致。

GitHub 自动生成的 `Source code (zip)` 和 `Source code (tar.gz)` 是源码快照，适合开发者阅读和构建，不能替代已经打包好的 macOS 发行包。

验证 ZIP 时，在下载目录执行：

```sh
shasum -a 256 DJOneHub-*.zip
```

将输出与 `.sha256` 文件中的值比较即可。

## 安装

1. 完整解压下载的 ZIP，不要只从压缩包中拖出单个文件。
2. 打开 macOS“终端”。
3. 输入 `cd `，在 `cd` 后保留一个空格。
4. 把解压得到的 DJOneHub 文件夹拖入终端窗口，然后按回车。
5. 执行安装命令：

```sh
./install
```

![在发行包目录执行安装命令](docs/images/install.png)

安装过程中，macOS 可能要求输入当前用户的管理员密码。输入密码时终端不会显示圆点或星号，这是正常现象。

程序主体会安装到：

```text
/usr/local/libexec/djonehub
```

终端命令入口会创建在：

```text
/usr/local/bin/djonehub
```

安装完成后，无论终端当前位于哪个目录，都可以直接使用 `djonehub` 命令。

## 首次启动

1. 先将 SIM 或 eUICC 卡片插入模块。
2. 使用支持数据传输的 USB-C 线连接模块与 Mac。
3. 等待 macOS 完成 USB 设备枚举。
4. 在终端中启动 DJOneHub：

```sh
djonehub start
```

程序会自动打开本机管理页面：

```text
http://127.0.0.1:7575
```

启动程序的终端需要保持运行。按 `Control+C` 可以停止程序。如果浏览器没有自动打开，可以执行：

```sh
djonehub open
```

## macOS 阻止打开时

当前预览版没有使用 Apple Developer ID 公证签名。首次运行时，macOS 可能提示无法验证开发者或阻止程序启动。

请先打开：

```text
系统设置 -> 隐私与安全性
```

在安全提示附近选择“仍要打开”，然后重新启动 DJOneHub。

如果系统仍提示文件已损坏，可以回到解压后的发行包目录执行：

```sh
xattr -dr com.apple.quarantine ./djonehub ./bin ./lib
./djonehub start
```

> [!CAUTION]
> 只应对从本项目可信 Release 页面下载、并核对过 SHA-256 的文件执行移除隔离属性的操作。

## 使用说明

### 短信模式

短信模式用于接收和发送短信、自动轮询新短信、提取常见验证码、管理 eSIM Profile 和发送 AT 指令。

程序读取并缓存完整短信后，会自动清理模块 `ME` 以及 SIM 卡 `SM` 中对应的已接收短信；尚未收齐的长短信分片会保留。已通知记录保存在本机，重启后不会把这些旧短信再次推送到 Bark 或 DJOneHub APP。“清空模块旧短信”仍只手动清理模块内部 `ME` 存储。网页收件箱主要缓存在程序内存中，关闭程序后，本次运行期间读取的短信缓存会自动清除。

发送国际短信时，请填写完整国际号码，区号和号码之间不需要空格：

```text
+86138XXXXXXXX
+447700900XXX
```

短信能否发送或接收，还取决于 SIM 套餐、漫游状态、运营商网络注册、短信中心配置和模块兼容性。

#### Bark 通知转发

在“短信”页面展开“Bark 通知转发”，填写包含 `{message}` 占位符的 API 链接和自定义别名，然后启用并保存。例如：

```text
https://api.day.app/你的Key/{message}?group=短信通知
```

收到新短信后，DJOneHub 会将通知内容拼成 `[自定义别名]短信内容`，对整段内容进行 URL 编码，再替换链接中的 `{message}`。页面提供测试通知按钮；测试使用已经保存的配置。通过本机发送的短信不会触发 Bark 转发。来电页面提供独立的 Bark 配置：未接来电或由 AI 接听的来电结束后会各发送一次，人工接听和外呼不会触发；模板中的 `{status}` 会显示“未接来电”或“AI 已接听”。

Bark API Key 和相关设置保存在本机 `~/Library/Application Support/DJOneHub/bark-settings.json`，文件权限为仅当前用户可读写。启用该功能意味着短信内容或来电号码会发送给 Bark 服务，请根据数据敏感程度自行决定是否启用。

### eSIM 与卡片管理

该页面用于管理插在实体 SIM 卡槽中的兼容 eUICC/eSIM 卡片，不是用于管理 Mac 内置 eSIM。插入普通实体 SIM 时，可以忽略此页面。

当前支持：

- 读取 EID、固件、可用空间和已安装 Profile
- 查看 Profile 名称、服务商、类型和 ICCID
- 下载新的 Profile
- 启用不同 Profile
- 修改 Profile 名称
- 删除 Profile
- 检测卡片通讯录兼容性
- 将号码资料保存到模块通讯录，并按 ICCID 关联

![下载新的 eSIM Profile](docs/images/esim-download.png)

不同实体 eUICC 产品即使都遵循 SGP.22，也不代表每项扩展功能完全一致。目前只在手头的兼容卡片上完成过主要功能验证，其他产品需要自行测试。

> [!WARNING]
> 启用、下载、改名和删除 Profile 都会改动实体卡片。写入过程中不要拔出模块。删除 Profile 通常不可撤销。

### 语音通话与 AI Agent

语音通话使用独立的原生 macOS 音频宿主按 USB `vendor_id`、`product_id` 和 `location_id` 精确绑定当前模块。发行包启动器会自动启动该宿主；从源码运行时需要分别启动 Go 后端和 Swift 音频宿主。首次人工通话会触发 macOS 麦克风权限请求。

Voice Agent 当前提供三种组合：

- `qwen`：Qwen Audio Realtime 原生双工语音。
- `openai`：OpenAI Realtime 原生双工语音。
- `minimax`：Qwen 或 OpenAI 流式 STT → MiniMax LLM → MiniMax TTS。

API Key 必须在启动 DJOneHub 后端前通过环境变量提供，不会保存到浏览器、Swift 音频宿主或 Voice Agent Profile。最小配置示例：

```sh
# 按实际 Provider 设置一个或多个 Key
export DASHSCOPE_API_KEY='...'
export OPENAI_API_KEY='...'
export MINIMAX_API_KEY='...'

./dist/djonehub-macos
```

查询就绪状态并启用 Qwen：

```sh
curl http://127.0.0.1:7575/api/voice-agent/status

curl -X PUT http://127.0.0.1:7575/api/voice-agent/config \
  -H 'Content-Type: application/json' \
  -d '{
    "enabled": true,
    "provider": "qwen",
    "voice": "Cherry",
    "instructions": "你是电话客服，请用简洁自然的中文回答。",
    "auto_answer_delay_ms": 1200
  }'
```

进入“来电”页面即可管理 Voice Agent Profile，并查看 Provider 就绪状态、实时转写、运行事件、待确认工具和审计。受控电话工具、审计日志和自动接听固定开启，审计内容自动脱敏固定关闭；自动接听会在延迟结束时再次确认同一来电仍在振铃，才会发送接听指令。完整的 OpenAI、MiniMax、STT 模型、Endpoint 覆盖和人工模式回退示例见 [`docs/voice-agent-first-batch.md`](docs/voice-agent-first-batch.md)。

iPhone 远程通话当前支持按模块配置、通话 UUID 与接听路由隔离、常驻 WSS、CallKit 在线 App、Opus 媒体和 TURN 临时凭据。用户已确认前台 CallKit 接听测试通过；App 新增接听/拒接、挂断、静音、扬声器和计时，并接入配对模块主动拨号及取消。APNs/PushKit 后台唤醒和离线邀请恢复已接入，尚待实际签名、推送配置和后台真机验收；新呼出仍待升级后的公网真机验收，整体状态继续标记为联调版。AI 启用时始终选择 AI 分支；振铃或通话中不能修改 AI 开关或远程接听配置。配置与路由见 [`docs/remote-calls-first-batch.md`](docs/remote-calls-first-batch.md)；UUID 绑定命令、幂等、接听前资源仲裁及当前限制见 [`docs/remote-calls-second-batch.md`](docs/remote-calls-second-batch.md)；独立远程音频、短队列和 Opus 基础见 [`docs/remote-calls-third-batch.md`](docs/remote-calls-third-batch.md)；WebRTC 本机双向互通、接收抖动缓冲及音频激活门禁见 [`docs/remote-calls-fourth-batch.md`](docs/remote-calls-fourth-batch.md)；远程会话协调、接听权争用和超时收尾见 [`docs/remote-calls-fifth-batch.md`](docs/remote-calls-fifth-batch.md)；受认证的宿主控制、凭证分发与 UAC 就绪确认见 [`docs/remote-calls-sixth-batch.md`](docs/remote-calls-sixth-batch.md)；Relay 单次配对、安装身份、凭证轮换与撤销见 [`docs/remote-calls-seventh-batch.md`](docs/remote-calls-seventh-batch.md)；鉴权 WSS、在线邀请和 Hub 会话适配见 [`docs/remote-calls-eighth-batch.md`](docs/remote-calls-eighth-batch.md)；活动连接续期和 Go 凭据刷新客户端见 [`docs/remote-calls-ninth-batch.md`](docs/remote-calls-ninth-batch.md)；Keychain profile、刷新崩溃恢复和原生命令见 [`docs/remote-calls-tenth-batch.md`](docs/remote-calls-tenth-batch.md)；常驻 Hub 连接、来电调度及在线联调入口见 [`docs/remote-calls-eleventh-batch.md`](docs/remote-calls-eleventh-batch.md)；iOS 工程、CallKit/WebRTC、Keychain 和 TURN 联调见 [`docs/remote-calls-twelfth-batch.md`](docs/remote-calls-twelfth-batch.md)。后台推送配置与当前验证边界见 [`docs/remote-calls-thirteenth-batch.md`](docs/remote-calls-thirteenth-batch.md)。公网 Relay 安装在已有 TCP 80/443 网站的 CentOS Linux 8 上，复用 `https://oops.work` 证书，信令地址为 `https://oops.work:8443`，步骤见 [`docs/REMOTE_IPHONE_INSTALL_AND_TEST.md`](docs/REMOTE_IPHONE_INSTALL_AND_TEST.md)。 已有部署的保留配对升级及完整拨打/接听验收见 [`docs/REMOTE_IPHONE_CALL_FLOW.md`](docs/REMOTE_IPHONE_CALL_FLOW.md)。

检测到来电或外呼状态后，AI Agent 会在电话接通前预先建立 Provider WebSocket；媒体通道就绪后会立即主动、简短地问候对方，不再额外等待 3 秒。未接、拒接、换来电或修改 AI Profile 时会回收预连接。该策略同时适用于 Qwen/OpenAI Realtime 和 MiniMax 级联模式。音色是 Provider 专属配置：OpenAI 推荐 `marin` 或 `cedar`，Qwen 默认 `Cherry`；Web 页面切换 Provider 时会自动修正已知的不兼容音色。

AI 模式处理的入站通话会在接通时自动开始 WAV 录音，并在通话结束时停止；录音左声道保存来电方语音，右声道保存实际播放给通话方的 AI 语音，文件仍保存在本机 `recordings` 目录。若已启用来电 Bark，通话结束后还会发送一次“AI 已接听”通知。配对远程 iPhone（DJ电话通 App）后，Mac Hub 会通过 Relay（`/v1/agent-calls`，仅内存临时缓存、不上传原始录音文件）将各授权线路的 AI 接听记录与通话转写同步到 App，并在 AI 接听结束后立即触发快照上报并通过 APNs（`/v1/agent-call-notifications`）向该线路已授权的 iPhone 推送新记录提醒；点击推送可直接跳转到「记录 → AI 接听」并打开对应通话转写详情，也可手动按号码/转写/线路搜索、下拉刷新与回拨。若 Relay 前置了 Nginx，请同步更新 `deploy/remote-call/nginx-relay.locations.conf`（为 `location = /v1/agent-calls` 放宽 `client_max_body_size 1m;`，避免被 `/v1/` 默认的 `8k` 限制拦截返回 413）。

Qwen/OpenAI 的 Realtime PCM 输出固定使用 24 kHz，进入模块前由后端经过抗混叠滤波转换为电话原生 8 kHz；Qwen 会话使用其协议规定的 `pcm` 格式名。Swift 音频宿主按 UAC 实际接收帧数推进 Agent 播放队列，并在首包播放前保留约 200 ms 抖动缓冲，云端快速推送的长回复不会再被 400 ms 本地缓冲截断。普通话通话默认使用 `zh`、中文上下文提示、近场降噪和 `gpt-4o-transcribe` 转写。

长回复使用跨 Realtime audio delta 保持状态的流式 FIR 降采样器，上行 8→16 kHz 插值也跨媒体消息保持连续，不会在云端分块边界重新初始化。Swift 播放队列采用读指针推进，并使用约 200 ms 首包缓冲和欠载后重新蓄水；UAC 满载时不会反复复制或重排整段 PCM。播放结束由独立的 `audio.done` 事件确认，不再受 usage 事件到达时机影响；默认提示 Agent 将单轮语音控制在约 20 秒内，复杂内容分段播报。

可靠性与安全默认值：

- 可分别配置主 Provider、MiniMax STT 降级和跨 Provider 降级；失败后使用指数退避熔断。
- 本地音频宿主断线后自动重连，来电方重新说话时会清空未播放的 AI 音频。
- 电话状态查询和挂断工具可自动执行；Voice Agent 的 DTMF 工具暂时停用，网页人工通话键盘不受影响。
- 转写审计固定持久化，只保存文本、状态、录音元数据和工具事件，不保存音频；内容不会自动脱敏。

### 上网模式

切换到上网模式前，需要插入包含可用流量的 SIM。模块通常会通过 DHCP 为 Mac 分配类似 `192.168.225.x` 的局域网地址，并完成蜂窝网络接入和转发。

![上网模式下的实时速度和本次流量](docs/images/network-traffic.png)

首页会显示当前下载、当前上传、本次下载、本次上传和本次总流量。本次总流量等于本次下载与本次上传之和，只统计当前 DJOneHub 进程运行期间的数据；刷新网页不会清零，关闭程序后，下次启动会从零重新统计。

在 macOS 网络设置中可以找到模块对应的网络服务，本机实测名称为 `Baiwang`：

![macOS 识别到 Baiwang USB 网络服务](docs/images/macos-network.png)

如果切换到模块后代理失效，需要检查该网络服务的系统代理配置，或确认代理软件已启用 TUN/增强模式：

![为 Baiwang 网络服务配置本地代理](docs/images/macos-proxy.png)

页面流量数据仅用于观察当前会话，不等同于运营商账单。

### AT 调试

AT 调试页面允许直接向模块发送指令，例如：

```text
AT
AT+CSQ
AT+COPS?
AT+CPIN?
AT+CNUM
```

AT 指令可以改变网络注册、PDP、USB 模式、短信存储和 SIM 状态。不了解作用的指令不要直接执行，也不要照搬来源不明的刷机或写入命令。

## 常用命令

```text
djonehub start          启动并自动打开管理网页
djonehub start --demo   启动无硬件演示模式
djonehub stop           停止正在运行的程序
djonehub status         查看运行状态
djonehub logs           查看实时日志（Control+C 退出日志）
djonehub open           打开管理网页
```

最直接的停止方式，是回到启动 DJOneHub 的终端并按 `Control+C`。也可以在另一个终端中执行：

```sh
djonehub stop
```

建议先停止 DJOneHub，再拔出模块。如果直接拔出，程序会继续运行并等待设备重新连接。

## 日志与本地数据

日志保存在：

```text
~/Library/Logs/DJOneHub/djonehub.log
```

运行状态和本地数据目录为：

```text
~/Library/Application Support/DJOneHub
```

终端默认只显示启动、停止和错误摘要，底层 USB 日志写入日志文件。管理页面默认仅供本机访问，同一局域网内的其他设备不能直接访问。Bark 配置保存在该目录的 `bark-settings.json` 中；Voice Agent Profile 保存在 `voice-agent.json`，多模块模式则位于 `devices/<device-id>/voice-agent.json`。Profile 不包含云端 API Key。

## 卸载

先停止程序：

```sh
djonehub stop
```

删除命令入口和程序主体：

```sh
sudo rm -f /usr/local/bin/djonehub
sudo rm -rf /usr/local/libexec/djonehub
```

如需一并删除日志和本地运行数据：

```sh
rm -rf "$HOME/Library/Logs/DJOneHub"
rm -rf "$HOME/Library/Application Support/DJOneHub"
```

## 免安装运行

如果不希望安装到 `/usr/local`，可以保留完整解压目录，并在该目录执行：

```sh
./djonehub start
```

## 从源码构建

源码仓库面向开发者。普通用户应优先下载 Releases 中已经打包好的 ZIP。

构建 Apple Silicon 发行包需要：

- Apple Silicon Mac
- macOS 13 或更新版本
- Xcode Command Line Tools
- Swift 6（用于 `DJOneHubAudioHost`）
- Go 1.26.3 或兼容版本
- `pkg-config`
- 本机开发构建需要 libusb；发行构建需要可访问 GitHub Release，以下载并校验官方 libusb 1.0.30 源码

运行测试：

```sh
go test ./...
swift build --package-path macos/DJOneHubAudioHost -c debug
```

日常开发构建与运行：

```sh
./scripts/build-macos.sh
swift build --package-path macos/DJOneHubAudioHost -c debug

# 终端 1：先设置所需 API Key，再启动后端
./dist/djonehub-macos

# 终端 2：启动本地音频宿主
swift run --package-path macos/DJOneHubAudioHost \
  DJOneHubAudioHost --base-url http://127.0.0.1:7575
```

构建发行包：

```sh
./scripts/package-macos-arm64.sh v0.1.0-preview
```

生成的发行目录、ZIP 和 SHA-256 文件位于：

```text
dist/release/
```

发行脚本会同时构建 Go 主程序和 Swift 音频宿主。更完整的依赖检查、两进程调试和常见编译错误见 [`BUILD_AND_RUN_CN.md`](BUILD_AND_RUN_CN.md)。

远程 iPhone 接听的三端编译、Relay/Web 管理部署、iPhone 签名和配对见[统一部署指南](docs/DEPLOYMENT_GUIDE.md)。

## 常见问题

### 模块连接后没有反应

最常见原因是 USB-C 线只能充电、不能传输数据。请先更换确认支持数据传输的线，再检查接口和模块供电状态。

### 切换模式后设备短暂消失

模式切换会触发 USB 重新枚举，短暂断开通常不是故障。等待几秒，让页面重新识别模块。如果长时间没有恢复，可以停止 DJOneHub，重新插拔模块后再次启动。

### 换卡后仍显示旧信息

模块重新读取卡片和注册网络需要一定时间。如果刷新后仍未更新，可以停止程序，拔出模块并换卡，重新连接后再启动。切换 eSIM Profile 后也可能需要重启模块才能更新状态。

### SIM 在手机中可用，但模块不能收发短信

手机与模块可能使用不同的运营商配置、MBN、IMS、VoLTE 或漫游能力。SIM 能在手机注册，不代表一定兼容模块固件。请先检查运营商、网络注册、信号、短信中心和套餐限制。

### 上网模式下代理失效

macOS 的代理配置与网络服务相关。切换到 USB 网卡后，可能需要为 `Baiwang` 网络服务重新配置系统代理，或确认代理软件启用了 TUN/增强模式并监听正确端口。

### 能否从 iPhone 或 iPad 运行

不能直接运行。当前程序依赖 macOS、libusb、终端和本地网页服务。iOS/iPadOS 的 USB 权限和应用沙盒不同，需要单独开发并签名原生应用。

### 能否用于其他型号的 4G 模块

不能保证。当前 USB 识别、接口选择和模式切换主要围绕大疆第一代 4G 模块实现。即使内部使用相近芯片，不同硬件的 USB 组合、端点和固件指令也可能不同。

## 当前限制

- 当前发行包只支持 Apple Silicon，Intel 版本尚未发布和真机验证。
- 模式 2 和模式 3 尚未确定稳定用途。
- 不同 SIM、eUICC、运营商、漫游环境和模块固件的兼容性可能不同。
- 流量统计仅供参考，不等同于运营商账单。
- 当前使用临时签名，尚未经过 Apple Developer ID 公证。
- 管理页面默认仅供本机访问。

## 安全与资费提示

- 使用蜂窝数据前，请确认套餐、漫游资费和流量上限。
- 使用境外 SIM 或 eSIM 时，不要在资费不明确的情况下切换上网模式。
- 下载、启用或删除 Profile 前，确认卡片来源合法且账户允许相关操作。
- 不要公开 EID、ICCID、IMSI、完整手机号、短信验证码和日志中的个人信息。
- 发布问题截图或日志前，请先隐藏上述敏感字段。
- 请遵守所在地法律、运营商协议和 eSIM 服务条款。

## 项目来源与声明

DJOneHub 是在研究大疆第一代 4G 模块和原 VoHive 项目的基础上继续开发的 macOS 工具。仓库包含基于原 VoHive 代码演进而来的部分，以及为 macOS USB 通信、设备热插拔、本机网页管理、短信、eSIM、网络诊断和发行打包新增或修改的实现。

本项目不代表 DJI、Quectel、任何运营商或 eSIM 卡片厂商。相关商标和产品名称归各自权利人所有。

上游作者署名、来源和第三方组件说明见：

- [LICENSE](LICENSE)
- [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)
- 各 `third_party` 目录内随附的许可证与声明

## 许可证

本仓库公开源代码，但由于项目包含基于原 VoHive 演进的代码，不能擅自改用 MIT、Apache-2.0 等其他许可证。项目继续遵循 [PolyForm Noncommercial License 1.0.0](LICENSE)，仅允许许可证定义的非商业用途。

必须保留的上游声明：

```text
Required Notice: Copyright iniwex5 (https://github.com/iniwex5/vohive)
```

随发行包提供的 libusb 1.0.30 使用 GNU Lesser General Public License v2.1 or later；其他第三方组件分别遵循其自身许可证。详情见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。

如需将本项目或其衍生版本用于商业用途，请先自行取得相关权利人的许可。

## 致谢

- 原 VoHive 项目及作者 iniwex5
- libusb 及项目所使用的各开源组件贡献者
- 大疆第一代 4G 模块相关研究、测试和资料分享者

## 结束语

如果 DJOneHub 对你有帮助，欢迎通过 Issue 分享兼容性结果、问题日志或改进建议。提交截图和日志前，请务必隐藏手机号、EID、ICCID、IMSI 和短信验证码等隐私信息。
