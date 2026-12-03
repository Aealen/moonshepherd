<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import {
  NCard, NSpace, NInput, NInputNumber, NButton, NModal, NForm, NFormItem, NSelect, NSwitch,
  NRadioGroup, NRadio, NDynamicTags, NAlert, useMessage,
} from 'naive-ui'
import { api, type AccessMode, type AccessSecurity, type AlertSettings, type AlertSettingsUpdate } from '../api'

const message = useMessage()
const info = ref<{ panel_version: string; node_total: number; node_online: number; command_total: number } | null>(null)
const alertLoading = ref(false)
const alertSaving = ref(false)
const alertTesting = ref(false)
const alertHasPassword = ref(false)
const alertPassword = ref('')
const clearAlertPassword = ref(false)
const recipientsText = ref('')
const alertSettings = reactive<AlertSettings>({
  enabled: false,
  smtp: { host: '', port: 587, security: 'starttls', username: '', from: '', recipients: [], has_password: false },
  rules: { cpu_threshold_pct: 85, mem_threshold_pct: 90, disk_threshold_pct: 90, consecutive_samples: 2, send_recovery: true },
})

const smtpSecurityOptions = [
  { label: 'STARTTLS', value: 'starttls' },
  { label: 'TLS（隐式）', value: 'tls' },
]

async function loadAlertSettings() {
  alertLoading.value = true
  try {
    const data = await api.get<AlertSettings>('/system/alert-settings')
    alertSettings.enabled = data.enabled
    Object.assign(alertSettings.smtp, data.smtp)
    Object.assign(alertSettings.rules, data.rules)
    alertHasPassword.value = data.smtp.has_password
    recipientsText.value = data.smtp.recipients.join(', ')
    alertPassword.value = ''
    clearAlertPassword.value = false
  } catch (e: any) { message.error(e.message) }
  finally { alertLoading.value = false }
}

function parseRecipients(value: string): string[] {
  return value.split(/[\s,;，；]+/).map((item) => item.trim()).filter(Boolean)
}

// ---------- 访问安全 ----------
const access = ref<AccessSecurity | null>(null)
const accessMode = ref<AccessMode>('require_tls')
const accessCIDRs = ref<string[]>([])
const accessLoading = ref(false)
const accessSaving = ref(false)
const showPlaintextConfirm = ref(false)
const plaintextConfirmText = ref('')
const accessOverridden = computed(() => access.value?.overridden ?? '')

const accessOptions: { value: AccessMode; label: string; desc: string }[] = [
  {
    value: 'require_tls',
    label: '强制加密',
    desc: '只接受 HTTPS 或可信反代转发的加密请求；明文来源一律拒绝（本机回环除外，便于 SSH 隧道救援）。',
  },
  {
    value: 'lan_plaintext',
    label: '仅内网明文',
    desc: '默认放行回环与私有网段，公网来源仍要求加密；可进一步指定允许的网段。适合没有证书的家庭/办公内网。',
  },
  {
    value: 'allow_plaintext',
    label: '完全明文',
    desc: '任何来源都可以明文访问。仅在完全可信、且明确知道风险的场景使用。',
  },
]

function modeLabel(mode?: AccessMode): string {
  return accessOptions.find((o) => o.value === mode)?.label ?? '—'
}

async function loadAccessSecurity() {
  accessLoading.value = true
  try {
    const data = await api.get<AccessSecurity>('/system/access-security')
    access.value = data
    accessMode.value = data.mode
    accessCIDRs.value = [...(data.plaintext_cidrs ?? [])]
  } catch (e: any) { message.error(e.message) }
  finally { accessLoading.value = false }
}

async function putAccessSecurity(confirm?: string) {
  accessSaving.value = true
  try {
    const resp = await api.put<{ needs_relogin?: boolean }>('/system/access-security', {
      mode: accessMode.value,
      plaintext_cidrs: accessCIDRs.value,
      ...(confirm ? { confirm } : {}),
    })
    message.success('访问安全设置已保存')
    if (resp?.needs_relogin) message.warning('已降级为明文访问，请重新登录（旧会话 Cookie 为加密来源专用）', { duration: 6000 })
    showPlaintextConfirm.value = false
    plaintextConfirmText.value = ''
    await loadAccessSecurity()
  } catch (e: any) { message.error(e.message) }
  finally { accessSaving.value = false }
}

