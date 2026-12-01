# Java订阅支付Demo方案（原提案存档）

> 2026-11-11：用户已批准实施，并进一步明确只验证现有JDK 8、11、17、21，不准备隔离环境。以下14主版本安排为原提案历史，已由该指令及subscription-java-demo-spec.md替代；当前状态和验证以新spec/报告为准。

日期：2026-11-11。状态：方案阶段，未开始新Demo开发、未修改现有Skill/Demo或dist。目标：补齐独立Java Demo，同时发送两个请求头，使用一套Java 8基线源码及产物覆盖JDK 8–21。延续当前约定，Skill及新Demo版本为1.0.0，来源标识仍为hfss/1.0.0。

## 1. 原Java Demo复查

本轮直接核对`docs/official-docs/java demo.zip`的POM、主动调用类清单和无凭据工具源码；未执行原生产main，未读取其凭据JSON资源。

| 发现 | 证据 | 新Demo处理 |
| --- | --- | --- |
| POM设置source/target=1.8，但未提供8–21运行矩阵 | 原pom.xml第15–16行；现有原RSA工具仅有Java21互通记录 | 语言、API、依赖、构建工具及实际运行分别验收 |
| 三参数httpPost(url, headers, json)丢弃headers | 锁定HttpClientUtils.java第92–93行将headers位置传成null | 新建明确的Transport.post(path, body, headers)，公共层生成双头，真实HTTPS抓包验证 |
| 主动接口仅7个 | SubscriptionOpen/Query、MultiperiodQuery/Close、BillQuery/Refund/RefundQuery | 补齐现有合同定义的12接口 |
| 依赖Fastjson1.2.62、HttpClient4.5.5、Spring Boot1.5.11、Hutool5.8.27 | 原POM依赖列表 | 独立Maven工程，不沿用整个旧框架依赖图；旧Fastjson仅作离线协议oracle |
| 敏感加密异常返回明文、验签失败仍ACK、响应验签仅打印结果 | RsaUtils.encrypt、CommonAsynResultController、主动调用类 | 加密/验签失败中止，通知事务提交成功后才ACK |
| 开通流水由B+32位UUID组成33位 | 原SubscriptionOpen.java第27行 | 依接口文档检查32位上限，保留调用方流水，不自行截断 |

POM中source/target=1.8只证明声明了语言/字节码目标，不证明没有引用新版JDK API，也不能证明依赖或整个原工程能在JDK21运行。原Spring Boot版本文档没有给出本项目JDK21验证结论，不能据此扩张支持范围。

## 2. 功能范围

与当前PHP/Python Demo一致：12个主动接口、5类后台推送、2类交易异步字段校验；第15项“存量绑卡用户上送”继续排除。

主动方法为openSubscription、querySubscription、queryMultiperiod、queryBill、stopSubscription、stopBill、previewTemplate、queryTemplate、refund、queryRefund、recordSms、createTemplate。沿用锁定字段合同及原始路径，不把原Demo未覆盖的5接口说成已有官方Java调用实证。

包括默认mock、显式live配置、12接口CLI示例、完整离线流程、通知接收、持久化幂等、待关联重放与查单补偿示例。金额和流水保持String，金额运算用精确分单位；保留状态域、短信成功回执、跨通知退款映射等现有规则。

未知交易异步传输继续隔离：/notify/subscription和/notify/refund返回501，提供字段校验与查单补偿；/return不改支付状态。正式联调仍需要真实项目配置及尚缺的官方协议说明。

## 3. 两个请求头

```http
Content-Type: application/json; charset=UTF-8
jpt-x-skill-source: hfss/1.0.0
jpt-x-skill-huifu_id: <本次请求外层公共sys_id的原值>
```

公共Config → 业务Client构建信封 → RequestHeaders → HTTP Transport，12个主动方法共用这一条发送路径。

- 来源头保持显式Config > HUIFU_SKILL_SOURCE > 随包版本默认值的优先级。
- 系统标识头直接取同次信封sys_id；无独立配置、无覆盖入口，不取product_id、project_no或通知huifu_id。
- 保留大小写、前导零和字符串0。沿用现有两个Demo的sys_id头值校验与32字节上限，非法值报错，不trim/转数值/改编码后发送。
- 发送前校验两个头存在、唯一、非空；头名的下划线必须保留，大小写变体视为同一头；系统标识头与信封sys_id严格一致。
- 头名不写入data或外层JSON；原公共sys_id仍在信封。新增头不改变data及其签名。
- HTTP适配器必须实际发送收到的headers；不能复制原工具丢头重载。接口返回、平台推送和ACK不要求平台新增这两个头。

## 4. JDK兼容技术路线

建议一个无框架Maven模块，核心不依赖Spring Boot、Servlet API或Lombok。已有Spring项目可调用公共Client/Handler；Demo不绑定具体业务框架版本。

