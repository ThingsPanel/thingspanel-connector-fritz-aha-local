# ThingsPanel FRITZ! local Smart Home connector (TP-819-v2 P017)

免费策略，FRITZ!Box 本地只读采集，不向插座或充电设备下发开关动作。兼容 SDK v1.1.0 服务插件模式。AHA HTTP 使用官方 getdevicelistinfos XML；FRITZ!OS 8.20+ REST 使用官方 /api/v0/smarthome/overview/units JSON，分别提供供电与馈电 unit（不臆造净功率或累计值）。Session ID 采用登录 challenge-response (PBKDF2-SHA256，旧固件使用 MD5 兼容模式)，缓存、失效重登、BlockTime 退避；HTTP 302 不跟随、错误日志不输出账号密码、session ID 或请求 URL。固件/硬件差异仍需实际验证。

## 配置与安装

以租户服务接入建立独立账号，赋予 Smart Home 权限（尽量只读），选择操作员允许的本地网络 FRITZ_ALLOWED_CIDRS。建议 HTTPS 和受信任的设备证书；自签名证书须在受控运行容器导入可信 CA，不禁用验证。HTTP 仅在可信隔离局域网内使用，SID 在链路上不加密。切勿向不受信任租户开放通往其他服务的 CIDR。

示例表单：

    {"endpoint":"https://fritz.box","username":"operator","password":"填写自己的密码","api":"aha","ain":"","interval_seconds":30}

api=rest 要求 FRITZ!OS 8.20+，Smart Energy 250 必须选 REST。ain 可留空发现所有有有效计量/温度/开关属性的设备；填去掉空格的精确 AIN/REST unit UID 可限制采集。多单位计量分别绑定对应 UID；FSE250 两个 unit 不是同一通道。用户凭据只留在租户接入点；发现协议配置仅保留 remote_id 和稳定 device_number，平台内部 svc namespace 不作设备远端标识。采集间隔 10–86400 秒，硬件本身更新可能较慢。

本地代码验证：go test ./... && go test -race ./... && go vet ./...。本地镜像 docker build -t fritz-aha-local:1.0.0 .（无 labels/volumes/onbuild）。正式安装需官方签名目录和平台允许的 immutable image ID，参考 plugin-catalog-entry.example.json 与 device-connector.yaml；未正式发布前勿使用占位镜像引用。通过 /health 和表单配置/发现/绑定。平台周期协调并经设备 MQTT credential 发送数据。解绑停止该设备任务。开关字段仅采集，不开放任何控制命令。

|字段 | 单位/行为 |
|---|---|
|power|W（mW/1000，保留符号及零）|
|energy|kWh（Wh/1000）|
|voltage|V（mV/1000，可选）|
|current|A（REST，mA/1000，可选）|
|temperature|°C（AHA 0.1°C，REST °C）|
|switch_state|bool（只读）|

缺失、无效/离线字段不伪造零；全部值无效标记离线。AHA 老款 DECT 200/210、Powerline 546E、Smart Energy 200/210 型号使用同官方协议；温度并非每款型号都支持。REST 供电/馈电 Smart Energy 250 单位独立回放。未进行硬件测试。

## 来源与权利
- [FRITZ!官方接口](https://fritz.com/en/pages/interfaces)，[Session-ID](https://fritz.com/fileadmin/user_upload/Global/Service/Schnittstellen/AVM%20Technical%20Note%20-%20Session%20ID_englisch.pdf)，[AHA HTTP Interface](https://fritz.support/resources/AHA-HTTP-Interface.pdf)，[REST 8.50 OpenAPI（包含 8.20 初版说明）](https://fritz.support/resources/SmarthomeRestApiFRITZOS85.yaml)。仅根据协议独立编写，没有复制 evcc 或厂家代码。固定 evcc 458a0261 四个 template charger/fritzdect, meter/fritzdect, meter/fritzgrid, tempsensor/fritzdect 仅核对范围，参见 docs/acceptance.md。
- P001 cb80cab0 的 SDK 生命周期、MQTT、网络 guard、reconciliation、CI 隔离架构已按 Apache-2.0 改编复用，权利及通知在 licenses/reused-p001；新增 P017 免费基础第一方代码已获权利人 Apache-2.0 授权，范围见 LICENSE_SCOPE.md。SDK v1.1.0 精确 owner grant/第三方 notices 独立保留。

## 1.0.1 stock-installer compatibility candidate
Test-only candidate based on accepted licensed source 02cf868075ada3426ad96cee269265bab2bddf80; not a release. Nonroot runtime UID:GID 65534:65534 for stock v1.4.10 importer. Operator must explicitly configure FRITZ_ALLOWED_CIDRS with authorized destination CIDR(s) before installing; no default and universal /0 forbidden. Read-only data scope and license notices unchanged. Synthetic platform evidence and physical hardware acceptance remain distinct.
