# P017 TP-819-v2 验收（动态记录）

2026-12-28 已核查 GitHub org repos/PR 搜索 FRITZ/AHA 无同名，现有 Kit 连接器无同名，公开资源中心 16 个模板和 20 个插件均无 FRITZ/FRITZ!Box/AHA。P001 为无会话 JSON GET，非 AHA challenge/XML 或 REST SID 协议，复用其生命周期基础设施但不重复构建通用轮询。公开 evcc 固定 commit 458a0261dd771587cf944ce4dc2971eade9f9942 四条模板给出本地 fritzdect / FritzOS 8.2+ REST unit 选择；不复制源代码。

- 代码/单元：challenge 向量（独立 Python hashlib 核对 PBKDF2，旧 MD5 验证）、AHA 插座零值、REST 供电/馈电 unit、计量/温度、无效状态、防写入、session 失效重登、BlockTime、凭据隔离、SDK 发现原始 device_number/remote_id、模拟真实平台 reconcile 和解绑，真实 loopback Mosquitto 包，测试通过。
- 平台：独立 GitHub Linux 官方 v1.4.10 **PASS**。被测源码 4b16a23c7c9124234fcab977255dfdde58069547，[运行 52160729854](https://github.com/ThingsPanel/thingspanel-connector-fritz-aha-local/actions/runs/52160729854)，耗时 4m04s。实际官方 Agent enabled/healthy；AHA 插座、REST 供电、REST 馈电、REST 插座四种模拟 profile 的租户发现、绑定、scope refresh、当前值（含真实布尔开关状态）、历史值、在线、解绑全部 PASS。Artifact ID 17996950128，SHA256 bc719727d1869711da655440e3e7edb3354f5d0737be9e84f338584601f0ed81。工作流只使用临时凭据/自签测试目录且官方 Agent 正常验证，不公开镜像/真实设备。
- 真机：未验收。正式资源中心、registry：未发布。

## v1.0.2 控制候选合成平台证据

- 确认 stock v1.4.10 Linux CI [52277105082](https://github.com/ThingsPanel/thingspanel-connector-fritz-aha-local/actions/runs/52277105082), attempt 1, exact source 4de37638b51d54d16041441cd7289ab8d4d21fea, SUCCESS；artifact acceptance.txt SHA256 657f7bd7b5f06f98ed1e764947be38b6e106901575e640ab692ccf39575ae849。Runner-only fixture CA layered onto local build to simulate authorized HTTPS; no actual FRITZ hardware involved, no fixture CA in shipping image. Installer exact a2c8b50b, backend/broker v1.4.9.
- Five actual synthetic fixture profile discovery/binding/current/history/online/unbind passed. Approved DECT 200 actual native platform durable command receipt on independently confirmed write+readback; telemetry independently polled current/history. Idempotent replay returns same receipt and no extra write. Unapproved DECT 210 binding and foreign tenant cannot mutate. Forced ACK/readback mismatch returns device-reported failure, does not fabricate state. Revocation blocks further writes; stock actual per-device scoped QoS1 SUBACK and foreign/global denial verified; unauthorized retained marker not received; post-unbind device credential denied.
- Exact historical 1.0.1 public image compatibility UID/GID 65534:65534 is preserved in v1.0.2 packaging update. Repeat exact candidate image AMD64 stock control acceptance with separate test-only CA overlay is required; this earlier run does not certify a later image digest/source. DECT 210 positive control, REST controls and other model control not platform-certified. Physical hardware, formal signed version, market submission/publication, and actual equipment control not completed for 1.0.2.


## 2026-12-31：DECT 210 既有 1.0.2 镜像扩展验证（模拟）

- [实际 stock1.4.10 CI 52857440686](https://github.com/ThingsPanel/thingspanel-connector-fritz-aha-local/actions/runs/52857440686)，attempt 1 SUCCESS；job 163630203158，artifact 18283559640。测试专用提交 87a817c4c010620eb5f47426fb0094ff7300df0e，artifact ZIP SHA256 296f791fcc5b9ea3833857c9dbdeeb0d05fb5921ed9c5027e6976980c15db622，acceptance.txt SHA256 d496a6830c9755302a46058980dc36158f35ec6f9827b6d05e4a0b7d7a52e8ee。
- 正式 1.0.2 既有源 3b4e3e7784bea270719708a4350fef8c92b5d1a4，原始 registry index sha256:d80a6da75e9f7c072e928a7cd33d6ffa00288d4fe0a705865006f9c4a06a0fa2，签名目录 AMD64 config sha256:e215760d39cb2fce4ba330f1c4b68baae320c61cd7b2bf0392a828b75cb49740。只叠加隔离测试 CA（保存原有镜像层），无重建/更换产品镜像，无现场设备连接。
- 模拟 DECT 210 精确 AIN、AVM 型号和 switch bit 独立核验；默认资产授权空、显式站点授权、10s 和 TLS。实际平台布尔 ON 命令收到独立读回才成功，独立轮询 current/history；幂等重复无额外写入，另一 DECT 200 绑定未获测试资产授权因此零写入（不影响 DECT 200 原有支持），第二租户拒绝，OFF 已 ACK 但独立读回不符返回失败、无伪造状态；撤权阻止进一步写入，设备 scope ACL、retained 拒绝、解绑凭据失效。既有协议单元新增 DECT 210 ON/OFF 正向及读回错误负例全通过。
- 本轮证明既有产品镜像 DECT 210 正向合成平台能力，不证明真机、现场负载或所有固件；不扩至 Smart Energy 200/210 别名、REST、其他型号控制。正式公开目录/资源中心描述本轮未修改，保留旧版/旧验收记录。
