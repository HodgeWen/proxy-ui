// 入站声明式表单定义：七协议元信息、字段 schema 与弱配置警示。
//
// 口径说明：入站是一个真实监听（协议 + 监听地址/端口 + TLS/Reality/混淆/带宽/拥塞算法），
// 不含任何用户凭据；用户凭据由后端为入站内每个用户独立生成，多用户共享同一监听端口。
// 新建默认配置由后端 /api/inbounds/template/:protocol 下发（NewTemplateConfig 单一来源）；
// 弱配置警示口径与后端 InboundWarnings 保持一致。
import type { Certificate } from './api/cert'
import { t } from './i18n'

/** 表单字段类型 */
export type FieldType = 'input' | 'password' | 'number' | 'select' | 'multiselect' | 'switch' | 'textarea'

/** 下拉选项 */
export interface FieldOption {
  label: string
  value: string | number
}

/** 声明式字段定义；field 为表单模型内路径（支持点号嵌套，如 reality.enabled） */
export interface FieldDef {
  field: string
  label: string
  type: FieldType
  /** 用途说明（这是什么、影响什么、典型值），渲染为 UFormItem tips */
  description?: string
  placeholder?: string
  /** UFormItem 栅格占位；缺省 1 列，'full' 占整行（长文本/路径类字段） */
  span?: number | 'full'
  options?: FieldOption[]
  when?: (cfg: Record<string, unknown>) => boolean
  min?: number
  max?: number
}

function asRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {}
}

/** 协议定义：元信息 + 字段 schema */
export interface ProtocolDef {
  protocol: string
  name: string
  desc: string
  recommended: boolean
  tls: boolean
  /** 协议传输层必须启用 TLS（表单不允许关闭，其余协议默认推荐开启但可关） */
  tlsRequired?: boolean
  basic: FieldDef[]
  advanced: FieldDef[]
}

/** 弱配置警示；jump 指向可快捷跳转的表单区块 */
export interface InboundWarning {
  text: string
  jump?: 'tls'
}

/** 监听地址选项：语义化三档，避免用户填错地址格式 */
export function getListenOptions(): FieldOption[] {
  return [
    { label: t('双栈（IPv4 + IPv6）'), value: '::' },
    { label: t('仅 IPv4'), value: '0.0.0.0' },
    { label: t('仅本机（走反向代理）'), value: '127.0.0.1' },
  ]
}

/** 监听地址 + 端口的展示串；IPv6 地址按 URL 习惯加方括号 */
export function listenLabel(listen: string, port: number): string {
  return `${listen.includes(':') ? `[${listen}]` : listen}:${port}`
}

/** TLS/证书区块字段（启用 TLS 的协议共用） */
export function getTlsFields(): FieldDef[] {
  return [
    {
      field: 'tls.enabled',
      label: t('启用 TLS'),
      type: 'switch',
      description: t('启用后流量经 TLS 加密传输；Reality 已启用时内核会强制 TLS，无需再配证书'),
    },
    {
      field: 'tls.serverName',
      label: t('服务器名称'),
      type: 'input',
      placeholder: t('SNI，如 example.com'),
      description: t('SNI 服务器名称，客户端握手时使用的域名，需与证书域名匹配；选择面板证书时自动带出证书主域名'),
    },
    {
      field: 'tls.certMode',
      label: t('证书引用'),
      type: 'select',
      description: t('证书来源：面板存储（在「证书」页上传/粘贴或一键自签，远程节点会内联下发 PEM）或当前服务器本地路径（本机指主控，远程指节点自身路径）'),
      options: [
        { label: t('面板存储证书'), value: 'managed' },
        { label: t('服务器本地路径'), value: 'path' },
      ],
      when: (cfg) => !!asRecord(cfg.tls).enabled,
    },
    // tls.certId 的选项由表单组件按证书列表动态生成
    {
      field: 'tls.certId',
      label: t('选择证书'),
      type: 'select',
      description: t('选择面板「证书」页中已存储的证书（上传/粘贴或一键自签）；远程节点会把 PEM 内联写进配置，节点无需放证书文件'),
      when: (cfg) => !!asRecord(cfg.tls).enabled && asRecord(cfg.tls).certMode === 'managed',
    },
    {
      field: 'tls.certPath',
      label: t('证书路径'),
      type: 'input',
      placeholder: t('服务器上证书文件绝对路径'),
      description: t('当前服务器上的证书文件绝对路径（本机指主控，远程指节点自身），内核进程需有读取权限；远程节点建议改用面板存储证书'),
      span: 'full',
      when: (cfg) => !!asRecord(cfg.tls).enabled && asRecord(cfg.tls).certMode === 'path',
    },
    {
      field: 'tls.keyPath',
      label: t('私钥路径'),
      type: 'input',
      placeholder: t('服务器上私钥文件绝对路径'),
      description: t('当前服务器上的私钥文件绝对路径（本机指主控，远程指节点自身），与证书路径配套使用'),
      span: 'full',
      when: (cfg) => !!asRecord(cfg.tls).enabled && asRecord(cfg.tls).certMode === 'path',
    },
  ]
}

