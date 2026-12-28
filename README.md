# ThingsPanel FRITZ! local Smart Home connector (TP-819-v2 P017)

**1.0.2 候选版本（尚未正式发布）**。免费本地监测，并提供默认禁用的指定 FRITZ!DECT 200 AHA 插座开关控制，已通过 ThingsPanel 1.4.10 合成设备平台验收；未做真机或实际负载验收。当前线上正式版本 1.0.1 仍为监测版本，不受本候选分支影响。

## 功能与范围

- AHA getdevicelistinfos XML 采集有源插座的计量、温度及开关状态。FRITZ!OS 8.20+ REST /api/v0/smarthome/overview/units 采集计量单元，Smart Energy 250 的供电与馈电单元分别绑定，不臆造净功率或累计值。
- 1.0.2 新增指定 DECT 200 的显式布尔 set_switch 命令：仅授权的非关键负载插座，在 TLS 和独立读回通过后成功回执。DECT 210 的协议级控制候选实现仅有模拟协议测试；在实际平台验收中用于未授权绑定拒绝测试，不声明已通过正向平台控制。其余 AHA 型号、REST、Smart Energy 250 及计量/温度功能仅监测，不提供控制。无充电、加热、关键负载、群组、定时、toggle 或其他控制动作。
- Session ID 使用登录 challenge-response（PBKDF2-SHA256，旧固件兼容 MD5），缓存、失效重登、BlockTime 退避。监测采用租户独立账号，TLS 证书校验，限制网络 CIDR，不跟随重定向。SDK v1.1.0 服务插件模式，实际设备 MQTT 凭据隔离。

|字段|单位/行为|
|---|---|
|power|W（mW/1000，保留符号及零）|
|energy|kWh（Wh/1000）|
|voltage|V（mV/1000，可选）|
|current|A（REST，mA/1000，可选）|
|temperature|°C（AHA 0.1°C，REST °C）|
|switch_state|bool，独立监测状态，不是写回显|

缺失、无效/离线字段不伪造零。AHA 老款 DECT 200/210、Powerline 546E、Smart Energy 200/210 使用同官方协议；温度不是每款型号都支持，实机差异仍需核验。

## 安装与监测配置

以租户服务接入建立独立 Smart Home 账号，操作员设置实际设备网络 FRITZ_ALLOWED_CIDRS（不可使用宽泛 CIDR）。建议 HTTPS 和受信任证书；自签证书必须在受控运行环境导入可信 CA，禁止绕过验证。HTTP 仅用于可信隔离局域网监测，SID 在链路上不加密。不要向不受信任租户开放其他目标网络。

    {"endpoint":"https://fritz.box","username":"operator","password":"自己的密码","api":"aha","ain":"","interval_seconds":30,"enable_switch_control":false}

REST 需要 FRITZ!OS 8.20+；Smart Energy 250 选择 REST；精确 AIN/UID 可限制发现。用户凭据只保存在租户接入点；远端标识与平台内部设备号分别处理。采集间隔 10–86400 秒。解绑停止该设备任务。

## 选配开关控制（仅已验证范围）

1. 仅对用户已明确批准的非关键负载插座使用。选 AHA 和已验证的 HTTPS 设备地址；填精确去空格 AIN。租户设置 enable_switch_control:true。管理员另在插件正式站点配置 FRITZ_CONTROL_ASSETS 用 JSON 标明**实际平台绑定 UUID、HTTPS origin、同一 AIN**，默认 {} 禁用所有控制。例如 {"实际绑定UUID":{"endpoint":"https://fritz.box","ain":"087611234567"}}。请勿复制示例 ID 或在生产中直接试开关。
2. 物模型定义命令 set_switch，唯一参数 switch_state（Boolean）。通过 ThingsPanel 实际授权的命令接口下发；不开放无鉴权 HTTP 命令和任意 MQTT 广播。
3. 插件确认绑定、权限、准确设备号、凭据、型号能力、在线、开关锁状态后执行；明确 ACK 及一次独立、同身份状态读回均匹配才成功。监测从独立轮询中读取，不用命令请求伪造状态。超时、拒绝或读回不一致不能自动重试，应先检查实际状态。拒绝过期、重复和保留命令，不执行群组或不受支持动作。
4. 移除管理员资产授权、关闭租户 opt-in 或解绑即可撤权；站点配置更新走官方安装配置 API（环境变化由 Agent 重配）。实际电器操作前须用户批准实际负载和安全条件，候选平台证据不替代硬件验收。

## 开发与验收

go test -race -count=1 ./... && go vet ./... && go build ./...。正式安装需签名目录和允许的 immutable image ID；示例文件里的镜像引用是占位，不可装到生产。合成设备平台证据、失败记录与安全范围见 [docs/control-candidate.md](docs/control-candidate.md) 及 [docs/acceptance.md](docs/acceptance.md)。安装候选仅面向隔离验证。

## 来源与权利

- [FRITZ!官方接口](https://fritz.com/en/pages/interfaces)、[Session-ID](https://fritz.com/fileadmin/user_upload/Global/Service/Schnittstellen/AVM%20Technical%20Note%20-%20Session%20ID_englisch.pdf)、[AHA HTTP Interface](https://fritz.support/resources/AHA-HTTP-Interface.pdf)、[REST OpenAPI](https://fritz.support/resources/SmarthomeRestApiFRITZOS85.yaml)。独立编写，不复制 evcc 或厂家代码；固定 EVCC 458a0261 四个模板仅核对范围。
- 免费 ThingsPanel 第一方基础与本次控制增量授权见 LICENSE_SCOPE.md；SDK 精确 v1.1.0 及依赖保留原权利通知；P001 生命周期基础设施的 Apache-2.0 归属保留于 licenses/reused-p001/。厂商接口文档、许可与真实设备授权不因本项目源码许可而改变。