function saveAccessSecurity() {
  if (accessMode.value === 'allow_plaintext') {
    plaintextConfirmText.value = ''
    showPlaintextConfirm.value = true
    return
  }
  void putAccessSecurity()
}

function confirmPlaintext() {
  if (plaintextConfirmText.value.trim() !== 'PLAINTEXT') {
    message.error('请输入 PLAINTEXT 确认')
    return
  }
  void putAccessSecurity('PLAINTEXT')
}

async function saveAlertSettings() {
  alertSaving.value = true
  const payload: AlertSettingsUpdate = {
    enabled: alertSettings.enabled,
    smtp: {
      host: alertSettings.smtp.host.trim(),
      port: alertSettings.smtp.port,
      security: alertSettings.smtp.security,
      username: alertSettings.smtp.username.trim(),
      from: alertSettings.smtp.from.trim(),
      recipients: parseRecipients(recipientsText.value),
      password: alertPassword.value,
      ...(clearAlertPassword.value ? { clear_password: true } : {}),
    },
    rules: { ...alertSettings.rules },
  }
  try {
    await api.put('/system/alert-settings', payload)
    message.success('告警设置已保存')
    alertPassword.value = ''
    clearAlertPassword.value = false
    await loadAlertSettings()
  } catch (e: any) { message.error(e.message) }
  finally { alertSaving.value = false }
}

async function sendTestEmail() {
  alertTesting.value = true
  try {
    await api.post('/system/alert-settings/test', {})
    message.success('测试邮件已发送')
  } catch (e: any) { message.error(e.message) }
  finally { alertTesting.value = false }
}

// 修改密码
const showPwd = ref(false)
const oldPwd = ref('')
const newPwd = ref('')
const newPwd2 = ref('')

async function load() {
  try {
    info.value = await api.get('/system/info')
  } catch (e: any) { message.error(e.message) }
}

async function changePassword() {
  if (newPwd.value.length < 10) {
    message.error('新密码最短 10 位')
    return
  }
  if (newPwd.value !== newPwd2.value) {
    message.error('两次输入不一致')
    return
  }
  try {
    await api.put('/auth/password', { old_password: oldPwd.value, new_password: newPwd.value })
    message.success('密码已修改；其他设备的会话已全部失效')
    showPwd.value = false
    oldPwd.value = newPwd.value = newPwd2.value = ''
  } catch (e: any) { message.error(e.message) }
}

onMounted(() => {
  load()
  loadAlertSettings()
  loadAccessSecurity()
})
</script>

