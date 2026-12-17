// 开发环境 mock 插件:拦截 /api/v1 返回仿真牧场数据(仅 vite dev,不进构建产物)。
// 用途:本地审美走查——节点/应用/指令/审计全链路有料可看。
// 启用:vite.config.ts 里 plugins 挂 mockPlugin();不挂即完全关闭。
import { randomUUID } from 'node:crypto'

// ---------- 数据工厂(模块级单例,进程存活期间状态自洽) ----------

const now = () => Math.floor(Date.now() / 1000)
const start = now()

// 网卡与地址仿真(心跳刷新入库,节点详情展示)
const NET_IFACES = {
  n_light: [
    { name: 'eth0', mac: 'bc:24:11:2f:8a:01', addrs: ['192.168.1.10/24', 'fe80::42:dcff:fe2f:8a01/64'] },
    { name: 'br-lan', mac: 'bc:24:11:2f:8a:02', addrs: ['10.10.0.1/16'] },
  ],
  n_aliyun: [
    { name: 'eth0', mac: '00:16:3e:04:22:9c', addrs: ['172.19.42.11/20', 'fe80::216:3eff:fe04:229c/64'] },
  ],
  n_office: [
    { name: 'Ethernet', mac: '8c:16:45:aa:1b:77', addrs: ['192.168.31.66/24'] },
  ],
}

function mkNode(id, name, hostname, os, osVer, arch, status, enabled = true, hw = {}) {
  return {
    id, name, hostname, os_name: os, os_version: osVer, os_arch: arch,
    agent_version: 'main-d70fa47', proto_version: '1.0',
    cpu_model: hw.cpu ?? '', cpu_cores: hw.cores ?? 0, virt: hw.virt ?? '', kernel_version: hw.kernel ?? '',
    net_ifaces: NET_IFACES[id] ?? [],
    status, enabled, last_seen: now() - (status === 'online' ? 8 : 3600 * 5),
    tags: id === 'n_light' ? ['home', 'nas'] : id === 'n_aliyun' ? ['cloud', 'web'] : ['office'],
    capabilities: status === 'online' ? ['probe', 'exec', 'pty', 'docker'] : ['probe', 'exec'],
    created_at: start - 86400 * 30,
  }
}

const nodes = [
  mkNode('n_light', '灯塔·Light-Tower', 'Light-Tower', 'Slackware', '14.2', 'amd64', 'online', true, {
    cpu: 'Intel(R) Celeron(R) N5105 @ 2.90GHz', cores: 4, virt: '物理机', kernel: '6.1.80-unraid',
  }),
  mkNode('n_aliyun', '阿里云·杭州/web-01', 'iZbp1dbljj5cgoshjm7xdjZ', 'Alibaba Cloud Linux', '3', 'amd64', 'online', true, {
    cpu: 'Intel(R) Xeon(R) Platinum 8269CY CPU @ 2.50GHz', cores: 1, virt: 'kvm', kernel: '5.10.134-16.1.al8.x86_64',
  }),
  mkNode('n_office', '办公室演示机', 'DESKTOP-DEMO01', 'Ubuntu', '24.04', 'amd64', 'offline', true, {
    cpu: 'AMD Ryzen 7 5800H with Radeon Graphics', cores: 8, virt: 'docker', kernel: '6.8.0-51-generic',
  }),
]
// 演示待升级态:灯塔版本落后于面板 main-d70fa47
nodes[0].agent_version = 'main-9c1e2ab'

