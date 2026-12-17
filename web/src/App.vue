<script setup lang="ts">
import { computed, h, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  NConfigProvider, NGlobalStyle, NLayout, NLayoutSider, NLayoutHeader, NLayoutContent,
  NMenu, NButton, NAvatar, NDropdown, NMessageProvider, NDialogProvider,
  darkTheme, type MenuOption, type GlobalThemeOverrides,
} from 'naive-ui'
import { RouterLink, RouterView } from 'vue-router'
import { ServerOutline, GridOutline, TerminalOutline, ShieldCheckmarkOutline, SettingsOutline, ExtensionPuzzleOutline } from '@vicons/ionicons5'
import { NIcon } from 'naive-ui'
import { onEvent, connectEvents } from './api/ws'
import logoUrl from './assets/logo-64.png'
import UpdateNotice from './components/UpdateNotice.vue'

const route = useRoute()
const router = useRouter()
const online = ref<number | null>(null)
const offline = ref<number | null>(null)
const collapsed = ref(false)

// 主题:暗色画廊 —— 单色分层表面 + 单一牧绿强调 + 胶囊控件
const themeOverrides: GlobalThemeOverrides = {
  common: {
    primaryColor: '#eef1f5',
    primaryColorHover: '#ffffff',
    primaryColorPressed: '#d5dae2',
    primaryColorSuppl: '#ffffff',
    infoColor: '#a9b1bd',
    successColor: '#8b96a8',
    warningColor: '#e3c47f',
    errorColor: '#ef9d93',
    borderRadius: '10px',
    bodyColor: '#0a0b0d',
    cardColor: '#15181d',
    modalColor: '#15181d',
    popoverColor: '#1b1f25',
    inputColor: '#1b1f25',
    tableColor: '#101216',
    dividerColor: '#23272e',
    borderColor: '#2f343c',
    textColor1: '#eef1f5',
    textColor2: '#a4abb8',
    textColor3: '#676e7a',
    fontWeightStrong: '600',
  },
  Button: {
    textColorPrimary: '#0d100f',
    fontWeight: '600',
    borderRadiusMedium: '999px',
    borderRadiusSmall: '999px',
    borderRadiusTiny: '999px',
    borderRadiusLarge: '999px',
  },
  Menu: {
    borderRadius: '10px',
    itemColorActive: 'rgba(238, 241, 245, 0.08)',
    itemColorHover: 'rgba(255, 255, 255, 0.04)',
    itemTextColorActive: '#ffffff',
    itemTextColorActiveHover: '#ffffff',
    itemIconColorActive: '#ffffff',
    itemTextColorChildActive: '#ffffff',
    itemIconColorChildActive: '#ffffff',
  },
  Tag: { borderRadius: '999px' },
  Input: { borderRadius: '10px' },
  Card: { borderRadius: '14px' },
  Dialog: { borderRadius: '16px' },
}

function renderIcon(icon: any) {
  return () => h(NIcon, { size: 18 }, { default: () => h(icon) })
}

// 主菜单:高频操作置顶;管理类(审计/MCP/系统)沉到侧边栏底部
const mainMenuOptions = computed<MenuOption[]>(() => [
  {
    label: () => h(RouterLink, { to: '/nodes' }, { default: () => '节点列表' }),
    key: 'nodes', icon: renderIcon(ServerOutline),
  },
  {
    label: () => h(RouterLink, { to: '/apps' }, { default: () => '应用中心' }),
    key: 'apps', icon: renderIcon(GridOutline),
  },
  {
    label: () => h(RouterLink, { to: '/commands' }, { default: () => '指令中心' }),
    key: 'commands', icon: renderIcon(TerminalOutline),
  },
])

const adminMenuOptions = computed<MenuOption[]>(() => [
  {
    label: () => h(RouterLink, { to: '/audit' }, { default: () => '操作审计' }),
    key: 'audit', icon: renderIcon(ShieldCheckmarkOutline),
  },
  {
    label: () => h(RouterLink, { to: '/mcp' }, { default: () => 'MCP Keys' }),
    key: 'mcp', icon: renderIcon(ExtensionPuzzleOutline),
  },
  {
    label: () => h(RouterLink, { to: '/system' }, { default: () => '系统' }),
    key: 'system', icon: renderIcon(SettingsOutline),
  },
])

const activeMenu = computed(() => {
  if (route.path.startsWith('/apps')) return 'apps'
  if (route.path.startsWith('/commands')) return 'commands'
  if (route.path.startsWith('/audit')) return 'audit'
  if (route.path.startsWith('/mcp')) return 'mcp'
  if (route.path.startsWith('/system')) return 'system'
  return 'nodes'
})

const isLogin = computed(() => route.path === '/login')

async function logout() {
  await fetch('/api/v1/auth/logout', { method: 'POST', credentials: 'same-origin' })
  localStorage.removeItem('herd_auth_ok')
  router.push('/login')
}

const userMenu = [{ label: '退出登录', key: 'logout' }]

// 顶栏统计：进入受保护页时拉取 + 事件驱动刷新
async function refreshStats() {
  try {
    const resp = await fetch('/api/v1/nodes?page=1&page_size=1', { credentials: 'same-origin' })
    if (!resp.ok) return
    online.value = Number(resp.headers.get('X-Total-Online') ?? 0)
    offline.value = Number(resp.headers.get('X-Total-Offline') ?? 0)
  } catch { /* 离线容忍 */ }
}

if (!isLogin.value) {
  connectEvents()
  refreshStats()
  onEvent((ev) => {
    if (ev.topic === 'node.status') refreshStats()
  })
}
</script>