/** ALPN 选项 */
function alpnOptions(): FieldOption[] {
  return [
    { label: 'h3', value: 'h3' },
    { label: 'h2', value: 'h2' },
    { label: 'http/1.1', value: 'http/1.1' },
  ]
}

/** TLS 版本选项（与 sing-box min_version / max_version 枚举一致） */
function tlsVersionOptions(): FieldOption[] {
  return [
    { label: t('不限制（内核默认 1.2 起）'), value: '' },
    { label: '1.0', value: '1.0' },
    { label: '1.1', value: '1.1' },
    { label: '1.2', value: '1.2' },
    { label: '1.3', value: '1.3' },
  ]
}

/** TLS 高级字段（归入高级选项折叠区） */
export function getTlsAdvancedFields(): FieldDef[] {
  const versions = tlsVersionOptions()
  return [
    {
      field: 'tls.alpn',
      label: 'ALPN',
      type: 'multiselect',
      description: t('TLS ALPN 协商协议列表。QUIC 类协议（Hysteria2 / TUIC）必须含 h3（留空时内核会补 h3，但建议显式填上以便与客户端对齐）；普通 TLS 常用 h2 / http/1.1'),
      options: alpnOptions(),
    },
    {
      field: 'tls.minVersion',
      label: t('TLS 最低版本'),
      type: 'select',
      description: t('握手可协商的最低 TLS 版本，挡住降级到老版本。留空沿用内核默认（1.2）；要求更严可设 1.3，老客户端将无法连接'),
      options: versions,
    },
    {
      field: 'tls.maxVersion',
      label: t('TLS 最高版本'),
      type: 'select',
      description: t('握手可协商的最高 TLS 版本。留空不限制（推荐），仅在需要兼容特殊客户端下调低'),
      options: tlsVersionOptions(),
    },
    {
      field: 'tls.ech.enabled',
      label: t('启用 ECH'),
      type: 'switch',
      description: t('ECH（Encrypted Client Hello）把 SNI 一并加密，避免中间人从握手看到访问域名。需域名已发布 ECH 配置且客户端支持，默认关闭'),
    },
    {
      field: 'tls.ech.key',
      label: t('ECH 密钥'),
      type: 'textarea',
      span: 'full',
      placeholder: '-----BEGIN ECH KEYS-----',
      description: t('ECH 密钥 PEM 文本（BEGIN ECH KEYS）。可用内核自带命令由域名生成；与「ECH 密钥路径」二选一，填了密钥内核才真正启用 ECH'),
      when: (cfg) => !!asRecord(asRecord(cfg.tls).ech).enabled,
    },
    {
      field: 'tls.ech.keyPath',
      label: t('ECH 密钥路径'),
      type: 'input',
      span: 'full',
      placeholder: t('服务器上 ECH 密钥文件绝对路径'),
      description: t('服务器上 ECH 密钥文件的绝对路径，适合密钥由外部工具轮换的场景；与内联密钥二选一'),
      when: (cfg) => !!asRecord(asRecord(cfg.tls).ech).enabled,
    },
  ]
}

/** 监听层选项：TCP Fast Open 全协议可用 */
function tcpFastOpenField(): FieldDef {
  return {
    field: 'tcpFastOpen',
    label: 'TCP Fast Open',
    type: 'switch',
    description: t('首个数据随 SYN 包发出，省掉一次往返握手。需服务端与客户端内核都开启，部分中间设备会丢弃带数据的 SYN；高延迟链路收益明显，默认关闭'),
  }
}

/** 多路复用字段：sing-box 仅消费 VLESS / Trojan / VMess / Shadowsocks 入站的 multiplex，
    其它协议（QUIC / AnyTLS 原生多路）仍保留开关，开启时由弱配置警示提示无效 */
function multiplexFields(effective: boolean): FieldDef[] {
  return [
    {
      field: 'multiplex.enabled',
      label: t('多路复用'),
      type: 'switch',
      description: effective
        ? t('把多条连接复用进同一条 TCP 连接，减少反复握手；客户端也需开启同一选项，默认关闭（单连接场景无收益，长肥管道可能因队头阻塞变慢）')
        : t('该协议本身已在协议层多路复用（QUIC / AnyTLS 单连接承载多流），内核不接受额外 multiplex 配置；此开关留作统一表单，开启会被内核忽略'),
    },
    {
      field: 'multiplex.padding',
      label: t('多路复用填充'),
      type: 'switch',
      description: t('仅在启用多路复用后生效：随机化复用流的长度，降低按包长识别协议的概率，代价是少量带宽开销'),
      when: (cfg) => !!asRecord(cfg.multiplex).enabled,
    },
  ]
}