// 心跳历史:在线节点 60 个点,cpu/mem 有波形
const UPTOMES = { n_light: 5 * 86400 + 3600 + 26 * 60, n_aliyun: 13 * 3600 + 42 * 60, n_office: 86400 * 30 }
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
    uptime_s: UPTOMES[nodeID] ?? 86400,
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
// 批次仿真:两条历史批次(部分 exec 指令带 parent_id),供批次审计/对比视图演示
const mockBatches = [
  { id: 'b_mock01', cmd: 'df -h /', offset: 2 },
  { id: 'b_mock02', cmd: 'uptime && free -m', offset: 6 },
]
const commands = Array.from({ length: 14 }, (_, i) => {
  const n = nodes[i % 2]
  const type = cmdTypes[i % 4]
  const statuses = ['success', 'success', 'success', 'failed', 'running', 'pending', 'lost']
  const status = statuses[i % 7]
  const batch = mockBatches.find((b) => i === b.offset || i === b.offset + 1 || i === b.offset + 2)
  return {
    command_id: `c_mock${String(i).padStart(4, '0')}`,
    node_id: n.id, node_name: n.name,
    type, status,
    parent_id: batch?.id,
    payload: type === 'exec' ? { cmd: batch?.cmd ?? ['df -h /', 'docker ps --format "{{.Names}}"', 'uptime && free -m', 'tail -n 50 /var/log/syslog'][i % 4] }
      : type === 'docker.op' ? { op: ['restart', 'logs', 'pull', 'stop'][i % 4], container: apps[i % 3].app_name, tail_lines: 200 }
      : type === 'probe' ? { probe_names: [] }
      : { app_type: 'nginx', target_path: '/etc/nginx/conf.d/mock.conf' },
    timeout_s: 120,
    created_at: now() - i * 620,
    stdout: type === 'exec' && status === 'success' ? `Filesystem  Size  Used Avail Use%\n/dev/sda1   500G  210G  269G  42%\n(模拟输出 ${i})` : undefined,
    result: status === 'success' ? { status: 'success', exit_code: 0, stdout: `total 4.0K\ndrwxr-xr-x 1 root root 4096 Oct 26 23:00 .\n(模拟输出 ${i})` }
      : status === 'failed' ? { status: 'failed', exit_code: 1, stderr: 'exit status 1: no such container', error: '执行失败' }
      : undefined,
    created_by: 'admin',
  }
})

// 历史命令回填 + 收藏(mock 内存态)
const mockHistoryCmds = [
  'df -h /', 'docker ps --format "{{.Names}}"', 'uptime && free -m',
  'journalctl -u moon --since "1 hour ago" | tail -50', 'du -sh /mnt/data/* | sort -rh | head -10',
]
let mockFavs = ['df -h /', 'docker ps --format "{{.Names}}"']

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

// 资源历史仿真序列:主波周期按窗口点数缩放(各窗口视觉节奏不同),叠加次波扰动
const HISTORY_WINDOWS = { '1h': [60, 60], '6h': [72, 300], '24h': [72, 1200], '7d': [84, 7200] }
function genSeries(points, bucketS, base, amp, noise, floor, ceil, decimals = 1, cycles = 2.5) {
  const t0 = now() - points * bucketS
  return Array.from({ length: points }, (_, i) => {
    const ph = (i / points) * Math.PI * 2 * cycles
    const v = base + amp * Math.sin(ph) + Math.sin(i / 3.7) * noise + Math.sin(ph * 2.3) * amp * 0.25
    const clamped = Math.max(floor, Math.min(ceil, v))
    return { ts: t0 + i * bucketS, v: Number(clamped.toFixed(decimals)) }
  })
}
function mkMetricHistory(nodeID, win) {
  const [points, bucketS] = HISTORY_WINDOWS[win] ?? HISTORY_WINDOWS['1h']
  // 窗口越长波形越缓(真实语义:小时级抖动,天级趋势)
  const cycles = { '1h': 3, '6h': 2.5, '24h': 2, '7d': 1.5 }[win] ?? 2.5
  // 每节点基线不同,看板上有区分度;磁盘走缓变(真实磁盘短期几乎不变)
  const base = nodeID === 'n_light' ? 22 : nodeID === 'n_aliyun' ? 48 : 12
  // 网络速率:正弦波动 0~1.5 MB/s;自定义指标:缓变序列
  const net = Array.from({ length: points }, (_, i) => {
    const ph = (i / points) * Math.PI * 2 * cycles
    return { ts: t0(i), rx: Number((800 + 600 * Math.sin(ph) + (i * 37) % 200).toFixed(0)), tx: Number((300 + 250 * Math.sin(ph + 1)).toFixed(0)) }
  })
  function t0(i) { return now() - points * bucketS + i * bucketS }
  const customDefs = MOCK_CUSTOM_METRICS.get(nodeID) ?? []
  return {
    window: win, bucket: bucketS,
    cpu: genSeries(points, bucketS, base, 24, 6, 1, 98, 1, cycles),
    mem: genSeries(points, bucketS, base + 28, 7, 2.5, 5, 97, 1, cycles),
    load1: genSeries(points, bucketS, 0.6 + base / 40, 0.5, 0.15, 0, 6, 2, cycles),
    net,
    disks: [
      { path: '/', points: genSeries(points, bucketS, nodeID === 'n_light' ? 42 : 61, 1.2, 0.3, 0, 99, 1, cycles) },
      { path: '/mnt/data', points: genSeries(points, bucketS, 26, 0.8, 0.2, 0, 99, 1, cycles) },
    ],
    custom: customDefs.filter((d) => d.enabled).map((d, i) => ({
      key: d.key, name: d.name, unit: d.unit,
      points: genSeries(points, bucketS, d.mockBase ?? 50, d.mockAmp ?? 2, 0.5, 0, 1e6, d.key === 'traffic_left' ? 2 : 1, cycles * (i + 1) / 2),
    })),
  }
}

