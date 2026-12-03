// 开发环境 mock 插件:拦截 /api/v1 返回仿真牧场数据(仅 vite dev,不进构建产物)。
// 用途:本地审美走查——节点/应用/指令/审计全链路有料可看。
// 启用:vite.config.ts 里 plugins 挂 mockPlugin();不挂即完全关闭。
import { randomUUID } from 'node:crypto'

// ---------- 数据工厂(模块级单例,进程存活期间状态自洽) ----------

const now = () => Math.floor(Date.now() / 1000)
const start = now()

function mkNode(id, name, hostname, os, osVer, arch, status, enabled = true) {
  return {
    id, name, hostname, os_name: os, os_version: osVer, os_arch: arch,
    agent_version: 'main-d70fa47', proto_version: '1.0',
    status, enabled, last_seen: now() - (status === 'online' ? 8 : 3600 * 5),
    tags: id === 'n_light' ? ['home', 'nas'] : id === 'n_aliyun' ? ['cloud', 'web'] : ['office'],
    capabilities: status === 'online' ? ['probe', 'exec', 'pty', 'docker'] : ['probe', 'exec'],
    created_at: start - 86400 * 30,
  }
}

const nodes = [
  mkNode('n_light', '灯塔·Light-Tower', 'Light-Tower', 'Slackware', '14.2', 'amd64', 'online'),
  mkNode('n_aliyun', '阿里云·杭州/web-01', 'iZbp1dbljj5cgoshjm7xdjZ', 'Alibaba Cloud Linux', '3', 'amd64', 'online'),
  mkNode('n_office', '办公室演示机', 'DESKTOP-DEMO01', 'Ubuntu', '24.04', 'amd64', 'offline'),
]
// 演示待升级态:灯塔版本落后于面板 main-d70fa47
nodes[0].agent_version = 'main-9c1e2ab'

// 心跳历史:在线节点 60 个点,cpu/mem 有波形
function mkMetrics(nodeID, base) {
  return Array.from({ length: 60 }, (_, i) => ({
    node_id: nodeID, ts: now() - (59 - i) * 30,
    cpu: Math.max(1, Math.min(97, base + Math.round(28 * Math.sin(i / 5) + (i * 13) % 17))),
    mem_used: 3800 + (i * 37) % 900, mem_total: 8192,
    disk_used: 210 + (i % 3), disk_total: 500,
    disks: [
      { path: '/', used_gb: 210 + (i % 3), total_gb: 500, used_bytes: (210 + (i % 3)) * 1_000_000_000, total_bytes: 500_000_000_000 },
      { path: '/mnt/data', used_gb: 48 + (i % 5), total_gb: 200, used_bytes: (48 + (i % 5)) * 1_000_000_000, total_bytes: 200_000_000_000 },
    ],
    net_rx: 120 + (i * 29) % 800, net_tx: 60 + (i * 17) % 400, load1: 0.4 + (i % 9) / 10,
  }))
}
const metrics = [...mkMetrics('n_light', 22), ...mkMetrics('n_aliyun', 48)]

const mockAlertSettings = {
  enabled: false,
  smtp: { host: '', port: 587, security: 'starttls', username: '', from: '', recipients: [], has_password: false },
  rules: { cpu_threshold_pct: 85, mem_threshold_pct: 90, disk_threshold_pct: 90, consecutive_samples: 2, send_recovery: true },
}
let mockSmtpPassword = ''
const mockNodeAlertOverrides = new Map()
const alertThresholdKeys = ['cpu_threshold_pct', 'mem_threshold_pct', 'disk_threshold_pct']

// 访问安全(mock:内存态,重启 vite 恢复默认)
const mockAccessSecurity = { mode: 'require_tls', plaintext_cidrs: [] }