/** 支持 ws / httpupgrade 与订阅地址覆盖的协议 */
export function transportSupported(protocol: string): boolean {
  return protocol === 'vless' || protocol === 'trojan' || protocol === 'vmess'
}

function streamTransport(cfg: Record<string, unknown>): boolean {
  return cfg.transport === 'ws' || cfg.transport === 'httpupgrade'
}

/** 传输层字段：TCP 时不展示路径与 Host */
export function getTransportFields(): FieldDef[] {
  return [
    {
      field: 'transport',
      label: t('传输协议'),
      type: 'select',
      description: t('TCP 为裸连接。WebSocket 与 HTTPUpgrade 可经 Cloudflare 等 CDN 回源；HTTPUpgrade 为 sing-box 原生类型，CDN 同样支持'),
      options: [
        { label: 'TCP', value: 'tcp' },
        { label: 'WebSocket', value: 'ws' },
        { label: 'HTTPUpgrade', value: 'httpupgrade' },
      ],
    },
    {
      field: 'path',
      label: t('路径'),
      type: 'input',
      placeholder: '/',
      description: t('WebSocket / HTTPUpgrade 的请求路径，需以 / 开头（如 /ws）。CDN 转发规则要与这里一致；留空为 /'),
      when: streamTransport,
    },
    {
      field: 'host',
      label: 'Host',
      type: 'input',
      placeholder: t('留空跟随 TLS 域名'),
      description: t('HTTP Host 头。留空时订阅里的 Host 跟随 TLS 域名，不跟随中转地址'),
      when: streamTransport,
    },
  ]
}

/** CDN / 中转覆盖：只影响订阅下发，不改源站监听 */
export function getCdnFields(): FieldDef[] {
  return [
    {
      field: 'cdn',
      label: t('经 Cloudflare CDN'),
      type: 'switch',
      description: t('开启表示客户端经 Cloudflare 边缘连接，主节点将不再跳过 TLS 证书校验；端口转发类中转不要开'),
    },
    {
      field: 'overrideAddress',
      label: t('中转/优选地址'),
      type: 'input',
      span: 'full',
      placeholder: t('如 104.16.0.1 或 cdn.example.com'),
      description: t('填写 Cloudflare 优选 IP 或中转域名后，订阅将直连该地址。留空则使用订阅入口地址'),
    },
    {
      field: 'overridePort',
      label: t('中转端口'),
      type: 'number',
      min: 1,
      max: 65535,
      placeholder: t('留空使用监听端口'),
      description: t('客户端连接端口。Cloudflare 默认用同一端口回源，端口不一致时需在 CF 配 Origin Rules 改目标端口。留空使用入站监听端口'),
    },
  ]
}