// 自定义指标定义(节点级,mock 内存态)
const MOCK_CUSTOM_METRICS = new Map([
  ['n_light', [
    { key: 'traffic_left', name: '剩余流量', command: 'curl -s api.example | jq .left', unit: 'GB', enabled: true, mockBase: 812, mockAmp: 4 },
    { key: 'online_devices', name: '在线设备', command: 'arp -a | wc -l', unit: '台', enabled: true, mockBase: 14, mockAmp: 3 },
  ]],
  ['n_aliyun', [
    { key: 'traffic_left', name: '剩余流量', command: 'curl -s api.example | jq .left', unit: 'GB', enabled: true, mockBase: 1560, mockAmp: 8 },
  ]],
])

// 线路探测仿真:灯塔 = 电信 CN2 / 联通 9929;阿里云 = NTT 中转。逐跳含特征段与普通跳。
function mkHop(ip, line, isDns = false) {
  return { ip, asn: 0, line: line || undefined, is_dns: isDns }
}
const mockRouteInfo = {
  lines: ['CN2', '9929'],
  probed_at: now() - 3600 * 5,
  targets: [
    {
      target: '202.96.209.5 电信(上海)', line: 'CN2',
      hops: [
        mkHop('192.168.1.1'), mkHop('100.68.0.1'),
        mkHop('59.43.130.145', 'CN2'), mkHop('59.43.182.102', 'CN2'),
        mkHop('111.8.55.77'), mkHop('202.96.209.5', undefined, true),
      ],
    },
    {
      target: '202.106.0.20 联通(北京)', line: '9929',
      hops: [
        mkHop('192.168.1.1'), mkHop('10.120.96.1'),
        mkHop('219.158.14.66', '联通169'), mkHop('192.168.99.1', '9929'),
        mkHop('202.106.0.20', undefined, true),
      ],
    },
    {
      target: '221.131.143.69 移动(南京)', line: '移动CMI',
      hops: [
        mkHop('192.168.1.1'), mkHop('100.68.0.1'),
        mkHop('29.4.116.1'), mkHop('223.120.24.10', '移动CMI'),
        mkHop('221.131.143.69', undefined, true),
      ],
    },
  ],
}

