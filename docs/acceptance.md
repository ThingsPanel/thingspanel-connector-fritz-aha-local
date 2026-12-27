# P017 TP-819-v2 验收（动态记录）

2026-12-28 已核查 GitHub org repos/PR 搜索 FRITZ/AHA 无同名，现有 Kit 连接器无同名，公开资源中心 16 个模板和 20 个插件均无 FRITZ/FRITZ!Box/AHA。P001 为无会话 JSON GET，非 AHA challenge/XML 或 REST SID 协议，复用其生命周期基础设施但不重复构建通用轮询。公开 evcc 固定 commit 458a0261dd771587cf944ce4dc2971eade9f9942 四条模板给出本地 fritzdect / FritzOS 8.2+ REST unit 选择；不复制源代码。

- 代码/单元：challenge 向量（独立 Python hashlib 核对 PBKDF2，旧 MD5 验证）、AHA 插座零值、REST 供电/馈电 unit、计量/温度、无效状态、防写入、session 失效重登、BlockTime、凭据隔离、SDK 发现原始 device_number/remote_id、模拟真实平台 reconcile 和解绑，真实 loopback Mosquitto 包，测试通过。
- 平台：独立 GitHub Linux 官方 v1.4.10 **PASS**。被测源码 4b16a23c7c9124234fcab977255dfdde58069547，[运行 52160729854](https://github.com/ThingsPanel/thingspanel-connector-fritz-aha-local/actions/runs/52160729854)，耗时 4m04s。实际官方 Agent enabled/healthy；AHA 插座、REST 供电、REST 馈电、REST 插座四种模拟 profile 的租户发现、绑定、scope refresh、当前值（含真实布尔开关状态）、历史值、在线、解绑全部 PASS。Artifact ID 17996950128，SHA256 bc719727d1869711da655440e3e7edb3354f5d0737be9e84f338584601f0ed81。工作流只使用临时凭据/自签测试目录且官方 Agent 正常验证，不公开镜像/真实设备。
- 真机：未验收。正式资源中心、registry：未发布。
