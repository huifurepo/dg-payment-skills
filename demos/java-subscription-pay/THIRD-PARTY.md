# 第三方依赖


| 运行组件 | 版本 | 项目及许可证 |
| --- | --- | --- |
| jackson-core | 2.21.2 | https://github.com/FasterXML/jackson-core — Apache-2.0 |
| httpclient5 | 5.5.2 | https://hc.apache.org/ — Apache-2.0 |
| httpcore5、httpcore5-h2 | 5.3.6 | https://hc.apache.org/ — Apache-2.0 |
| slf4j-api、slf4j-nop | 2.0.17 | https://www.slf4j.org/license.html — MIT |

构建/测试使用Apache Maven3.9.9、Wrapper3.3.4及Apache Maven插件（Apache-2.0）；JUnit Jupiter5.14.4/Platform1.14.4（EPL-2.0）、OpenTest4J1.3.0（Apache-2.0）、API Guardian1.1.2（Apache-2.0）。测试依赖不随运行包分发。原Fastjson1.2.62/Hutool只由维护脚本用于协议oracle互通，不进入新Demo依赖或发布包。