// 应用:两节点共 9 个
const apps = [
  { id: 1, node_id: 'n_light', node_name: '灯塔·Light-Tower', probe_name: 'docker', app_name: 'Gitea', app_type: 'docker', version: 'gitea/gitea:1.22', status: 'running', detail: { image: 'gitea/gitea:latest', ports: [{ ip: '0.0.0.0', public: 7111, private: 3000, type: 'tcp' }], id: 'a1f4c9e2b7', run_mode: 'compose', compose_project: 'gitea', compose_service: 'gitea', compose_project_working_dir: '/opt/gitea', compose_project_config_files: '/opt/gitea/docker-compose.yml', entrypoint: ['/usr/bin/entrypoint'], cmd: ['/usr/local/bin/gitea', 'web'], restart: 'unless-stopped', env: ['GITEA__database__DB_TYPE=sqlite3', 'GITEA__server__ROOT_URL=https://git.example.com', 'USER_UID=1000'] }, detected_at: now() - 60 },
  { id: 2, node_id: 'n_light', node_name: '灯塔·Light-Tower', probe_name: 'docker', app_name: 'qbittorrent', app_type: 'docker', version: 'superng6/qbittorrentee', status: 'running', detail: { image: 'superng6/qbittorrentee', name: 'qbittorrent', id: 'b7e2d1c8a9', ports: [{ ip: '0.0.0.0', public: 8088, private: 8080, type: 'tcp' }], run_mode: 'run', entrypoint: ['/sbin/tini', '--'], cmd: ['/qbittorrent'], restart: 'always', env: ['PATH=/usr/local/sbin:/usr/local/bin', 'TZ=Asia/Shanghai', 'WEBUI_PORT=8080'], user_env: ['TZ=Asia/Shanghai', 'WEBUI_PORT=8080'], hostname: 'qbt-nas', mounts: [{ source: '/mnt/user/appdata/qbittorrent', dest: '/config', mode: 'rw', rw: true }, { source: '/mnt/user/downloads', dest: '/downloads', mode: 'rw', rw: true }], memory: 2147483648, nano_cpus: 1500000000, privileged: false, cap_add: ['NET_ADMIN'], labels: { 'org.opencontainers.image.title': 'qBittorrentEE' } }, detected_at: now() - 60 },
  { id: 3, node_id: 'n_light', node_name: '灯塔·Light-Tower', probe_name: 'docker', app_name: 'FRPC', app_type: 'docker', version: 'stilleshan/frpc', status: 'stopped', detail: { image: 'docker.xuanyuan.me/stilleshan/frpc' }, detected_at: now() - 60 },
  { id: 4, node_id: 'n_light', node_name: '灯塔·Light-Tower', probe_name: 'nginx', app_name: 'nginx', app_type: 'nginx', version: '1.24.0', status: 'running', detail: { conf_files: ['nginx.conf', 'conf.d'], conf_dir: '/etc/nginx', config_candidates: [{ path: '/etc/nginx/nginx.conf', source: 'nginx -T', main: true }, { path: '/etc/nginx/conf.d/default.conf', source: 'nginx -T' }] }, detected_at: now() - 60 },
  { id: 5, node_id: 'n_aliyun', node_name: '阿里云·杭州/web-01', probe_name: 'docker', app_name: 'MoonShepherd', app_type: 'docker', version: 'ghcr.io/aealen/moonshepherd:latest', status: 'running', detail: { image: 'ghcr.io/aealen/moonshepherd:latest', ports: [{ ip: '0.0.0.0', public: 8080, private: 8080, type: 'tcp' }], run_mode: 'run', entrypoint: ['/herd'], cmd: ['--data', '/data'], restart: 'always' }, detected_at: now() - 45 },
  { id: 6, node_id: 'n_aliyun', node_name: '阿里云·杭州/web-01', probe_name: 'docker', app_name: 'caddy', app_type: 'caddy', version: '2.8.4', status: 'running', detail: { config_candidates: [{ path: '/etc/caddy/Caddyfile', source: 'caddy adapt', main: true }] }, detected_at: now() - 45 },
  { id: 7, node_id: 'n_aliyun', node_name: '阿里云·杭州/web-01', probe_name: 'systemd', app_name: 'sshd', app_type: 'systemd', version: '', status: 'running', detail: { description: 'OpenBSD Secure Shell server' }, detected_at: now() - 45 },
  { id: 8, node_id: 'n_aliyun', node_name: '阿里云·杭州/web-01', probe_name: 'systemd', app_name: 'caddy', app_type: 'systemd', version: '', status: 'running', detail: { description: 'Caddy web server' }, detected_at: now() - 45 },
]

