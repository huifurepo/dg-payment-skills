# 三语言 Demo 扁平重做

依据：用户要求按 docs/official-docs/java demo.zip 的直接接口文件方式重做，统一命名，去掉 PHP src、重复目录和所有演示数据库。此要求替代旧版保留账本和兼容入口的实现约定。版本仍为 1.0.0。

## 目录与命名

- PHP：demo/ 下接口文件 *Demo.php、通知 *AsynDemo.php；util/ 下公共类 *Util.php。删除 src、examples、public、旧通用 Demo/SampleData、flow/replay、Composer 壳层和重复 ADVANCED 文档。
- Python：demo/ 下 *_demo.py、通知 *_asyn_demo.py；util/ 下 *_util.py。删除 subscription_demo 包层、examples、旧通用命令与分发、安装包壳层。
- Java：保留 Maven src/main/java 标准目录，com.huifu.subscription 下只有 demo、util 两个直接包；接口 *Demo.java、通知 *AsynDemo.java、公共类 *Util.java。删除 examples/notifications/advanced 层、通用 Demo 自动填参和旧命令兼容逻辑。
- 每个接口保留显式参数和有注释的业务场景；仅一份业务实现。每个接口文件必须可独立启动：Java独立main（IDE/直接类路径），PHP直接文件执行，Python直接文件执行及模块方式；不依赖统一菜单，并验证从其他工作目录运行。维护测试移到仓库 tests/subscription/，共享测试 JSON 放 test_data，文件名以 _data.json 结尾；开发交付包不包含测试、fixtures 或维护夹具。
- 运行必需协议、版本资料放 api_data/api_contract_data.json、version_data.json（Java 放 resources/api_data）。JSON 报文中的 data 是协议字段，不能为目录改名而改 wire 字段。

## 原配置名

原 ZIP 使用 RsaSecretKeyConstant 静态常量，并未实现 System.getenv。新版提供同名环境变量：PRI_KEY、SYS_PUB_KEY、appId、projectNo、templateId、huifuId、host；不复制原包中的值。appId 写入外层 sys_id，双请求头继续使用 hfss/1.0.0 和同次 sys_id。

删除 KAC_* 和 HUIFU_SKILL_SOURCE 环境配置；默认离线，真实调用通过显式 --live 和实际请求文件开启，配置同名读取。PRI_KEY/SYS_PUB_KEY 接受已有 PEM/Base64 DER 格式；host 保持原包的主机名格式并统一 HTTPS。product_id/来源覆盖仅作为可选程序参数，不增加环境变量。

## 去掉数据库

删除 SQLite、PDO/SQLite/JDBC 依赖、Inbox/Storage、建表、读写、数据库配置和重放入口。保留通知原文验签及明确的业务回调接入点：只在调用方业务处理成功后返回 ACK，验签失败或业务处理失败不 ACK。Demo 不创建持久化层，也不伪称已经完成入账；身份、原单、金额和幂等由调用方业务处理方法负责。

## 验收与复审

1. 核对原 ZIP 配置声明及接口布局；不照搬原例跳过验签失败、打印敏感报文、丢请求头等缺陷。
2. 9 主动接口、5 通知类型仍覆盖；排除的三个模板接口、迁移接口和额外字段不恢复。
3. 只校验请求字段；同步响应与通知不恢复字段表强校验，保留精确裸小数、完整签名验证、TLS、无自动资金重试。
4. 所有命名/目录/导入/资源路径/README/Skill/测试与打包脚本同步改动；运行目录无数据库实现、fixtures 或重复业务入口。
5. 维护测试覆盖接口场景、双头、参数/金额/签名边界、通知验签与业务失败不应答、七个原名配置、真实请求前置检查；Java 使用已有 JDK 8/11/17/21，不准备新隔离环境。
6. 对源码和解压包执行检查，重打 dist 五个交付包，绑定规格、测试与源码哈希。明确这是开发目录重做，不保留旧文件名/命令兼容壳。

实施前复审：工具代码与业务代码不能一起删除；保留有直接调用关系的签验/传输/请求校验工具。测试资料不能误当成运行资料，二者分开。移除数据库不等于跳过业务处理后直接 ACK；回调接口必须显式要求业务处理结果。原名配置与 wire 名称区分，sys_id 字段本身不改名。

2026-11-16命名复审：原config目录实际包含接口协议与版本资料，不是测试样例，改为api_data；测试资料仍仅放仓库test_data。公共异步工具统一带Asyn：Java/PHP为AsynNotifyUtil，Python为asyn_notify_util。所有路径、导入、文档、生成与打包脚本同步修改，不改变七个原配置名或协议字段。