/** 七协议定义，推荐组排前 */
export function getProtocolDefs(): ProtocolDef[] {
  const transportFields = getTransportFields()
  const flowOptions: FieldOption[] = [
    { label: 'xtls-rprx-vision', value: 'xtls-rprx-vision' },
    { label: t('不使用'), value: '' },
  ]
  const bbrProfileOptions: FieldOption[] = [
    { label: t('standard（默认，通用）'), value: 'standard' },
    { label: t('conservative（保守，低带宽 / 弱机器）'), value: 'conservative' },
    { label: t('aggressive（激进，高带宽 / 低丢包）'), value: 'aggressive' },
  ]
  const masqueradeTypeOptions: FieldOption[] = [
    { label: t('不启用'), value: '' },
    { label: t('静态目录（file）'), value: 'file' },
    { label: t('反代站点（proxy）'), value: 'proxy' },
    { label: t('固定响应（string）'), value: 'string' },
  ]
  const ccOptions: FieldOption[] = [
    { label: t('bbr（推荐）'), value: 'bbr' },
    { label: 'cubic', value: 'cubic' },
    { label: 'new_reno', value: 'new_reno' },
  ]
  const heartbeatOptions: FieldOption[] = [
    { label: t('内核默认（10s）'), value: '' },
    { label: '5s', value: '5s' },
    { label: '10s', value: '10s' },
    { label: '30s', value: '30s' },
    { label: '60s', value: '60s' },
  ]
  const ssNetworkOptions: FieldOption[] = [
    { label: t('TCP + UDP（默认）'), value: '' },
    { label: t('仅 TCP'), value: 'tcp' },
    { label: t('仅 UDP'), value: 'udp' },
  ]
  return [
    {
      protocol: 'vless',
      name: 'VLESS + Reality',
      desc: t('Reality 伪装握手，无需自有证书'),
      recommended: true,
      tls: true,
      basic: [
        {
          field: 'flow',
          label: t('流控'),
          type: 'select',
          description: t('流控模式；xtls-rprx-vision 可提升 TLS 场景吞吐，Reality 场景建议保持'),
          options: flowOptions,
        },
        {
          field: 'reality.enabled',
          label: t('启用 Reality'),
          type: 'switch',
          description: t('启用 Reality 伪装握手，借用他人证书外观、无需自有证书；关闭后需配置真实证书'),
        },
        ...transportFields,
      ],
      advanced: [
        tcpFastOpenField(),
        ...multiplexFields(true),
        {
          field: 'reality.privateKey',
          label: t('Reality 私钥'),
          type: 'input',
          description: t('x25519 私钥（base64 raw url），内核用于完成 Reality 握手；创建入站时已自动生成，需与公钥配套。本入站所有用户共用同一对密钥'),
        },
        {
          field: 'reality.publicKey',
          label: t('Reality 公钥'),
          type: 'input',
          description: t('与私钥配套的 x25519 公钥，客户端/订阅链接凭它连接本入站；内核本身不消费'),
        },
        {
          field: 'reality.shortId',
          label: 'Short ID',
          type: 'input',
          placeholder: t('hex，0-8 位'),
          description: t('Reality 短 ID（hex，0-8 位），客户端需填写一致才能通过握手；留空表示不校验'),
        },
        {
          field: 'reality.handshakeServer',
          label: t('握手目标站点'),
          type: 'input',
          placeholder: 'www.microsoft.com',
          description: t('Reality 借用握手的目标站点域名，建议选稳定的大站（如 www.microsoft.com）'),
        },
        {
          field: 'reality.handshakePort',
          label: t('握手目标端口'),
          type: 'number',
          min: 1,
          max: 65535,
          description: t('握手目标站点端口，通常为 443'),
        },
      ],
    },
    {
      protocol: 'hysteria2',
      name: 'Hysteria2',
      desc: t('基于 QUIC 的高速协议'),
      recommended: true,
      tls: true,
      tlsRequired: true,
      basic: [
        {
          field: 'obfsEnabled',
          label: t('启用混淆'),
          type: 'switch',
          description: t('salamander 混淆把 QUIC 流量伪装成普通 UDP，降低被识别概率；密码为本入站所有用户共用。新建入站默认开启并自动生成随机密码，客户端需填同一密码'),
        },
        {
          field: 'obfsPassword',
          label: t('混淆密码'),
          type: 'password',
          description: t('salamander 混淆密码，本入站所有用户共用；新建入站时已由面板生成随机值，编辑已有入站不会改动它，客户端需填同一密码'),
          when: (cfg) => !!cfg.obfsEnabled,
        },
      ],
      advanced: [
        tcpFastOpenField(),
        ...multiplexFields(false),
        {
          field: 'upMbps',
          label: t('上行带宽上限 (Mbps)'),
          type: 'number',
          min: 0,
          description: t('客户端上行带宽，同时作为服务端接收上限；留空（0）为不限。需填下行带宽才会启用 Brutal，届时客户端上行按此速率定速发包'),
        },
        {
          field: 'downMbps',
          label: t('下行带宽上限 (Mbps)'),
          type: 'number',
          min: 0,
          description: t('客户端下行带宽，同时作为服务端发送上限；留空（0）为不限。留空时两侧走 BBR，线路不拥塞时表现良好，但拥塞丢包时会让速；填入后下行改用 Brutal 定速发包，丢包不降速，更适合晚高峰等拥塞链路。该值是硬上限，取 VPS 带宽与本地宽带下行中的较小值'),
        },
        {
          field: 'ignoreClientBandwidth',
          label: t('忽略客户端带宽设置'),
          type: 'switch',
          description: t('开启后两侧统一使用 BBR，上面的上行 / 下行带宽不再生效'),
        },
        {
          field: 'bbrProfile',
          label: t('BBR 档位'),
          type: 'select',
          description: t('内核 BBR 拥塞控制档位；不确定就用 standard，高带宽低丢包可试 aggressive'),
          options: bbrProfileOptions,
        },
        {
          field: 'masquerade.type',
          label: t('伪装站点'),
          type: 'select',
          description: t('Hysteria2 的 HTTP/3 masquerade：被主动探测时返回一个正常站点，避免直接暴露协议。默认不启用；有静态站点可指向目录，也可反代到已有网站'),
          options: masqueradeTypeOptions,
        },
        {
          field: 'masquerade.directory',
          label: t('静态目录'),
          type: 'input',
          span: 'full',
          placeholder: t('服务器上静态站点目录绝对路径'),
          description: t('该目录下的文件会作为 HTTP 响应返回；目录不存在时内核将无法启动'),
          when: (cfg) => asRecord(cfg.masquerade).type === 'file',
        },
        {
          field: 'masquerade.proxyUrl',
          label: t('反代目标 URL'),
          type: 'input',
          span: 'full',
          placeholder: 'https://example.com',
          description: t('探测请求被反代到该站点，响应原样返回；需以 http:// 或 https:// 开头'),
          when: (cfg) => asRecord(cfg.masquerade).type === 'proxy',
        },
        {
          field: 'masquerade.statusCode',
          label: t('响应状态码'),
          type: 'number',
          min: 100,
          max: 599,
          description: t('固定响应的 HTTP 状态码，留空按 200 处理'),
          when: (cfg) => asRecord(cfg.masquerade).type === 'string',
        },
        {
          field: 'masquerade.content',
          label: t('响应正文'),
          type: 'textarea',
          span: 'full',
          placeholder: '<html><body>Not Found</body></html>',
          description: t('固定返回的 HTML 正文，留空会返回空响应，探测方易判定异常'),
          when: (cfg) => asRecord(cfg.masquerade).type === 'string',
        },
      ],
    },
    {
      protocol: 'tuic',
      name: 'TUIC v5',
      desc: t('QUIC 低延迟协议'),
      recommended: true,
      tls: true,
      tlsRequired: true,
      basic: [],
      advanced: [
        tcpFastOpenField(),
        ...multiplexFields(false),
        {
          field: 'congestionControl',
          label: t('拥塞控制'),
          type: 'select',
          description: t('QUIC 拥塞控制算法；bbr 在高丢包链路下表现最好，为面板默认值'),
          options: ccOptions,
        },
        {
          field: 'zeroRttHandshake',
          label: t('0-RTT 握手'),
          type: 'switch',
          description: t('允许恢复会话时在首个包里带数据，重连快一个 RTT；代价是失去前向安全性，默认关闭'),
        },
        {
          field: 'heartbeat',
          label: t('心跳间隔'),
          type: 'select',
          description: t('服务端心跳包间隔，用于及时发现死连接；留空用内核默认 10s，移动网络差时可放宽'),
          options: heartbeatOptions,
        },
      ],
    },
    {
      protocol: 'anytls',
      name: 'AnyTLS',
      desc: t('TLS 流量复用协议'),
      recommended: true,
      tls: true,
      tlsRequired: true,
      basic: [],
      advanced: [tcpFastOpenField(), ...multiplexFields(false)],
    },
    {
      protocol: 'trojan',
      name: 'Trojan',
      desc: t('TLS 加密，需配置证书'),
      recommended: false,
      tls: true,
      tlsRequired: true,
      basic: [...transportFields],
      advanced: [tcpFastOpenField(), ...multiplexFields(true)],
    },
    {
      protocol: 'vmess',
      name: 'VMess',
      desc: t('TCP、WebSocket 或 HTTPUpgrade'),
      recommended: false,
      tls: true,
      basic: [...transportFields],
      advanced: [tcpFastOpenField(), ...multiplexFields(true)],
    },
    {
      protocol: 'shadowsocks',
      name: 'Shadowsocks-2022',
      desc: t('AEAD 2022 系列加密'),
      recommended: false,
      tls: false,
      basic: [
        {
          field: 'method',
          label: t('加密方法'),
          type: 'select',
          description: t('Shadowsocks-2022 加密方法，决定各节点密钥长度；默认 128 位已足够安全且开销更低'),
          options: [
            { label: '2022-blake3-aes-128-gcm', value: '2022-blake3-aes-128-gcm' },
            { label: '2022-blake3-aes-256-gcm', value: '2022-blake3-aes-256-gcm' },
          ],
        },
        {
          field: 'network',
          label: t('生效网络'),
          type: 'select',
          description: t('该入站允许的流量类型：留空为 TCP + UDP（常规），也可只开其一以收窄暴露面'),
          options: ssNetworkOptions,
        },
      ],
      advanced: [tcpFastOpenField(), ...multiplexFields(true)],
    },
  ]
}