<template>
  <div class="page">
    <div style="display:flex; align-items:flex-start; justify-content:space-between">
      <div>
        <div class="page-title">系统</div>
        <div class="page-sub">面板信息 · 账户安全 · <span style="color:#eef1f5">审计已独立成菜单</span></div>
      </div>
      <n-button size="small" @click="showPwd = true">修改密码</n-button>
    </div>

    <n-space :size="16" style="margin-bottom:18px">
      <n-card title="面板" size="small" style="width:240px">
        <div class="mono" style="font-size:18px; font-weight:700">{{ info?.panel_version ?? '…' }}</div>
        <div class="muted" style="font-size:12px; margin-top:4px">单二进制 · SQLite · 前端内嵌</div>
      </n-card>
      <n-card title="节点" size="small" style="width:240px">
        <div style="font-size:18px; font-weight:700">
          {{ info?.node_online ?? 0 }} <span class="muted" style="font-size:13px; font-weight:400">/ {{ info?.node_total ?? 0 }} 在线</span>
        </div>
      </n-card>
      <n-card title="累计指令" size="small" style="width:240px">
        <div style="font-size:18px; font-weight:700">{{ info?.command_total ?? 0 }}</div>
        <div class="muted" style="font-size:12px">审计不可删除（docs/05 §3.3）</div>
      </n-card>
    </n-space>

    <n-card title="邮件告警" size="small" :loading="alertLoading" style="margin-bottom:16px">
      <template #header-extra>
        <n-switch v-model:value="alertSettings.enabled" size="small" />
      </template>
      <div class="muted" style="font-size:12px; margin:-4px 0 16px">
        {{ alertSettings.enabled ? '告警已启用，达到连续阈值后将发送邮件。' : '告警已停用。配置可先保存，启用后开始监测。' }}
      </div>
      <n-form label-placement="top" :show-feedback="false">
        <div style="display:grid; grid-template-columns:repeat(auto-fit, minmax(220px, 1fr)); gap:0 16px">
          <n-form-item label="SMTP 主机"><n-input v-model:value="alertSettings.smtp.host" placeholder="smtp.example.com" /></n-form-item>
          <n-form-item label="端口"><n-input-number v-model:value="alertSettings.smtp.port" :min="1" :max="65535" style="width:100%" /></n-form-item>
          <n-form-item label="加密方式"><n-select v-model:value="alertSettings.smtp.security" :options="smtpSecurityOptions" /></n-form-item>
          <n-form-item label="SMTP 用户名"><n-input v-model:value="alertSettings.smtp.username" autocomplete="off" /></n-form-item>
          <n-form-item label="发件人地址"><n-input v-model:value="alertSettings.smtp.from" placeholder="alerts@example.com" /></n-form-item>
          <n-form-item label="收件人（逗号或空格分隔）"><n-input v-model:value="recipientsText" placeholder="ops@example.com, oncall@example.com" /></n-form-item>
        </div>
        <n-form-item label="SMTP 密码">
          <n-input v-model:value="alertPassword" type="password" show-password-on="click" autocomplete="new-password"
            :placeholder="alertHasPassword ? '已配置密码；留空保持不变' : '未配置密码'" />
        </n-form-item>
        <n-space align="center" style="margin:-4px 0 12px">
          <n-button v-if="alertHasPassword" size="tiny" quaternary type="error" @click="clearAlertPassword = !clearAlertPassword">
            {{ clearAlertPassword ? '取消清除密码' : '清除已保存密码' }}
          </n-button>
          <span v-if="clearAlertPassword" class="muted" style="font-size:12px">保存时将移除 SMTP 密码</span>
          <span v-else-if="alertHasPassword" class="muted" style="font-size:12px">密码不会回显；输入新密码可替换</span>
        </n-space>
      </n-form>

      <div style="border-top:1px solid #333340; padding-top:14px; margin-top:4px">
        <div style="font-weight:600; margin-bottom:8px">全局阈值</div>
        <n-space :size="16" wrap>
          <n-form-item label="CPU (%)" :show-feedback="false"><n-input-number v-model:value="alertSettings.rules.cpu_threshold_pct" :min="1" :max="100" /></n-form-item>
          <n-form-item label="内存 (%)" :show-feedback="false"><n-input-number v-model:value="alertSettings.rules.mem_threshold_pct" :min="1" :max="100" /></n-form-item>
          <n-form-item label="磁盘 (%)" :show-feedback="false"><n-input-number v-model:value="alertSettings.rules.disk_threshold_pct" :min="1" :max="100" /></n-form-item>
          <n-form-item label="连续采样次数" :show-feedback="false"><n-input-number v-model:value="alertSettings.rules.consecutive_samples" :min="1" :max="100" /></n-form-item>
        </n-space>
        <n-space align="center" justify="space-between" style="margin-top:4px">
          <div>
            <n-switch v-model:value="alertSettings.rules.send_recovery" size="small" />
            <span style="margin-left:8px">恢复时发送通知</span>
          </div>
          <n-space>
            <n-button size="small" :loading="alertTesting" @click="sendTestEmail">发送测试邮件</n-button>
            <n-button size="small" type="primary" :loading="alertSaving" @click="saveAlertSettings">保存告警设置</n-button>
          </n-space>
        </n-space>
      </div>
    </n-card>

    <n-card title="访问安全" size="small" :loading="accessLoading" style="margin-bottom:16px">
      <div class="muted" style="font-size:12px; margin:-4px 0 14px">
        控制面板是否接受明文 HTTP/WS 访问。本开关<strong>不启用 HTTPS</strong>——需要加密时请使用
        <code>--tls-cert/--tls-key</code> 或前置反代（反代需 <code>--trust-proxy</code>）。
      </div>

      <n-alert v-if="accessOverridden" type="warning" :bordered="false" style="margin-bottom:14px">
        当前模式被启动参数覆盖（{{ accessOverridden === 'cli' ? '--access-mode' : '--dev' }}），
        页面保存的设置不会生效，修改启动参数后重启面板才可调整。
      </n-alert>

      <n-radio-group v-model:value="accessMode" :disabled="!!accessOverridden">
        <n-space vertical :size="10" style="width:100%">
          <div v-for="opt in accessOptions" :key="opt.value" class="access-option"
            :class="{ active: accessMode === opt.value }">
            <n-radio :value="opt.value">
              <span style="font-weight:600">{{ opt.label }}</span>
              <span v-if="opt.value === 'require_tls'" class="muted" style="font-size:12px; margin-left:6px">默认 · 生产推荐</span>
              <span v-if="opt.value === 'allow_plaintext'" class="risk-tag">不推荐</span>
            </n-radio>
            <div class="muted" style="font-size:12px; margin-top:4px; padding-left:24px">{{ opt.desc }}</div>
          </div>
        </n-space>
      </n-radio-group>

      <div v-if="accessMode !== 'require_tls'" style="margin-top:16px">
        <div style="font-weight:600; margin-bottom:4px">允许明文的网段</div>
        <div class="muted" style="font-size:12px; margin-bottom:8px">
          留空 = 使用该档位默认范围（{{ accessMode === 'lan_plaintext' ? '回环 + 私有网段 10/8、172.16/12、192.168/16' : '任意来源' }}）。
          填写后只放行这些网段，其余仍需 HTTPS。回环（本机）始终放行以便救援。
        </div>
        <n-dynamic-tags v-model:value="accessCIDRs" :disabled="!!accessOverridden"
          :input-props="{ placeholder: '例如 192.168.1.0/24，回车添加' }" />
      </div>

      <div class="muted" style="font-size:12px; margin-top:12px">
        生效模式：<strong>{{ modeLabel(access?.effective_mode) }}</strong> ·
        当前连接：{{ access?.secure_request ? '已加密（HTTPS/WSS）' : '明文' }} ·
        明文{{ access?.plaintext_allowed ? '允许' : '被拒绝' }}
      </div>

      <n-space justify="end" style="margin-top:14px">
        <n-button size="small" :loading="accessLoading" @click="loadAccessSecurity">刷新</n-button>
        <n-button size="small" type="primary" :loading="accessSaving" :disabled="!!accessOverridden"
          @click="saveAccessSecurity">保存访问设置</n-button>
      </n-space>
    </n-card>

    <!-- 降级为完全明文的二次确认 -->
    <n-modal v-model:show="showPlaintextConfirm" preset="dialog" title="确认开放完全明文访问"
      positive-text="确认开放" negative-text="取消" @positive-click="confirmPlaintext">
      <div style="font-size:13px; line-height:1.9">
        <div>开启后<strong>任何来源</strong>都可以用明文 HTTP 访问面板，以下内容会在网络上裸奔：</div>
        <ul style="margin:8px 0 8px 18px; padding:0">
          <li>登录口令与会话 Cookie</li>
          <li>终端输入输出、文件内容</li>
          <li>SMTP 密码等系统配置</li>
        </ul>
        <div class="muted" style="font-size:12px">同网段或路径上的设备可直接嗅探。建议只在内网临时使用，并尽快配置 TLS。</div>
        <div style="margin-top:12px">
          请输入 <code>PLAINTEXT</code> 继续：
          <n-input v-model:value="plaintextConfirmText" placeholder="PLAINTEXT" style="margin-top:6px" />
        </div>
      </div>
    </n-modal>

    <n-modal v-model:show="showPwd" preset="dialog" title="修改密码" positive-text="修改" negative-text="取消" @positive-click="changePassword">
      <n-form label-placement="top" style="margin-top:10px">
        <n-form-item label="原密码"><n-input v-model:value="oldPwd" type="password" show-password-on="click" /></n-form-item>
        <n-form-item label="新密码（≥10 位）"><n-input v-model:value="newPwd" type="password" show-password-on="click" /></n-form-item>
        <n-form-item label="重复新密码"><n-input v-model:value="newPwd2" type="password" show-password-on="click" /></n-form-item>
      </n-form>
      <div class="muted" style="font-size:12px">修改成功后其他设备的会话将全部失效</div>
    </n-modal>

  </div>
</template>

<style scoped>
.access-option {
  border: 1px solid var(--line);
  border-radius: 8px;
  padding: 10px 12px;
  transition: border-color 0.15s, background 0.15s;
}
.access-option:hover { background: var(--bg-3); }
.access-option.active { border-color: var(--line-strong); background: var(--bg-3); }
.risk-tag {
  margin-left: 8px;
  font-size: 11px;
  color: var(--gold);
  border: 1px solid rgba(227, 196, 127, 0.4);
  border-radius: 4px;
  padding: 0 5px;
}
</style>
