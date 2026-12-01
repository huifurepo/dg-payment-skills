# Java订阅支付Demo开发spec

2026-11-15 易读性补充：[三语言实施spec](subscription-demo-readability-spec-2026-11-15.md)规定逐接口文件、23个主动场景、12个通知场景及验收；协议/请求头/版本和本文原有约束继续有效。

日期：2026-11-11。版本：1.0.0。依据：subscription-java-demo-plan-2026-11-11.md、锁定的订阅支付API(9.15)及原Java示例、现有PHP/Python实现。

用户已授权实施，并随后明确：**只验证JDK 8、11、17、21，直接使用已有环境，不准备隔离环境**。该指令替代原方案连续14主版本及下载中间JDK的要求；不声称9/10/12–16/18–20已验证。

## J01 范围与版本

新增demos/java-subscription-pay，无Spring/Servlet/Lombok；9主动接口、5后台推送、2交易异步字段合同。继续排除15)存量绑卡用户上送。固定Skill及Demo版本1.0.0，默认来源hfss/1.0.0。不得改写锁定原始材料、复制原凭据或调用真实支付网关。

9方法：openSubscription、querySubscription、queryMultiperiod、queryBill、stopSubscription、stopBill、refund、queryRefund、recordSms；路径和大小写完全取生成合同。5推送：BindCard、AutomaticDeduction、BillRelease、InPreRefund、IcsAutoRefund。未知交易异步路由返回501，提供字段参考和查单补偿；浏览器回跳仅提示查单。

## J02 工具链和依赖

Java8源码/API，maven.compiler.release=8；固定compiler3.13.0、Surefire/Failsafe3.5.4。Maven Wrapper3.3.4固定Maven3.9.9并校验分发SHA256，不修改全局工具链。运行依赖锁定HttpClient5.5.2、Jackson2.21.2、SQLite JDBC3.54.1.0、SLF4J NOP2.0.17；测试JUnit5.14.4和同版本平台1.14.4。正式发布仓库POM已核对；最终依赖树、JAR哈希、许可证和各JDK运行结果作为验收依据。

仅使用公开Java8 API，包括java.time、JCA/JCE、JDBC、com.sun.net.httpserver.HttpServer；不使用java.net.http、sun.security内部接口、反射绕过模块。自有class major52，依赖根目录class不超过52，合法MR-JAR高版本分区单独记录。SQLite原生库及服务描述保持原JAR不重打包。

## J03 合同及JSON/RSA

生成器同源输出Java resources/contracts.json、version.json，294业务字段、6公共字段、21错误行与PHP/Python逐字节一致。仅请求校验字符长度、实际日期、精确金额字符串、条件必填；各方向字段表保留原文信息，不把第15项字段当开通接口合同。

CanonicalJson递归按Java UTF-16键序；对象null省略、列表null保留、列表顺序及JSON字符串原值保留。控制字符使用原Fastjson规则；严格拒绝重复键、二进制浮点/指数输入/-0/整数溢出、非法UTF-8/孤立代理、超64层和尾随非空白。同步响应专用解析另用DecimalNumber/BigDecimal精确保留普通小数（128字节上限），验签后保留字段及数值类型，不转换合同金额；边界同支付spec S16。五组基础向量及12组原Java签名小数向量与原Fastjson、PHP、Python对照。

SHA256withRSA、RSA/ECB/PKCS1Padding、UTF-8、Base64，PKCS8私钥/SPKI公钥支持PEM或Base64 DER。四敏感字段只按对应接口加密，密文校验长度；明密文冲突、超限、加密错误立即失败。2026-11-12用户明确修订：开通只接受正式data及敏感明文映射，移除旧Java额外字段及extensions入口；文档外字段和未知请求文件配置在I/O前拒绝。

## J04 双头与传输

全部9方法走同一Client发送方法。jpt-x-skill-source优先级：Config显式值 > HUIFU_SKILL_SOURCE > 包内版本。jpt-x-skill-huifu_id直接取本次外层sys_id，不能独立配置。保留0、前导零和大小写；sys_id为1–32字节可打印ASCII且不含首尾空白；不trim修复。两头大小写不敏感唯一、非空、无注入字符，下划线不替换，发送前与信封sys_id严格比较。头名不写进JSON，sys_id仍留在外层，data签名不受头变化影响。

HttpClient只允许显式HTTPS origin，限制合同路径；启用证书和主机校验，连接5秒、读取20秒、响应最多1MiB，禁用自动重试/重定向。测试信任仅显式提供本地CA truststore，不提供信任全部或关闭主机校验入口。错误、超时先按原日期流水查单，不能自动换流水重发。