<template>
  <n-config-provider v-if="isLogin" :theme="darkTheme" :theme-overrides="themeOverrides">
    <n-global-style />
    <n-message-provider>
      <router-view />
    </n-message-provider>
  </n-config-provider>

  <n-config-provider v-else :theme="darkTheme" :theme-overrides="themeOverrides">
    <n-global-style />
    <n-message-provider>
      <n-dialog-provider>
        <n-layout style="height: 100vh" has-sider>
          <n-layout-sider
            bordered collapse-mode="width" :collapsed-width="64" :width="208"
            :collapsed="collapsed" show-trigger @collapse="collapsed = true" @expand="collapsed = false"
          >
            <div class="brand">
              <img class="brand-mark" :src="logoUrl" alt="牧云" />
              <transition name="fade">
                <div v-if="!collapsed" class="brand-text">
                  <div class="brand-name">牧云</div>
                  <div class="brand-en mono">MoonShepherd</div>
                </div>
              </transition>
            </div>
            <n-menu :collapsed="collapsed" :collapsed-width="64" :options="mainMenuOptions" :value="activeMenu" />

            <!-- 管理类菜单沉底:与 herding 脚注贴底对齐 -->
            <div class="sider-admin">
              <n-menu :collapsed="collapsed" :collapsed-width="64" :options="adminMenuOptions" :value="activeMenu" />
            </div>

            <div v-if="!collapsed" class="sider-foot mono">
              <span class="foot-dot"></span> herding
            </div>
          </n-layout-sider>

          <n-layout>
            <n-layout-header bordered style="height:54px; display:flex; align-items:center; justify-content:space-between; padding:0 24px;">
              <div class="stat-row">
                <div v-if="online !== null" class="stat-chip online">
                  <span class="stat-dot pulse"></span>{{ online }} 在线
                </div>
                <div v-if="offline !== null && offline > 0" class="stat-chip offline">
                  <span class="stat-dot"></span>{{ offline }} 离线
                </div>
              </div>
              <update-notice />
              <n-dropdown :options="userMenu" @select="logout">
                <n-button quaternary size="small" style="gap:9px; padding:0 10px;">
                  <n-avatar round :size="26" style="background:linear-gradient(135deg,#f4f6f9,#a7aebc); color:#0a0b0d; font-weight:700">M</n-avatar>
                  <span style="font-size:13px">admin</span>
                </n-button>
              </n-dropdown>
            </n-layout-header>
            <n-layout-content style="height:calc(100vh - 52px); overflow:auto; position:relative">
              <div class="starfield" aria-hidden="true"></div>
              <router-view v-slot="{ Component }">
                <!-- 节点详情页保活:Web 终端会话绑定组件实例(切走即卸载=主动关闭会话),
                     缓存后切页再回终端原样恢复,事件订阅持续在线、离开期间输出不丢 -->
                <keep-alive :include="['NodeDetail']" :max="4">
                  <component :is="Component" :key="route.fullPath" style="position:relative; z-index:1" />
                </keep-alive>
              </router-view>
            </n-layout-content>
          </n-layout>
        </n-layout>
      </n-dialog-provider>
    </n-message-provider>
  </n-config-provider>
</template>

<style scoped>
.brand {
  display: flex;
  align-items: center;
  gap: 11px;
  padding: 20px 20px 16px;
}
.brand-mark { width: 30px; height: 30px; }
.brand-name { font-weight: 800; font-size: 17px; letter-spacing: 1px; line-height: 1.2; }
.brand-en {
  font-size: 10.5px;
  color: #676e7a;
  letter-spacing: 1.4px;
  text-transform: uppercase;
}
.sider-foot {
  position: absolute;
  bottom: 14px; left: 0; right: 0;
  text-align: center;
  font-size: 10.5px;
  color: #4a505c;
  letter-spacing: 1px;
  display: flex; align-items: center; justify-content: center; gap: 6px;
}
.foot-dot {
  width: 6px; height: 6px; border-radius: 50%;
  background: #63d3a6; opacity: 0.55;
}

/* 管理类菜单沉底区块:操作审计/MCP Keys/系统,贴着 herding 脚注 */
.sider-admin {
  position: absolute;
  bottom: 40px; left: 0; right: 0;
  padding: 6px 0 4px;
  border-top: 1px solid rgba(238, 241, 245, 0.07);
}
.fade-enter-active, .fade-leave-active { transition: opacity 0.15s; }
.fade-enter-from, .fade-leave-to { opacity: 0; }

/* 顶栏统计徽章胶囊 */
.stat-row { display: flex; gap: 10px; align-items: center; }
.stat-chip {
  display: inline-flex; align-items: center; gap: 7px;
  font-size: 12.5px; font-weight: 600;
  padding: 4px 13px;
  border-radius: 99px;
  font-family: "JetBrains Mono", Consolas, monospace;
}
.stat-chip.online {
  color: #eef1f5;
  background: rgba(238, 241, 245, 0.07);
  border: 1px solid rgba(238, 241, 245, 0.2);
}
.stat-chip.offline {
  color: #e3c47f;
  background: rgba(227, 196, 127, 0.08);
  border: 1px solid rgba(227, 196, 127, 0.2);
}
.stat-dot {
  width: 7px; height: 7px; border-radius: 50%;
  background: #e3c47f;
}
.stat-chip.online .stat-dot {
  background: #63d3a6;
  box-shadow: 0 0 6px rgba(99, 211, 166, 0.6);
}
.pulse { animation: breathe 2.4s ease-in-out infinite; }
@keyframes breathe {
  0%, 100% { opacity: 0.55; }
  50% { opacity: 1; }
}
</style>