// 指令:状态全谱
// 面板版本(模拟自更新后翻转)
let mockPanelVersion = 'main-d70fa47'
const cmdTypes = ['exec', 'docker.op', 'probe', 'config.apply']
const commands = Array.from({ length: 14 }, (_, i) => {
  const n = nodes[i % 2]
  const type = cmdTypes[i % 4]
  const statuses = ['success', 'success', 'success', 'failed', 'running', 'pending', 'lost']
  const status = statuses[i % 7]
  return {
    command_id: `c_mock${String(i).padStart(4, '0')}`,
    node_id: n.id, node_name: n.name,
    type, status,
    payload: type === 'exec' ? { cmd: ['df -h /', 'docker ps --format "{{.Names}}"', 'uptime && free -m', 'tail -n 50 /var/log/syslog'][i % 4] }
      : type === 'docker.op' ? { op: ['restart', 'logs', 'pull', 'stop'][i % 4], container: apps[i % 3].app_name, tail_lines: 200 }
      : type === 'probe' ? { probe_names: [] }
      : { app_type: 'nginx', target_path: '/etc/nginx/conf.d/mock.conf' },
    timeout_s: 120,
    created_at: now() - i * 620,
    result: status === 'success' ? { status: 'success', exit_code: 0, stdout: `total 4.0K\ndrwxr-xr-x 1 root root 4096 Oct 26 23:00 .\n(模拟输出 ${i})` }
      : status === 'failed' ? { status: 'failed', exit_code: 1, stderr: 'exit status 1: no such container', error: '执行失败' }
      : undefined,
    created_by: 'admin',
  }
})

const auditLogs = Array.from({ length: 22 }, (_, i) => ({
  id: 100 - i, user_id: 1, username: 'admin',
  action: ['auth.login', 'command.create', 'session.open', 'session.input', 'config.apply', 'node.update'][i % 6],
  target: nodes[i % 2].id,
  detail: ['{}', '{"type":"docker.op"}', '{"session_id":"t_mock01"}', '{"cmd":"docker ps"}', '{"target":"/etc/caddy/Caddyfile"}', '{"name":"阿里云·杭州/web-01"}'][i % 6],
  ip: '10.20.40.14',
  created_at: now() - i * 900,
}))

// ---------- 简易路由 ----------

function json(data, status = 200, headers = {}) {
  return { status, headers: { 'Content-Type': 'application/json', ...headers }, body: JSON.stringify(data) }
}
function page(data, p = 1, ps = 20, total = data.length) {
  return json({ data: data.slice((p - 1) * ps, p * ps), page: p, page_size: ps, total })
}