/** 按协议取定义 */
export function protocolDef(protocol: string): ProtocolDef | undefined {
  return getProtocolDefs().find((p) => p.protocol === protocol)
}

/** 证书下拉选项 */
export function certOptions(certs: Certificate[]): FieldOption[] {
  return certs.map((c) => ({ label: c.name, value: c.id }))
}

// ---------- 弱配置警示（保存前在表单内联展示，口径与后端 InboundWarnings 一致） ----------

/** QUIC 类协议（ALPN 必须含 h3） */
function isQuicProtocol(protocol: string): boolean {
  return protocol === 'hysteria2' || protocol === 'tuic'
}

/** Go time.ParseDuration 口径（与后端 validDuration 一致）：非负时长，支持复合形式（如 1m30s），
    「0」单独合法；微秒的 µ（U+00B5）与 μ（U+03BC）内核均接受 */
const DURATION_RE = /^0$|^([0-9]+(\.[0-9]+)?(ns|us|µs|μs|ms|s|m|h))+$/

const CF_HTTPS_PORTS = new Set([443, 2053, 2083, 2087, 2096, 8443])
const CF_HTTP_PORTS = new Set([80, 8080, 8880, 2052, 2082, 2086, 2095])

/** 打开旧 VMess（无 transport，wsPath 缺失或空）时写成 transport=ws、path 为 / 或原 wsPath。
    新建空壳没有 tls / wsPath，仍写成 tcp；已显式 tcp 不改。 */
