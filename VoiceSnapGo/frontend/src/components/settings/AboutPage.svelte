<script lang="ts">
  import { Call } from '@wailsio/runtime'
  let version = $state('offline')
  Call.ByName('voicesnap/services.AppService.GetVersion').then((v: string) => { version = v }).catch(() => {})
</script>
<div style="padding:32px;line-height:1.8">
  <h1>VoiceSnap Offline</h1>
  <p>{version}</p>
  <p>使用本地 SenseVoice 模型。更新、模型下载和识别历史均已禁用。</p>
  <p>Windows 文字输入使用 SendInput Unicode，不访问系统剪贴板。</p>
</div>