export function mockPlugin() {
  return {
    name: 'herd-mock-api',
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const url = (req.url || '').split('?')[0]
        if (!url.startsWith('/api/v1/')) return next()
        const q = new URLSearchParams((req.url || '').split('?')[1] || '')
        const send = (r) => { res.statusCode = r.status; Object.entries(r.headers).forEach(([k, v]) => res.setHeader(k, v)); res.end(r.body) }

        // 免登录(开发走查)
        if (url === '/api/v1/auth/login' && req.method === 'POST') {
          return send(json({ username: 'admin', role: 'admin', expires_at: now() + 43200 }, 200, { 'Set-Cookie': 'herd_session=mock; Path=/' }))
        }
        if (url === '/api/v1/auth/me') return send(json({ username: 'admin', role: 'admin' }))

        if (url === '/api/v1/nodes' && req.method === 'GET') {
          const st = q.get('status')
          let list = nodes
          if (st) list = list.filter((n) => n.status === st)
          const body = page(list, Number(q.get('page') ?? 1), Number(q.get('page_size') ?? 20), list.length)
          // 与真面板对齐:列表响应带在线/离线统计头(顶栏 App.vue 读取)
          const onlineCount = nodes.filter((n) => n.status === 'online').length
          return send({ ...body, headers: { ...body.headers, 'X-Total-Online': String(onlineCount), 'X-Total-Offline': String(nodes.length - onlineCount) } })
        }
        const mNode = url.match(/^\/api\/v1\/nodes\/(n_\w+)$/)
        if (mNode && req.method === 'GET') {
          const n = nodes.find((x) => x.id === mNode[1])
          if (!n) return send(json({ error: { code: 'not_found', message: '节点不存在' } }, 404))
          const latest = [...metrics].reverse().find((m) => m.node_id === n.id)
          return send(json({ node: n, latest_metric: latest ?? null }))
        }
        if (mNode && req.method === 'PATCH') {
          let body = ''
          req.on('data', (c) => (body += c))
          req.on('end', () => {
            const n = nodes.find((x) => x.id === mNode[1])
            if (n) { try { const p = JSON.parse(body); if (p.name) n.name = p.name; if (p.tags) n.tags = p.tags } catch { /* noop */ } }
            send(json({ ok: true }))
          })
          return
        }
        if (url === '/api/v1/nodes/registration-tokens' && req.method === 'POST') {
          return send(json({ id: 9, token: 'rt_mock' + randomUUID().replaceAll('-', '').slice(0, 40), expires_at: now() + 86400, note: q.get('note') ?? '' }, 201))
        }

        if (url === '/api/v1/apps') {
          const fNode = q.get('node_id')
          return send(page(fNode ? apps.filter((a) => a.node_id === fNode) : apps, Number(q.get('page') ?? 1), Number(q.get('page_size') ?? 20)))
        }
        const mApps = url.match(/^\/api\/v1\/nodes\/(n_\w+)\/apps$/)
        if (mApps) return send(json({ data: apps.filter((a) => a.node_id === mApps[1]) }))

        if (url === '/api/v1/commands') {
          const fNode = q.get('node_id')
          const fParent = q.get('parent')
          let list = commands
          if (fParent) list = list.filter((c) => c.parent_id === fParent)
          else if (fNode) list = list.filter((c) => c.node_id === fNode)
          return send(page(list, Number(q.get('page') ?? 1), Number(q.get('page_size') ?? 20)))
        }
        // 批量下发:在线节点造 running 子指令(8s 后模拟执行完成),离线跳过
        if (url === '/api/v1/commands/batch' && req.method === 'POST') {
          let raw = ''
          req.on('data', (c) => { raw += c })
          req.on('end', () => {
            let nodeIds = []
            try { nodeIds = JSON.parse(raw).node_ids ?? [] } catch { /* 空体 */ }
            const batchID = 'c_b' + randomUUID().replaceAll('-', '').slice(0, 12)
            const created = []
            const skipped = []
            for (const id of nodeIds) {
              const n = nodes.find((x) => x.id === id)
              if (!n || n.status !== 'online') {
                skipped.push({ node_id: id, reason: n ? '节点离线，交互式命令拒绝创建（probe/config.apply 可排队）' : '节点不存在' })
                continue
              }
              const cmd = {
                command_id: 'c_b' + randomUUID().replaceAll('-', '').slice(0, 10),
                node_id: id, parent_id: batchID, type: 'exec', status: 'running',
                payload: JSON.parse(raw).payload ?? {}, timeout_s: 120,
                created_by: 'admin', created_at: now(),
              }
              commands.unshift(cmd)
              created.push({ command_id: cmd.command_id, node_id: id, status: cmd.status })
            }
            setTimeout(() => {
              for (const c of commands) if (c.parent_id === batchID) { c.status = 'success'; c.exit_code = 0 }
            }, 8000)
            return send(json({ batch_id: batchID, created, skipped }))
          })
          return
        }
        // 批量组状态统计
        const mBatchStats = url.match(/^\/api\/v1\/commands\/batch\/(c_\w+)\/stats$/)
        if (mBatchStats && req.method === 'GET') {
          const stats = {}
          for (const c of commands) if (c.parent_id === mBatchStats[1]) stats[c.status] = (stats[c.status] ?? 0) + 1
          return send(json(stats))
        }
        const mCmdRetry = url.match(/^\/api\/v1\/commands\/(c_\w+)\/retry$/)
        if (mCmdRetry && req.method === 'POST') return send(json({ command_id: 'c_mock' + randomUUID().slice(0, 8) }))

        if (url === '/api/v1/audit-logs') return send(page(auditLogs, Number(q.get('page') ?? 1), Number(q.get('page_size') ?? 20)))
        if (url === '/api/v1/system/info') return send(json({ panel_version: mockPanelVersion, go_version: 'go1.27', os: 'windows', arch: 'amd64', data_dir: './data-dev', node_count: nodes.length, online_count: 2, app_count: apps.length, uptime_s: now() - start }))
        if (url === '/api/v1/system/access-security' && req.method === 'GET') {
          const secure = req.socket?.encrypted === true
          return send(json({ ...mockAccessSecurity, plaintext_cidrs: [...mockAccessSecurity.plaintext_cidrs], effective_mode: mockAccessSecurity.mode, overridden: '', secure_request: secure, plaintext_allowed: secure || mockAccessSecurity.mode !== 'require_tls' }))
        }
        if (url === '/api/v1/system/access-security' && req.method === 'PUT') {
          let raw = ''
          req.on('data', (c) => { raw += c })
          req.on('end', () => {
            try {
              const body = JSON.parse(raw || '{}')
              if (body.mode === 'allow_plaintext' && body.confirm !== 'PLAINTEXT') {
                return send(json({ error: { code: 'confirmation_required', message: '切换为完全明文需二次确认（输入 PLAINTEXT）' } }, 400))
              }
              mockAccessSecurity.mode = body.mode
              mockAccessSecurity.plaintext_cidrs = Array.isArray(body.plaintext_cidrs) ? body.plaintext_cidrs : []
              return send(json({ ok: true, mode: mockAccessSecurity.mode, effective_mode: mockAccessSecurity.mode, overridden: '', needs_relogin: false }))
            } catch {
              return send(json({ error: { code: 'invalid_json', message: '请求格式无效' } }, 400))
            }
          })
          return
        }
        if (url === '/api/v1/system/alert-settings' && req.method === 'GET') {
          return send(json({ ...mockAlertSettings, smtp: { ...mockAlertSettings.smtp, recipients: [...mockAlertSettings.smtp.recipients], has_password: !!mockSmtpPassword } }))
        }
        if (url === '/api/v1/system/alert-settings' && req.method === 'PUT') {
          let raw = ''
          req.on('data', (c) => { raw += c })
          req.on('end', () => {
            try {
              const body = JSON.parse(raw || '{}')
              mockAlertSettings.enabled = !!body.enabled
              mockAlertSettings.smtp = {
                host: body.smtp?.host ?? '',
                port: Number(body.smtp?.port ?? 587),
                security: body.smtp?.security === 'tls' ? 'tls' : 'starttls',
                username: body.smtp?.username ?? '',
                from: body.smtp?.from ?? '',
                recipients: Array.isArray(body.smtp?.recipients) ? body.smtp.recipients : [],
                has_password: !!mockSmtpPassword,
              }
              if (body.smtp?.clear_password) mockSmtpPassword = ''
              else if (typeof body.smtp?.password === 'string' && body.smtp.password !== '') mockSmtpPassword = body.smtp.password
              mockAlertSettings.smtp.has_password = !!mockSmtpPassword
              Object.assign(mockAlertSettings.rules, body.rules ?? {})
              return send(json({ ...mockAlertSettings, smtp: { ...mockAlertSettings.smtp, recipients: [...mockAlertSettings.smtp.recipients] } }))
            } catch {
              return send(json({ error: { code: 'invalid_json', message: '请求格式无效' } }, 400))
            }
          })
          return
        }
        if (url === '/api/v1/system/alert-settings/test' && req.method === 'POST') return send(json({ sent: true }))
        const mAlertOverrides = url.match(/^\/api\/v1\/nodes\/(n_\w+)\/alert-overrides$/)
        if (mAlertOverrides && req.method === 'GET') {
          const custom = mockNodeAlertOverrides.get(mAlertOverrides[1]) ?? { enabled: null, cpu_threshold_pct: null, mem_threshold_pct: null, disk_threshold_pct: null }
          const overrides = { enabled: custom.enabled ?? null, ...Object.fromEntries(alertThresholdKeys.map((key) => [key, custom[key] ?? null])) }
          const global = Object.fromEntries(alertThresholdKeys.map((key) => [key, mockAlertSettings.rules[key]]))
          const effective = Object.fromEntries(alertThresholdKeys.map((key) => [key, overrides[key] ?? global[key]]))
          return send(json({ overrides, effective, global, global_enabled: mockAlertSettings.enabled, effective_enabled: overrides.enabled ?? mockAlertSettings.enabled }))
        }
        if (mAlertOverrides && req.method === 'PUT') {
          let raw = ''
          req.on('data', (c) => { raw += c })
          req.on('end', () => {
            try {
              const body = JSON.parse(raw || '{}')
              const overrides = { enabled: body.enabled === null || body.enabled === undefined ? null : !!body.enabled, ...Object.fromEntries(alertThresholdKeys.map((key) => [key, body[key] === null || body[key] === undefined ? null : Number(body[key])])) }
              mockNodeAlertOverrides.set(mAlertOverrides[1], overrides)
              const global = Object.fromEntries(alertThresholdKeys.map((key) => [key, mockAlertSettings.rules[key]]))
              const effective = Object.fromEntries(alertThresholdKeys.map((key) => [key, overrides[key] ?? global[key]]))
              return send(json({ overrides, effective, global, global_enabled: mockAlertSettings.enabled, effective_enabled: overrides.enabled ?? mockAlertSettings.enabled }))
            } catch {
              return send(json({ error: { code: 'invalid_json', message: '请求格式无效' } }, 400))
            }
          })
          return
        }
        // 面板更新检查/执行(mock:execute 后 3s 翻转版本,模拟重启完成)
        if (url === '/api/v1/system/update-check') {
          return send(json({ current: mockPanelVersion, available: mockPanelVersion !== 'v0.1.1', latest: { version: 'v0.1.1', notes: 'v0.1.1\n\n- 指令中心批量下发:一键对多节点执行,批次视图聚合进度\n- 容器「更新镜像」:拉取最新镜像并按原配置重建\n- Web 终端重做:会话计时/全屏/速插命令条\n- Agent 形态收敛:systemd 服务与裸二进制\n- CI 双架构构建免 QEMU 模拟', url: 'https://github.com/Aealen/moonshepherd/releases/tag/v0.1.1', published_at: now() - 3600 }, mode: 'manual', arch: 'amd64' }))
        }
        if (url === '/api/v1/system/update-execute' && req.method === 'POST') {
          setTimeout(() => { mockPanelVersion = 'v0.1.1' }, 3000)
          return send(json({ updated: true }))
        }
        // MCP Keys 管理(docs/07;内存仿真)
        const mcpKeysMock = [
          { id: 1, name: 'claude-desktop', scopes: ['read', 'logs', 'container-ops'], node_scope: '{"mode":"custom","nodes":[{"id":"n_light"},{"id":"n_aliyun","apps":["MoonShepherd"]}]}', enabled: true, last_used: now() - 120, created_at: now() - 86400 * 3 },
          { id: 2, name: '测试机专用', scopes: ['read', 'exec', 'files'], node_scope: '{"mode":"custom","nodes":[{"id":"n_aliyun"}]}', enabled: true, last_used: now() - 3600, created_at: now() - 86400 },
          { id: 3, name: '巡检-只读', scopes: ['read'], node_scope: 'all', enabled: false, last_used: 0, created_at: now() - 86400 * 7 },
        ]
        if (url === '/api/v1/mcp/keys' && req.method === 'GET') return send(json({ data: mcpKeysMock }))
        if (url === '/api/v1/mcp/keys' && req.method === 'POST') {
          let body = ''
          req.on('data', (c) => (body += c))
          req.on('end', () => {
            const p = JSON.parse(body || '{}')
            mcpKeysMock.unshift({ id: Date.now(), name: p.name || 'new-key', scopes: p.scopes ?? [], node_scope: p.node_scope ?? 'all', enabled: true, last_used: 0, created_at: now() })
            send(json({ id: mcpKeysMock[0].id, name: mcpKeysMock[0].name, scopes: mcpKeysMock[0].scopes, node_scope: mcpKeysMock[0].node_scope, key: 'mcp_MockPlainTextOnce_' + randomUUID().replaceAll('-', '').slice(0, 24) }, 201, { 'Cache-Control': 'no-store' }))
          })
          return
        }
        const mMcpKey = url.match(/^\/api\/v1\/mcp\/keys\/(\d+)$/)
        if (mMcpKey && req.method === 'PATCH') {
          let body = ''
          req.on('data', (c) => (body += c))
          req.on('end', () => {
            const k = mcpKeysMock.find((x) => x.id === Number(mMcpKey[1]))
            if (k) { try { const p = JSON.parse(body); if (p.enabled !== undefined) k.enabled = p.enabled; if (p.name) k.name = p.name } catch { } }
            send(json({ ok: true }))
          })
          return
        }
        if (mMcpKey && req.method === 'DELETE') {
          const i = mcpKeysMock.findIndex((x) => x.id === Number(mMcpKey[1]))
          if (i >= 0) mcpKeysMock.splice(i, 1)
          return send(json({ ok: true }))
        }
        // /mcp 端点(演示:任何 Bearer 都放行,回 tools/list 语义)
        if (url === '/api/v1/../mcp' || url === '/mcp') return send(json({ jsonrpc: '2.0', id: 1, result: { tools: [] } }))

        // 文件管理:file/op 内存仿真(mock 简化——REST 直接返回 ack 结果体,不走事件)
        const mFileOp = url.match(/^\/api\/v1\/nodes\/(n_\w+)\/file\/op$/)
        if (mFileOp && req.method === 'POST') {
          let body = ''
          req.on('data', (c) => (body += c))
          req.on('end', () => {
            const p = JSON.parse(body || '{}')
            let payload
            if (p.op === 'list') {
              payload = { request_id: 'fo_mock', ok: true, entries: [
                { name: 'etc', dir: true, mode: 'drwxr-xr-x', mtime: now() - 8000 },
                { name: 'opt', dir: true, mode: 'drwxr-xr-x', mtime: now() - 80000 },
                { name: 'root-lock', dir: true, no_perm: true },
                { name: 'nginx.conf', size: 1204, mode: '-rw-r--r--', mtime: now() - 600 },
                { name: 'deploy.sh', size: 89, mode: '-rwxr-xr-x', mtime: now() - 90000 },
                { name: 'secret.key', size: 32, mode: '-rw-------', mtime: now() - 300 },
              ] }
            } else {
              payload = { request_id: 'fo_mock', ok: true }
            }
            send(json(payload))
          })
          return
        }
        // 文件只读查看:返回仿真配置内容(真实环境经 WSS 转推,此处直接同步给全文)
        const mFileRead = url.match(/^\/api\/v1\/nodes\/(n_\w+)\/file\/read$/)
        if (mFileRead && req.method === 'POST') {
          let body = ''
          req.on('data', (c) => (body += c))
          req.on('end', () => {
            const p = JSON.parse(body || '{}')
            const sample = p.path?.endsWith('.conf')
              ? 'user  nginx;\nworker_processes  auto;\n\nevents {\n    worker_connections  1024;\n}\n\nhttp {\n    include       /etc/nginx/mime.types;\n    default_type  application/octet-stream;\n\n    # gzip\n    gzip  on;\n    gzip_vary on;\n\n    server {\n        listen       80;\n        server_name  demo.aowu.tech;\n\n        location / {\n            proxy_pass         http://127.0.0.1:3000;\n            proxy_set_header   Host $host;\n            proxy_set_header   X-Real-IP $remote_addr;\n        }\n    }\n}\n'
              : '# Caddyfile\ndemo.aowu.tech {\n    reverse_proxy 127.0.0.1:3000\n    encode gzip\n}\n'
            send(json({
              request_id: 'fr_mock' + Date.now(),
              content: sample,
              size: sample.length,
              truncated: false,
            }))
          })
          return
        }
        // 日志流:开流返回 ID(演示模式:弹窗显示"等待日志…";真实环境走 WSS 推送)
        const mLogOpen = url.match(/^\/api\/v1\/nodes\/(n_\w+)\/logstream$/)
        if (mLogOpen && req.method === 'POST') {
          let body = ''
          req.on('data', (c) => (body += c))
          req.on('end', () => send(json({ stream_id: 'ls_mock' + Date.now() })))
          return
        }
        const mLogStop = url.match(/^\/api\/v1\/nodes\/n_\w+\/logstream\/(ls_\w+)$/)
        if (mLogStop && req.method === 'DELETE') return send(json({ status: 'stopped' }))
        if (url === '/api/v1/events') return send(json({})) // WS 升级请求:开发走查不提供实时推送
        const mNodeConfigs = url.match(/^\/api\/v1\/nodes\/(n_\w+)\/configs$/)
        if (mNodeConfigs) {
          return send(page([
            { id: 1, node_id: mNodeConfigs[1], app_type: 'nginx', target_path: '/etc/nginx/nginx.conf', latest_version: 3, status: 'in_sync', updated_at: now() - 3600 },
          ]))
        }
        // 牧群网络吞吐:60 分钟窗、30s 桶;基线正弦+低频突发,给折线卡一条"活的"曲线
        if (url === '/api/v1/metrics/net-series' && req.method === 'GET') {
          const bucket = 30
          const start = Math.floor(now() / bucket) * bucket - 60 * 60
          const pts = []
          let burst = 0
          for (let t = start; t <= now(); t += bucket) {
            if (Math.random() < 0.03) burst = 40 + Math.random() * 120
            burst *= 0.86
            const base = 180 + 130 * Math.sin((t / 1800) * Math.PI) + Math.random() * 45
            pts.push({ ts: t, rx: Math.max(8, base + burst), tx: Math.max(6, base * 0.22 + burst * 0.35 + Math.random() * 20) })
          }
          return send(json({ points: pts, bucket }))
        }
        // 终端会话:返回假 session_id,前端进 live 态(UI 走查用;无 WS 回显,终端内容为空)
        if (/^\/api\/v1\/nodes\/n_\w+\/sessions$/.test(url) && req.method === 'POST') return send(json({ session_id: 'mock-sess-1' }))
        if (/^\/api\/v1\/nodes\/n_\w+\/sessions\/[^/]+$/.test(url) && req.method === 'DELETE') return send(json({}))
        return next() // 其余路径放行(404 由后端语义兜底)
      })
    },
  }
}