export function normalizeTransportConfig(protocol: string, cfg: Record<string, unknown>): void {
  if (!transportSupported(protocol)) return
  const transport = typeof cfg.transport === 'string' ? cfg.transport : ''
  const hasWsPath = Object.hasOwn(cfg, 'wsPath')
  const wsPath = typeof cfg.wsPath === 'string' ? cfg.wsPath.trim() : ''
  if (protocol === 'vmess' && !transport && (hasWsPath || Object.hasOwn(cfg, 'tls'))) {
    cfg.transport = 'ws'
    const path = typeof cfg.path === 'string' ? cfg.path.trim() : ''
    if (!path) cfg.path = wsPath || '/'
  }
  delete cfg.wsPath
  if (cfg.transport == null || cfg.transport === '') cfg.transport = 'tcp'
  if (typeof cfg.path !== 'string') cfg.path = ''
  if (typeof cfg.host !== 'string') cfg.host = ''
  if (typeof cfg.cdn !== 'boolean') cfg.cdn = false
  if (typeof cfg.overrideAddress !== 'string') cfg.overrideAddress = ''
}

function transportWarnings(
  protocol: string,
  cfg: Record<string, unknown>,
  tls: Record<string, unknown>,
  warnings: InboundWarning[],
): void {
  if (!transportSupported(protocol)) return
  const kind = typeof cfg.transport === 'string' && cfg.transport ? cfg.transport : 'tcp'
  if (kind !== 'tcp' && kind !== 'ws' && kind !== 'httpupgrade') {
    warnings.push({ text: t('传输类型 {kind} 不支持（可选 tcp / ws / httpupgrade）', { kind }) })
  }
  const port = cfg.overridePort
  if (typeof port === 'number' && (port < 0 || port > 65535)) {
    warnings.push({ text: t('中转端口需在 1-65535 之间，留空表示使用监听端口') })
  }
  if (kind === 'ws' || kind === 'httpupgrade') {
    const alpn = Array.isArray(tls.alpn) ? (tls.alpn as string[]) : []
    if (alpn.length > 0 && !alpn.includes('http/1.1')) {
      warnings.push({ text: t('WebSocket / HTTPUpgrade 需要 ALPN 含 http/1.1，当前 ALPN 可能导致握手失败') })
    }
  }
  if (!cfg.cdn) return

  if (kind === 'tcp') {
    warnings.push({ text: t('已开启「经 Cloudflare CDN」，但传输协议为 TCP：Cloudflare 只能转发 WebSocket / HTTPUpgrade') })
  }
  const listenPort = typeof cfg.listenPort === 'number' && cfg.listenPort > 0 ? cfg.listenPort : 0
  const overridePort = typeof port === 'number' && port > 0 ? port : 0
  const effectivePort = overridePort || listenPort
  const tlsEnabled = protocol === 'trojan' || !!tls.enabled || (protocol === 'vless' && !!asRecord(cfg.reality).enabled)
  if (effectivePort > 0 && effectivePort <= 65535) {
    const allowed = tlsEnabled ? CF_HTTPS_PORTS : CF_HTTP_PORTS
    if (!allowed.has(effectivePort)) {
      const label = tlsEnabled
        ? t('HTTPS 端口 443/2053/2083/2087/2096/8443')
        : t('HTTP 端口 80/8080/8880/2052/2082/2086/2095')
      warnings.push({
        text: t('Cloudflare 不代理该端口（{port}），请使用 CF 支持的 {label}', { port: effectivePort, label }),
      })
    }
  }
  if (overridePort > 0 && overridePort <= 65535 && listenPort > 0 && overridePort !== listenPort) {
    warnings.push({
      text: t('中转端口（{overridePort}）与监听端口（{listenPort}）不一致，需在 Cloudflare 配置 Origin Rule 回源到监听端口 {listenPort}', {
        overridePort,
        listenPort,
      }),
    })
  }
  const host = typeof cfg.host === 'string' ? cfg.host.trim() : ''
  const serverName = typeof tls.serverName === 'string' ? tls.serverName.trim() : ''
  if (!host && (!serverName || serverName.includes('*'))) {
    warnings.push({
      text: t('经 CDN 中转需填写具体域名（Host 或 TLS 域名），否则 SNI/Host 会回落到订阅入口地址'),
      jump: 'tls',
    })
  }
  const overrideAddress = typeof cfg.overrideAddress === 'string' ? cfg.overrideAddress.trim() : ''
  if (!overrideAddress) {
    warnings.push({
      text: t('未填写中转/优选地址：客户端将连接节点直连地址，请确认该域名已开启 CF 代理（橙云），或填写优选 IP / CDN 域名'),
    })
  }
}