同步响应验签后返回完整解析数据，不校验字段表或请求身份、不转换金额；允许缺失、新增、null和类型变化。请求继续按合同严格校验。

## J05 通知、账本及重放

仅一次UTF-8表单解码，resp_data和sign各一次，验原resp_data字符串。确认签名及实际入账所需的原单身份和金额后（不执行通知字段表校验），在SQLite BEGIN IMMEDIATE同事务写收件箱和业务账本，提交后ACK RECV_ORD_ID_加原文SHA256。签名错、身份冲突、回滚不得ACK。ACK只表示持久接收；未知类型隔离，缺原单或未确认关联保持pending。

绑定不等于支付；出账即使状态ALREADY_CHARGE也不创建支付；扣款按hf流水及已确认sys别名归并，sys-only等待关联；已成功不被失败降级，总成功扣款不得超过账单。退款先核实原支付、用户/项目/账单元数据；14/18退款只通过明确平台证据确认的别名归并，禁止凭金额猜测；单笔及累计成功退款不超原支付，失败退款不占额度。并发、重复、乱序、退款别名与回滚均测试。

重放逐条重新验签及应用，单条失败不阻断后续条目；输出digest和异常类型，不输出客户原文；有失败退出非零。确认原单/别名的方法仅用于服务端已核实资料；提供查询补偿示例，查询返回本身不直接创建无法证明的账本关联。

本地HttpServer绑定127.0.0.1。/notify/push支持POST表单、大小/重复字段检查；/notify/subscription、/notify/refund为501；/return为只读提示。生产接入使用应用已有HTTPS框架及访问控制。

## J06 CLI及交付

example <9个slug>、flow、serve、replay。默认mock用临时合成密钥，无真实客户资料。live需KAC_MODE=live、显式密钥文件/系统/项目/HTTPS地址及实际request文件，不能使用样例兜底；短信上送需本地成功回执引用且不进入wire数据。flow仅mock。异常输出不含密钥/负载。提供查询原请求的补偿说明与可调用方法。

源码ZIP含pom、Wrapper、源码、合同、测试、向量、README、LICENSE、环境示例；运行ZIP含主JAR+原样lib依赖、Unix/Windows启动脚本、依赖许可证说明。独立解压使用，不依赖仓库维护路径、PHP或Python。dist输出两个Java包、SHA256及provenance，Skill单独重打包；PHP/Python源码不因新增Java而改变。

## J07 验收及证据

1. 现有Temurin8u442、11.0.26、17.0.14、21.0.6分别执行Wrapper clean verify；Surefire/Failsafe零测试、失败或跳过均不通过。命令、版本、OS、源码摘要写报告。
2. 同一份Java8目标发布JAR及lib在四个JDK执行同一套运行测试，记录相同产物SHA256，覆盖Mock9接口、实际本地HTTPS双头/TLS/无重试无重定向、RSA、SQLite、通知及CLI。
3. 新Java与PHP/Python双向签验、互解密，并保留原Java工具五向量oracle验证。测试密钥临时生成。
4. 三语言合同一致；扩展维护校验、Skill quick_validate、仓库规定门禁；复核Java语言指引和历史7接口证据的区分。
5. 源码包在解压目录构建，运行包在四JDK独立运行；检查敏感文件、资源、许可证、校验和。最终报告只列实际通过范围；真实网关联调及缺失异步协议仍未验证。

## Spec复审结论

已逐项对照原方案1–7及现有订阅spec：双头、9/5/2覆盖、排除15、协议证据缺口、持久化、版本不变及独立打包均有实现和验收落点。原14JDK要求明确由最新用户指令替代。依赖发布存在性已检查；实际兼容性与交付结果由J07实测确认，不把选型当作通过证据。可进入实现。

## 当前修订：2026-11-15

来源更新为副本-订阅支付API(9.15).docx，源哈希和节点见source-lock/layout及subscription-update-plan-2026-11-15.json。排除7/8/17模板接口和原有15迁移接口，保留9主动/5推送/2交易异步字段；开通alias_labels删除，账单联系人两项改为非必填，敏感字段用平台公钥。

请求参数按最新文档严格校验；同步响应验签后返回完整解析数据，不执行必填、类型、长度、日期、金额或请求一致性强校验，不强制转换金额。通知与交易异步字段表也不执行强校验；通知入账仍保留签名、项目/原单关联、金额和幂等检查。版本1.0.0和双头不变。通知表字段强校验已按用户明确回复移除，保留账务事务约束。验收覆盖有效签名的缺字段/类型变化/负数及多位金额/嵌套值、新字段及通知字段缺失，原请求仍严格；三语言及现有JDK8/11/17/21复查后打包。