| 层 | 建议 | 兼容要求 |
| --- | --- | --- |
| 语言和标准API | Java 8语法、java.time、java.util.Base64、JCA/JCE、JDBC | 自有class目标major=52；不用var/record、List.of、Files.readString等后续API，不使用sun.*或未公开反射API |
| HTTP | Apache HttpClient 5.x中Java8兼容的稳定版，Classic客户端 | 锁定具体版本及传递依赖；禁用自动重试、重定向，保留TLS证书/主机校验与超时；不使用JDK11才提供的java.net.http.HttpClient |
| JSON | Jackson 2.x核心组件、明确的CanonicalJson规范化层 | 依赖基线Java8；不引入Jackson3或额外要求更高JDK的模块；默认序列化不能直接充当签名规范化 |
| RSA | JDK标准SHA256withRSA及RSA/ECB/PKCS1Padding | PKCS8私钥/SPKI公钥，UTF-8、Base64，失败不回退明文 |
| 开发回调服务 | JDK提供的com.sun.net.httpserver.HttpServer | 使用有文档的API；完整JDK8–21，JDK9+存在jdk.httpserver模块；不承诺任意裁剪jlink运行时 |
| 通知仓储 | JDBC+Xerial SQLite JDBC的Java8兼容稳定版 | 事务收件箱/业务变更、唯一键/并发/回滚/重放；保留驱动服务注册及原生库资源 |
| 测试 | JUnit 5的Java8兼容分支、Maven Surefire/Failsafe | 测试代码也用Java8 API；verify必须实际执行单测和集成测试，不以零测试通过验收 |
| 构建 | 固定Maven 3.9.x Wrapper及Java8兼容的插件版本 | 首选与当前仓库构建习惯一致；不改全局JAVA_HOME/Maven安装 |

本轮查到的兼容证据：HttpClient5.5.1发布标签POM明确source/target=1.8；Jackson官方说明2.x基线为Java8、3.x提高到17；Xerial当前POM基线release=8并含Java9多版本资源；JUnit5.13.4要求Java8或更高。它们支持选型方向，但不代替具体依赖版本、传递依赖和产物实测。开发时固定完整版本号并记录dependency:tree、文件哈希和许可证，不使用SNAPSHOT/浮动版本，也不为兼容而无条件选用原旧依赖。

编译配置采用maven.compiler.release=8，锁定支持该机制的maven-compiler-plugin（3.13.0起可在JDK8转换为source/target，JDK9+使用--release）。在JDK21编译时，--release 8同时限制语法、目标字节码和公开API，弥补只设source/target的不足。自有源码不引入module-info.java；依赖若为Multi-Release JAR，按各JDK实际加载路径检查，不能把其合法高版本分区误判为Java8不兼容。

TLS至少验证TLS1.2路径，不通过关闭证书校验来解决旧JDK证书库差异。JDK支持声明记录具体发行版、补丁版本和测试OS；不将“Java8基线”扩大成任意历史8u补丁、任意发行版或任意OS均已验证。

## 5. 结构与复用

拟新增`demos/java-subscription-pay/`：pom.xml、Maven Wrapper、src/main/java、src/main/resources、src/test/java、fixtures、README、LICENSE和.env.example。

代码按Config/RequestHeaders、CanonicalJson/Rsa、ContractRegistry/Validator、SubscriptionClient/Transport、NotificationHandler/Inbox和CLI组织。资源包含contracts.json、version.json及规范化向量；启动与运行不依赖仓库维护目录或PHP/Python运行时。

复用的是协议合同及测试事实，不机械翻译原Java示例：

1. 扩展现有字段生成器，将同一353业务字段、6公共字段、21行错误资料输出到Java资源；独立校验器检查三份合同一致。
2. 规范化保持UTF-16键序、对象null省略、列表null保留、原JSON字符串、控制字符转义和严格整数边界，拒绝重复键等歧义。
3. 同步响应先验签，再核对请求流水/日期/项目/账单等；推送仅做一次表单解码，验resp_data原字符串。
4. 通知幂等以已核实原单与尝试/退款流水为依据，同事务提交接收记录和业务变化后才ACK；未知原单或未确认别名保持pending。
5. CLI提供example、flow、serve、replay；默认合成数据与临时密钥，真实调用需显式live和实际请求文件。
6. Skill更新Java接入及语言矩阵，明确新Demo完整覆盖；保留原官方Java示例仅7接口的历史证据，不改其锁定源。

## 6. 验收矩阵

把“源码能构建”和“同一产物能运行”分开验证，避免每个JDK重新编译掩盖最终发布包不兼容。

| 层次 | JDK | 必须执行 |
| --- | --- | --- |
| 完整构建与功能 | 8、11、17、21 | 固定Maven/插件下mvn verify；全部12接口、双头、密码学、5推送、持久化并发/回滚/重放、CLI/HTTP回调及示例 |
| 连续版本运行 | 8–21全部14个主版本 | 用同一份Java8目标产物和依赖，执行实际运行合同测试；涵盖全部接口Mock、规范化/RSA、HTTPS双头与证书校验、SQLite事务、通知与回放 |
| 协议互通 | 新Java+原Java工具+PHP+Python | 固定5组规范化向量逐字节；新Java与PHP/Python双向签验、互解密；原Fastjson工具只在隔离测试依赖内作为oracle |
| 独立交付 | 解压目录/仓库外 | 资源加载、依赖完整性、12示例、flow/serve/replay；包内SHA和provenance核验 |