/** 计算弱配置警示；jump 指向表单内可修复该问题的区块 */
export function computeInboundWarnings(protocol: string, cfg: Record<string, unknown> = {}): InboundWarning[] {
  const warnings: InboundWarning[] = []
  const tls = asRecord(cfg.tls)
  const ech = asRecord(tls.ech)
  const multiplex = asRecord(cfg.multiplex)
  const certWarning = () => {
    const missing =
      !tls.certMode ||
      (tls.certMode === 'managed' && !tls.certId) ||
      (tls.certMode === 'path' && (!tls.certPath || !tls.keyPath))
    if (tls.enabled && missing) {
      warnings.push({ text: t('TLS 已启用但未配置证书，保存后内核将无法重建'), jump: 'tls' })
    }
  }
  /** QUIC 协议若显式配置了 ALPN 但不含 h3，握手会失败 */
  const alpnWarning = () => {
    const alpn = Array.isArray(tls.alpn) ? (tls.alpn as string[]) : []
    if (alpn.length > 0 && !alpn.includes('h3')) {
      warnings.push({ text: t('QUIC 类协议 ALPN 需含 h3，当前配置不含 h3') })
    }
  }
  /** TLS 版本与 ECH 的弱配置（与后端 InboundWarnings.advancedWarnings 同口径） */
  const advancedTlsWarning = () => {
    const versions = ['1.0', '1.1', '1.2', '1.3']
    const minVersion = typeof tls.minVersion === 'string' ? tls.minVersion : ''
    const maxVersion = typeof tls.maxVersion === 'string' ? tls.maxVersion : ''
    if (minVersion && !versions.includes(minVersion)) {
      warnings.push({ text: t('TLS 最低版本 {version} 不是合法值（1.0/1.1/1.2/1.3）', { version: minVersion }) })
    }
    if (maxVersion && !versions.includes(maxVersion)) {
      warnings.push({ text: t('TLS 最高版本 {version} 不是合法值（1.0/1.1/1.2/1.3）', { version: maxVersion }) })
    }
    if (minVersion && maxVersion && minVersion > maxVersion) {
      warnings.push({ text: t('TLS 最低版本高于最高版本，握手将失败') })
    }
    if (ech.enabled && !ech.key && !ech.keyPath) {
      warnings.push({ text: t('已启用 ECH 但未提供 ECH 密钥或密钥路径，内核将忽略该配置') })
    }
  }
  /** 多路复用只在 sing-box 的 VLESS / Trojan / VMess / Shadowsocks 入站生效 */
  const multiplexWarning = () => {
    const supported = ['vless', 'trojan', 'vmess', 'shadowsocks']
    if (multiplex.enabled && !supported.includes(protocol)) {
      warnings.push({
        text: t('{protocol} 入站不支持多路复用（内核会忽略该设置），QUIC/AnyTLS 自身已多路复用', { protocol }),
      })
    }
    if (cfg.tcpFastOpen && isQuicProtocol(protocol)) {
      warnings.push({ text: t('{protocol} 走 QUIC（UDP），TCP Fast Open 对其无效，可关闭', { protocol }) })
    }
  }
  /** Hysteria2 masquerade 弱配置 */
  const masqueradeWarning = () => {
    const m = asRecord(cfg.masquerade)
    const proxyUrl = typeof m.proxyUrl === 'string' ? m.proxyUrl : ''
    if (m.type === 'file' && !m.directory) {
      warnings.push({ text: t('masquerade 类型为静态目录但未填目录，内核将无法启动') })
    }
    if (m.type === 'proxy' && !proxyUrl) {
      warnings.push({ text: t('masquerade 类型为反代站点但未填反代 URL，内核将无法启动') })
    }
    if (m.type === 'proxy' && proxyUrl && !/^https?:\/\//.test(proxyUrl)) {
      warnings.push({ text: t('masquerade 反代 URL 需以 http:// 或 https:// 开头') })
    }
    if (m.type === 'string' && !m.content) {
      warnings.push({ text: t('masquerade 类型为固定响应但正文为空，将返回空响应') })
    }
  }
  multiplexWarning()
  switch (protocol) {
    case 'vless': {
      const reality = asRecord(cfg.reality)
      transportWarnings(protocol, cfg, tls, warnings)
      if ((cfg.transport === 'ws' || cfg.transport === 'httpupgrade') && cfg.flow) {
        warnings.push({ text: t('WebSocket / HTTPUpgrade 不支持 VLESS 流控，将不下发 flow') })
      }
      if ((cfg.transport === 'ws' || cfg.transport === 'httpupgrade') && reality.enabled) {
        warnings.push({ text: t('Reality 需要客户端直连，经 CDN 中转请关闭 Reality 并改用普通 TLS') })
      }
      if (!reality.enabled && !tls.enabled) {
        warnings.push({ text: t('未启用 Reality 或 TLS，流量将明文传输'), jump: 'tls' })
      } else if (!reality.enabled) {
        warnings.push({ text: t('未启用 Reality（推荐）') })
        certWarning()
      } else if (!tls.enabled) {
        warnings.push({ text: t('Reality 已启用，将忽略 TLS 开关强制启用 TLS（无需证书）') })
      }
      if (reality.enabled && ech.enabled) {
        warnings.push({ text: t('Reality 已启用，ECH 不会写入内核配置（内核不允许两者并存），如需 ECH 请关闭 Reality') })
      }
      break
    }
    case 'hysteria2': {
      const upMbps = typeof cfg.upMbps === 'number' ? cfg.upMbps : 0
      const downMbps = typeof cfg.downMbps === 'number' ? cfg.downMbps : 0
      // Hysteria2 / TUIC / AnyTLS / Trojan 的表单强制启用 TLS（tlsRequired），无需再警示「未启用 TLS」
      certWarning()
      alpnWarning()
      if (cfg.obfsEnabled && !cfg.obfsPassword) warnings.push({ text: t('已启用混淆但混淆密码为空') })
      if (cfg.ignoreClientBandwidth && (upMbps > 0 || downMbps > 0)) {
        warnings.push({ text: t('已开启「忽略客户端带宽设置」，上行 / 下行带宽不会生效') })
      } else if (upMbps > 0 && !downMbps) {
        warnings.push({ text: t('只设置了上行带宽：Brutal 不会启用，两侧仍走 BBR（需设置下行带宽）') })
      }
      masqueradeWarning()
      break
    }
    case 'tuic': {
      const heartbeat = typeof cfg.heartbeat === 'string' ? cfg.heartbeat : ''
      certWarning()
      alpnWarning()
      if (cfg.zeroRttHandshake) {
        warnings.push({ text: t('已启用 0-RTT 握手：可省一个 RTT，但会牺牲前向安全性') })
      }
      if (heartbeat && !DURATION_RE.test(heartbeat)) {
        warnings.push({ text: t('心跳间隔 {value} 不是合法时长（如 10s / 30s）', { value: heartbeat }) })
      }
      break
    }
    case 'anytls':
      certWarning()
      break
    case 'trojan':
      certWarning()
      transportWarnings(protocol, cfg, tls, warnings)
      break
    case 'vmess':
      if (!tls.enabled) warnings.push({ text: t('VMess 未启用 TLS，流量将明文传输'), jump: 'tls' })
      else certWarning()
      transportWarnings(protocol, cfg, tls, warnings)
      break
    case 'shadowsocks': {
      if (!String(cfg.method ?? '').startsWith('2022-')) {
        warnings.push({ text: t('非 Shadowsocks-2022 加密方法，强度较弱') })
      }
      if (cfg.network && cfg.network !== 'tcp' && cfg.network !== 'udp') {
        warnings.push({ text: t('Shadowsocks 网络只能留空（TCP + UDP）、tcp 或 udp') })
      }
      break
    }
  }
  if (protocol !== 'shadowsocks') advancedTlsWarning()
  return warnings
}

/** 端口/节点相关提示：QUIC 协议需要 UDP 可达 */
export function protocolNotes(protocol: string): string[] {
  if (isQuicProtocol(protocol)) {
    return [
      t('QUIC 类协议走 UDP：若前面有防火墙或安全组，需放行 UDP 端口'),
      t('若入站监听仅本机（走反向代理），UDP 通常无法被 Nginx 转发，建议直连公网端口'),
    ]
  }
  return []
}