// 概览卡片顺序(面板级 mock 内存态;null = 默认顺序)
const mockDashboardLayout = { value: null }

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
          const fKeyword = q.get('keyword')
          const fSince = Number(q.get('since') ?? 0)
          let list = commands
          if (fParent) list = list.filter((c) => c.parent_id === fParent)
          else if (fNode) list = list.filter((c) => c.node_id === fNode)
          if (fKeyword) list = list.filter((c) => JSON.stringify(c.payload ?? {}).includes(fKeyword))
          if (fSince) list = list.filter((c) => c.created_at >= fSince)
          return send(page(list, Number(q.get('page') ?? 1), Number(q.get('page_size') ?? 20)))
        }
        // 批次审计聚合列表
        if (url === '/api/v1/commands/batches' && req.method === 'GET') {
          const groups = new Map()
          for (const c of commands) {
            if (!c.parent_id) continue
            const g = groups.get(c.parent_id) ?? { batch_id: c.parent_id, type: c.type, cmd: '', total: 0, success: 0, failed: 0, running: 0, created_by: c.created_by, created_at: c.created_at }
            if (c.type === 'exec' && !g.cmd) g.cmd = c.payload?.cmd ?? ''
            g.total++
            if (c.status === 'success') g.success++
            else if (['failed', 'lost', 'expired'].includes(c.status)) g.failed++
            else if (['pending', 'sent', 'running'].includes(c.status)) g.running++
            groups.set(c.parent_id, g)
          }
          const list = [...groups.values()].sort((a, b) => b.created_at - a.created_at)
          return send(page(list, Number(q.get('page') ?? 1), Number(q.get('page_size') ?? 15), list.length))
        }
        // 历史命令回填
        if (url === '/api/v1/commands/history-commands' && req.method === 'GET') {
          return send(json({ data: mockHistoryCmds }))
        }
        // 收藏
        if (url === '/api/v1/command-favorites') {
          if (req.method === 'GET') return send(json({ data: mockFavs }))
          if (req.method === 'PUT') {
            let raw = ''
            req.on('data', (c) => { raw += c })
            req.on('end', () => {
              try {
                mockFavs = JSON.parse(raw || '{}').data ?? []
                send(json({ saved: true }))
              } catch {
                send(json({ error: { code: 'invalid_json', message: '请求格式无效' } }, 400))
              }
            })
            return
          }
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
              for (const c of commands) if (c.parent_id === batchID) {
                c.status = 'success'; c.exit_code = 0
                c.stdout = 'Filesystem  Size  Used Avail Use%\n/dev/sda1   500G  210G  269G  42%\n(模拟批量执行输出)'
              }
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
        // 牧群资源热点:每节点最新快照
        if (url === '/api/v1/metrics/latest' && req.method === 'GET') {
          const data = nodes.map((n, i) => ({
            node_id: n.id, ts: now(),
            cpu: [16, 52, 9][i % 3],
            mem_pct: [63, 71, 38][i % 3],
            disks: [
              { path: '/', pct: [42, 61, 55][i % 3] },
              { path: i % 3 === 0 ? '/mnt/data' : '/data', pct: [88, 74, 31][i % 3] },
            ],
            load1: [0.8, 1.6, 0.3][i % 3],
          }))
          return send(json({ data }))
        }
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
        const mHistory = url.match(/^\/api\/v1\/nodes\/(n_\w+)\/metrics\/history$/)
        if (mHistory && req.method === 'GET') {
          const win = q.get('window') ?? '1h'
          return send(json(mkMetricHistory(mHistory[1], win)))
        }
        const mCustom = url.match(/^\/api\/v1\/nodes\/(n_\w+)\/custom-metrics$/)
        if (mCustom && req.method === 'GET') {
          return send(json({ data: (MOCK_CUSTOM_METRICS.get(mCustom[1]) ?? []).map(({ mockBase, mockAmp, ...d }) => d), max: 16 }))
        }
        if (mCustom && req.method === 'PUT') {
          let raw = ''
          req.on('data', (c) => { raw += c })
          req.on('end', () => {
            try {
              const body = JSON.parse(raw || '{}')
              const rows = (body.metrics ?? []).map((m) => ({ ...m, enabled: m.enabled ?? true }))
              MOCK_CUSTOM_METRICS.set(mCustom[1], rows)
              send(json({ version: now() }))
            } catch {
              send(json({ error: { code: 'invalid_json', message: '请求格式无效' } }, 400))
            }
          })
          return
        }
        const mRouteProbe = url.match(/^\/api\/v1\/nodes\/(n_\w+)\/route-probe$/)
        if (mRouteProbe && req.method === 'POST') {
          return send(json({ command_id: 'c_mock' + randomUUID().slice(0, 8), queued: false }))
        }
        if (mRouteProbe && req.method === 'GET') {
          return send(json({ data: mockRouteInfo }))
        }
        if (url === '/api/v1/system/dashboard-layout') {
          if (req.method === 'GET') return send(json({ data: mockDashboardLayout.value }))
          if (req.method === 'PUT') {
            let raw = ''
            req.on('data', (c) => { raw += c })
            req.on('end', () => {
              try {
                const body = JSON.parse(raw || '{}')
                if (Array.isArray(body.order)) mockDashboardLayout.value = body.order
                send(json({ saved: true }))
              } catch {
                send(json({ error: { code: 'invalid_json', message: '请求格式无效' } }, 400))
              }
            })
            return
          }
        }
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
