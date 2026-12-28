# 便携自解压包

输出文件：`dist/VoiceSnap-Offline-Portable-x64.exe`。

把这个 EXE 复制到另一台 Windows 10/11 64 位电脑，双击选择解压位置，然后运行解压出来的 `VoiceSnap-Offline/voicesnap-offline.exe`。目标电脑不需要安装 Go、Python 或 7-Zip。以后直接启动解压后的主程序，保留整个文件夹。

自解压包包含现有主程序、两个本地 SenseVoice 模型、ONNX/sherpa 运行库、同版本的 Microsoft x64 C++ 基础运行库、使用说明、验证报告、文件校验清单及防火墙规则脚本。不会携带当前用户的 config.json、日志或识别历史。解压本身不启动应用、不修改注册表或防火墙。

手动转写默认保存在当前 Windows 用户的 `%LOCALAPPDATA%\VoiceSnap\Daily`，不保存手动录音。右键托盘可关闭“保存手动输入记录”。独立的“后台持续记录”默认关闭，开启后将音频暂存到同级 Pending 目录，转写到 Background 目录。更换程序目录后请重新确认开关。

CPU 推理已使用新目录中的随包文件测试。NVIDIA 加速仍要求目标电脑具备驱动与 CUDA 12/cuDNN 9，包内不包含这些大型 GPU 配套依赖。未在另一台实体电脑上测试，其他目标应用的兼容性限制仍以原验证报告为准。

2.5 默认开启自动会议记录。启动后本地缓冲约一分钟的麦克风和默认播放设备声音，持续播放触发保存。右键托盘可关闭。只想测试导入时，可在全新解压目录的程序旁预先创建 `config.json`，内容为 `{"AutoMeeting":false}`。包内不包含会议材料、公司接口、内网开发任务书或开发工具。需要二次开发时请交接包含根目录 `AGENTS.md` 的源码。

## 重现打包与验证

```powershell
./scripts/package-portable.ps1
python scripts/verify-portable.py
```

打包脚本先按原发行版 SHA-256 清单核验并复制文件，排除个人数据，再加入经 Microsoft 签名验证的基础运行库。生成标准 7-Zip GUI 自解压 EXE，执行压缩包完整性检查，生成外部 `.sha256` 校验文件。

验证脚本实际执行该 EXE 到全新目录，核对解压后每个文件的 SHA-256、检查没有配置和日志，再从新目录执行本地语音识别。验证结果写入 `dist/VoiceSnap-Offline-Portable-x64.verification.json`。

基础运行库采用应用目录内的本地部署方式，相关机制见 [Microsoft 部署说明](https://learn.microsoft.com/en-us/cpp/windows/choosing-a-deployment-method?view=msvc-170)。