当前机器已执行java -version确认可用：Temurin8u442、11.0.26、17.0.14、21.0.6；Maven3.9.9。这是环境探查，不是新Demo通过测试的证据。开发阶段将使用明确记录的补丁版本验收。

9、10、12、13、14、15、16、18、19、20尚未准备：拟使用发行方归档分发的隔离运行环境，核对下载哈希，记录版本/发行方/OS，不替换当前默认JDK。这些版本的测试不能因非LTS而省略后仍声称“8–21全部实测”。若个别环境无法取得，报告明确列为未验证，并将正式支持声明限定在实际完成矩阵内；不能自动降低通过条件。

重点反例：原重载丢头、两个sys_id不一致、来源覆盖影响系统头、大小写重复头、前导零丢失、CR/LF注入；错误响应签名、改金额、重复JSON键、浮点、重复/乱序推送、事务失败提前ACK、退款别名未确认、自动重试或重定向。测试使用临时密钥与本地HTTPS接收端，不触发真实资金操作。

## 7. 实施顺序与交付

1. 方案通过后，将本计划细化为Java开发spec，复核依赖与测试矩阵；固定版本/下载证据。
2. 完成基础配置、双头、合同加载、JSON/RSA和12接口，先过JDK8/21构建与传输测试。
3. 完成5推送、事务仓储、补偿重放及CLI，补齐11/17与全部14主版本运行测试。
4. 三语言互通、Skill三语言复审、仓库规定门禁、独立解压运行与证据记录。
5. dist交付源码包`java-subscription-pay-1.0.0.zip`及可运行包`java-subscription-pay-1.0.0-bin.zip`，附SHA256/provenance。可运行包采用主JAR+lib依赖+启动脚本，保留第三方原JAR的服务注册、多版本分区、SQLite原生资源和许可证；不把原Java资源中的凭据打入包，也不把Demo塞进Skill ZIP。Skill包同步更新，版本不变。

先把JDK8/21兼容作为开发入口门禁，可尽早暴露API/依赖错误；完整交付以矩阵实际完成为准。本轮不启动以上开发步骤。

## 8. 方案自审

- 覆盖12主动/5推送和第15项排除，未因原Java仅7示例缩减范围。
- 两头在公共链路且核验外层sys_id，针对本次发现的旧HTTP重载丢头设实测反例。
- JDK8基线同时约束代码、依赖、构建插件和测试框架；明确构建与运行是两类证据。
- 14主版本运行验收与4个LTS完整构建分开；现有环境不冒充尚未开发的Demo测试结果。
- SQLite原生依赖、Multi-Release JAR、JDK模块、TLS信任库等兼容点已有验收位置。
- 已知交易异步、ICS别名、原文差异沿用当前spec边界，不虚构协议补齐。
- 待开发阶段确定的是具体依赖补丁及中间JDK归档环境，无已发现的架构阻断项。

## 9. 外部依据

- [Maven编译目标与release说明](https://maven.apache.org/guides/mini/guide-java-target.html)：release约束语言/字节码/API，Compiler Plugin3.13起的JDK8行为。
- [Maven版本与JDK要求](https://maven.apache.org/docs/history.html)：3.9系列支持Java8；Maven4当前要求Java17。
- [JDK HttpClient API](https://docs.oracle.com/en/java/javase/21/docs/api/java.net.http/java/net/http/HttpClient.html)：Since 11。
- [HttpClient5.5.1发布POM](https://raw.githubusercontent.com/apache/httpcomponents-client/rel/v5.5.1/pom.xml)：Java8编译基线。
- [HttpClientBuilder官方实现](https://github.com/apache/httpcomponents-client/blob/master/httpclient5/src/main/java/org/apache/hc/client5/http/impl/classic/HttpClientBuilder.java)：禁用自动重试/重定向的显式入口。
- [Jackson3迁移文档](https://github.com/FasterXML/jackson/blob/main/jackson3/MIGRATING_TO_JACKSON_3.md)：2.x与3.x的JDK基线差异。
- [Xerial SQLite JDBC POM](https://raw.githubusercontent.com/xerial/sqlite-jdbc/master/pom.xml)：Java8基线、多版本资源、驱动服务及原生资源；当前分支是证据，不直接选其SNAPSHOT作为Demo依赖。
- [JUnit5.13.4用户指南](https://docs.junit.org/5.13.4/user-guide/)：Java8或更高运行要求。
- [原Spring Boot1.5.11系统要求](https://docs.spring.io/spring-boot/docs/1.5.11.RELEASE/reference/html/getting-started-system-requirements.html)：原框架年代的基线说明，不能代替本项目JDK21测试。
