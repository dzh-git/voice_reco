# VoiceSnap Offline 中文语音输入

Windows 离线版使用本地 SenseVoice 和 SendInput Unicode，默认按天保存手动语音输入文字，不访问剪贴板，不自动下载模型或更新。

## 会议复盘（2.5）

**启动即自动待命**。程序默认缓冲麦克风和 Windows 默认播放设备最近约 60 秒的音频。电脑在 10 秒内累计出声约 2 秒时保存两路内容，包括你先说的开场。两路安静约 10 分钟后转写，长会每约 2 小时分文件处理。无需每次点击开始。若要随 Windows 登录运行，另选托盘“开机自启动”。

只对麦克风讲话不会触发会议。视频、音乐等也可能触发，会议软件静音不会暂停本地麦克风。右键托盘可暂停会议麦克风、提前结束本场或关闭 **自动会议记录（麦克风和默认播放设备）**。选择会写入程序旁的配置。升级时缺少 `AutoMeeting` 字段默认开启。

**内网 Agent 从 [AGENTS.md](AGENTS.md) 开始**，按[会议接入任务书](docs/MEETING-AGENT.zh-CN.md)对接公司软件。已提供[本地发布脚本](scripts/publish_meeting.py)和[虚构会议样例](examples/meeting/demo/ready.json)。本版没有接入任何公司的账户或会议服务。

只关心会议时，建议关闭独立的“后台持续记录”。如需会后导入或手动控制，请先关闭自动会议记录，再右键托盘选择以下功能。

- **导入会议文件…**　优先导入带说话人的 VTT，也支持 TXT、SRT、16 kHz 单声道 PCM16 WAV 和 ready.json。可直接选择仓库中的样例清单试用。
- **自动导入就绪的会议**　默认关闭。内网工具准备好每场会议的材料后，程序从本地 MeetingInbox 导入。
- **开始会议录音…**　确认后同时录制麦克风和默认播放设备上所有应用的声音。结束时点 **停止会议并转写**。建议戴耳机。会议软件静音不会暂停独立麦克风，托盘提供单独的暂停开关。

点 **打开会议记录** 查看 `%LOCALAPPDATA%\VoiceSnap\Meetings\YYYY-MM-DD\` 下的 Markdown。音轨来源不能证明具体发言人身份，实际录制前先用测试会议检查双方声音。

## 后台持续记录

首次使用右键托盘，勾选 **后台持续记录**。开关默认关闭，重启后沿用上次设置。勾选 **开机自启动** 可在登录后自动运行。后台自动过滤静音、分段和安排本地转写，不向窗口输入文字。右键托盘查看待转写数量、时长和状态，选择 **查看今日后台记录** 回顾当天内容。

- 手动录音优先，仍用右 Ctrl 输入、Esc 取消。该时间段不会另存为后台录音。
- 后台文字按采集日期保存在 `%LOCALAPPDATA%\VoiceSnap\Background\YYYY-MM-DD.md`。待转写的音频暂存在同级 `Pending` 目录，成功后删除。关闭后台时暂停采集与新任务，下次开启后续转。
- 日常后台在约 6 秒安静后封存音频，每段最长 120 秒。时间标题只在每天开头及间隔至少 10 分钟时出现。使用音量阈值，不区分说话人。轻声可能漏掉，旁人说话、播放声或噪声可能入档。调度细节和异常处理见[使用说明](docs/OFFLINE-USAGE.zh-CN.md)。

## 每日复盘

右键托盘 → **查看今日语音记录**，用记事本查看今天的转写。选择 **打开记录文件夹** 可回看往日记录。每天一个 UTF-8 Markdown 文件，保存在 `%LOCALAPPDATA%\VoiceSnap\Daily\YYYY-MM-DD.md`。按录音开始时间归档，保留短句、重复内容和输入失败的有效转写，标明发送状态。

**手动文字记录默认开启，记录是本地明文，持续保留，需自行删除。** 取消勾选 **保存手动输入记录** 可暂停手动归档。后台开关独立控制。复盘笔记建议另存，避免覆盖程序后续追加的内容。

## 直接使用

如需移植到另一台电脑，使用单文件便携包 `dist/VoiceSnap-Offline-Portable-x64.exe`：复制该 EXE、双击解压，再运行解压文件夹内的 `voicesnap-offline.exe`。包内含本地模型和基础运行库；详细打包验证流程见 [便携包说明](docs/PORTABLE-PACKAGE.zh-CN.md)。

完整交付目录：`dist/VoiceSnap-Offline/`。双击其中的 `voicesnap-offline.exe`。保留旁边的 DLL 和 `models/sensevoice/` 文件夹，模型已预先放置到本地。

- Windows 10/11 x64；默认右 Ctrl 按一下开始，再按一下结束；Esc 取消。
- 保留原生托盘、热键设置、录音浮窗、提示音和错误反馈。
- Esc 取消、静音、识别失败和没有可输入文字的录音不会产生记录。错误日志仅记录时间和固定源码位置。
- NVIDIA 路径使用 CUDA 12 / cuDNN 9，须有本地驱动和配套依赖；不可用则回退 CPU。本机为 Intel 显卡，GPU 尚未实测。
- Windows 权限隔离及目标应用对 Unicode 输入的支持会影响兼容性。

[详细使用说明](docs/OFFLINE-USAGE.zh-CN.md) · [实际验证结果与待验收项目](docs/VERIFICATION.zh-CN.md)

## 防火墙出站阻止

交付目录内附 `block-outbound.ps1`。使用管理员 PowerShell 执行该脚本，或按使用说明在 Windows 防火墙中为本 EXE 建立出站阻止规则。规则绑定绝对 EXE 路径，移动后需要重新建立。

## 源码和构建

`VoiceSnapWin7/` 沿用原生 Win32 分支目录名，本次已升级为现代 Go 构建的 Windows 10/11 x64 离线版，不再承诺 Windows 7 支持。交付程序没有 Wails/WebView，也没有前端网络运行时。

`VoiceSnapGo/` 为旧版 Wails 源码，本次同步移除了应用自身的联网实现、历史记录、识别日志及 Windows 剪贴板输入，但未作为本次离线交付程序。请使用上面的原生程序。

构建时可联网获取官方开发材料；该流程没有编入应用：

```powershell
python scripts/prepare-build.py
# 将 .build-tools/w64devkit.7z.exe 解压至 .build-tools/
# 将 sherpa-cuda.tar.bz2、sensevoice.tar.bz2 分别解压至 .build-tools/sherpa-cuda、.build-tools/sensevoice
# 首次依赖准备（开发阶段）：设置 GOPATH 为本项目 .build-tools/gopath，运行 go -C VoiceSnapWin7 mod download
./scripts/build-offline.ps1
python -m unittest discover -s tests -v
```

构建脚本强制 GOPROXY=off 并检查无 Go 网络依赖；如果缓存未备齐会报错，不会在构建中自动下载。交付目录附文件 SHA-256 清单。

原版日志或 history.json 可能含旧数据。本版本不读写这些文件，不会替用户删除旧内容。内存释放和系统层限制详见使用说明。

MIT License。基于 VoiceSnap、sherpa-onnx、SenseVoice 和 malgo。
