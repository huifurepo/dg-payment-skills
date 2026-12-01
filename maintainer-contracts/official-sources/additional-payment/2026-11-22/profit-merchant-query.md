<style>
.request-method{
  padding: 4px 8px;
  margin-right: 8px;
  color: #fff;
  font-weight:700;
  font-size: 12px;
  border-radius:4px
}
.post-method {
  background-color: #fa8c16;
}
.get-method {
  background-color: #4caf50;
}
table th:first-of-type {
    width: 17%;
}
table th:nth-of-type(2) {
    width: 15%;
}
table th:nth-of-type(3) {
    width: 8%;
}
table th:nth-of-type(4) {
    width: 5%;
}
table th:nth-of-type(5) {
    width: 5%;
}
table th:nth-of-type(6) {
 width: 49%;
}
</style>
## 商户分润月/日汇总数据查询

<span class="request-method post-method">POST</span>https://api.huifu.com/v2/profit/mer/query

*最近更新时间：2026.09.09*
### 应用场景
* 接口用于服务商下直属商户或下级服务商直属商户的月/日分润数据查询
* 当月完成的交易，次月2日15:00后可查询月汇总
* 当日完成的交易，次日15:00后可查询日汇总
* 期间可能会存在汇付重跑分润数据的情况，如您收到的分润与接口查询到的数据不一致，可重新调用接口查询最新数据
* <font color="red">“分润明细下载地址”将在2025年12月31日关闭，在此期间如需下载明细，可前往“按渠道商查询分润汇总”接口下载明细，后续将新增“分润明细”接口用于查询/下载明细。</font>

### 接口说明
* 支持格式：JSON
* 加签验签说明：请参考[接入指引-开发指南](https://paas.huifu.com/open/doc/guide/#/api_v2jqyq)

### 公共参数

* 公共请求参数

| 参数       | 中文名   | 定义   | 长度 | 必填 | 说明                                                         |
| :--------- | :------- | :----- | :------- | :--- | :------------------- |
| sys_id     | 系统号   | String | 32       | Y    | 渠道商/商户的huifu_id <br />（1）当主体为渠道商时，此字段填写渠道商huifu_id； <br/>（2）当主体为直连商户时，此字段填写商户huifu_id；<br/><font color="green">示例值：6666000123120000</font> |
| product_id | 产品号   | String | 32       | Y    | 汇付分配的产品号，<font color="green">示例值：MCS</font>       |
| sign       | 加签结果 | String | 512      | Y    | [接口加签验签说明](https://paas.huifu.com/open/doc/guide/#/api_v2jqyq) |
| data       | 数据     | Json   |          | Y    | 业务请求参数，具体值参考API文档                              |

* 公共返回参数

| 参数 | 中文名     | 定义   | 长度 | 必填 | 说明                                                         |
| :--- | :--------- | :----- | :------- | :--- | :----------------------------------------------------------- |
| sign | 签名       | String | 512      | Y    | [接口加签验签说明](https://paas.huifu.com/open/doc/guide/#/api_v2jqyq) |
| data | 响应内容体 | Json   |          | N    | 业务返回参数    

### **请求参数**

**data**

| 参数                     | 中文名                 | <div style="width: 40pt">定义</div>     | <div style="width: 25pt">长度</div> | 必填 | 说明                                                         |
| :----------------------- | :--------------------- | :----- | :--- | :------- | :---------- |
| req_seq_id | 请求流水号 | String | 32 | Y | 请求流水号，当天唯一； |
| req_date | 请求日期 | String | 8 | Y | 日期格式：yyyyMMdd，以北京时间为准； |
| upper_huifu_id | 上级商户号 | String | 32 | Y | 渠道号或一级代理商号 |
| huifu_id | 汇付商户号 | String | 32 | N | 汇付分配的商户号 |
| file_type | 文件类型 | String | 16 | Y | 枚举。M-按月查询（输入的日期条件无效），D-按日查询（输入的月份条件无效）。 |
| start_profit_month | 分润开始月份 | String | 6 | N | 月份格式：yyyyMM，不传默认查询上月。开始和结束月份跨度最大365天 |
| end_profit_month | 分润结束月份 | String | 6 | N | 月份格式：yyyyMM，不传默认查询上月。开始和结束月份跨度最大365天 |
| start_profit_date | 分润开始日期 | String | 8 | N | 日期格式：yyyyMMdd，不传默认查询昨日。开始和结束日期跨度最大365天 |
| end_profit_date | 分润结束日期 | String | 8 | N | 日期格式：yyyyMMdd，不传默认查询昨日。开始和结束日期跨度最大365天 |
| page_size | 每页条数 | String | 8 | N | 最大100。不传默认50 |
| page_num | 分页页码 | String | 8 | N | 从1开始。不传默认1 |


#### 请求示例

```json
{
  "req_seq_id": "2022012614120615001",
  "req_date": "20220125",
  "upper_huifu_id": "666600011111100",
  "huifu_id": "6666000123123123",
  "file_type": "M",
  "start_profit_month": "202501",
  "end_profit_month": "202501",
  "start_profit_date": "20250101",
  "end_profit_date": "20250101",
  "page_size": "10",
  "page_num": "1"
}

```
### 返回参数


#### 同步返回参数

| 参数                     | 中文名                 | <div style="width: 40pt">定义</div>     | <div style="width: 25pt">长度</div> | 必填 | 说明                                                         |
| :----------------------- | :--------------------- | :----- | :--- | :------- | :---------- |
| resp_code | 业务响应码 | String | 8 | Y | [业务响应码](https://paas.huifu.com/open/doc/api/#/csfl/api_csfl_ywm)；<font color="green">示例值：00000000</font> |
| resp_desc | 业务响应信息 | String | 256 | Y | [业务响应信息](https://paas.huifu.com/open/doc/api/#/csfl/api_csfl_ywm)；<font color="green">示例值：处理成功</font> |
| total_count | 结果总条数 | String | 14 | N | <font color="green">示例值：10</font> |
| <span class="extend f3fd1ebd_ac67_4ef8_9aa6_07c7930787db">profit_month_list</span> | 月分润结果列表 | Array |  | N | jsonArray格式字符串 |
| <span class="extend b2d5304b_fc4d_4847_aef7_4a71e11f68d9">profit_date_list</span> | 日分润结果列表 | Array |  | N | jsonArray格式字符串 |

<!-- extend:start -->
<!-- div:extend-table f3fd1ebd_ac67_4ef8_9aa6_07c7930787db-table -->
| 参数                 | 中文名        | 定义     | 长度 | 必填 | 说明                                                                                               |
| :---------------- | :------------------- | :----- | :--- | :------- | :----------------------------------------------------------- |
| profit_month | 分润所属月份 | String | 6 | Y | 格式：yyyyMM；<font color="green">示例值：202501</font> |
| upper_huifu_id | 上级商户号 | String | 32 | Y | 渠道号；<font color="green">示例值：6666000103122211</font> |
| upper_huifu_name | 上级商户名称 | String | 255 | N | 渠道名称<font color="green">示例值：汇付测试服务商</font> |
| huifu_id | 汇付商户号 | String | 32 | Y | 渠道与一级代理商的直属商户ID<font color="green">示例值：6666000103122222</font> |
| huifu_name | 商户名称 | String | 255 | N | <font color="green">示例值：汇付测试商户</font> |
| short_name | 商户简称 | String | 255 | N | <font color="green">示例值：汇付测试商户</font> |
| pay_type | 支付方式 | String | 16 | N | g01-开户费，g02-全域资金管理，g03-余额支付，g04-银行大额支付，g05-分账，g06-钱包，g07-灵工支付，01-刷卡，02-银联二维码，03-银联统一支付，04-微信，05-支付宝，06-数字货币，07-网银，08-快捷，10-代扣，11-手机wap支付，25-抖音支付，13-其他，settle-结算，SURROGATE-代发，ENCHASHMENT-取现，Fq-分期；<font color="green">示例值：g01</font> |
| totla_amt | 总分润金额 | String | 14 | Y | 单位元，保留2位小数；<font color="green">示例值：10.00</font> |
| payable_total_amt | 应发总分润金额 | String | 14 | Y | 单位元，保留2位小数；<font color="green">示例值：10.00</font> |
| agent_id | 一级代理商客户号 | String | 32 | N | <font color="green">示例值：6666000103122233</font> |
| agent_name | 一级代理商客名称 | String | 255 | N | <font color="green">示例值：汇付测试代理商</font> |
| profit_amt | 参与分润的交易金额 | String | 14 | Y | 单位元，保留2位小数；<font color="green">示例值：10.00</font> |
| profit_count | 参与分润的交易笔数 | String | 14 | Y | <font color="green">示例值：10</font> |
| profit_ref_amt | 参与分润的退款交易金额 | String | 14 | Y | 单位元，保留2位小数；<font color="green">示例值：10.00</font> |
| profit_ref_count | 参与分润的退款交易笔数 | String | 14 | Y | <font color="green">示例值：10</font> |
| un_profit_amt | 不参与分润的交易金额 | String | 14 | Y | 单位元，保留2位小数；<font color="green">示例值：10.00</font> |
| un_profit_count | 不参与分润的交易笔数 | String | 14 | Y | <font color="green">示例值：10</font> |
| un_profit_ref_amt | 不参与分润的退款交易金额 | String | 14 | Y | 单位元，保留2位小数；<font color="green">示例值：10.00</font> |
| un_profit_ref_count | 不参与分润的退款交易笔数 | String | 14 | Y | <font color="green">示例值：10</font> |
| download_url | 分润明细下载地址 | String | 512 | N | 分润明细下载地址，文件为zip格式，解压后包含多个csv文件；<font color="red">下载链接一周内有效；</font><font color="green">示例值：https://jarvisfile-test.oss-cn-shanghai.aliyuncs.com/app-cc014b04-ef0d-4a57-85c6-8e85b4681eaf/saturnfile/2a9bf114865d4bcf8a26096f015c2360/6666000104558835_HUIFENQI_%E5%8F%96%E7%8E%B0_20250427.zip</font><br><font color="red">“分润明细下载地址”将在2025年12月31日关闭，在此期间如需下载明细，可前往“按渠道商查询分润汇总”接口下载明细，后续将新增“分润明细”接口用于查询/下载明细。</font> |
<!-- extend:end -->

<!-- extend:start -->
<!-- div:extend-table b2d5304b_fc4d_4847_aef7_4a71e11f68d9-table -->
| 参数                 | 中文名        | 定义     | 长度 | 必填 | 说明                                                                                               |
| :---------------- | :------------------- | :----- | :--- | :------- | :----------------------------------------------------------- |
| profit_date | 分润归属日期 | String | 8 | Y | 格式：yyyyMMdd；<font color="green">示例值：20250101</font> |
| upper_huifu_id | 上级商户号 | String | 32 | Y | 渠道号；<font color="green">示例值：6666000103122211</font> |
| upper_huifu_name | 上级商户名称 | String | 255 | N | 渠道名称；<font color="green">示例值：汇付测试服务商</font> |
| huifu_id | 商户号 | String | 32 | Y | 渠道与一级代理商的直属商户ID；<font color="green">示例值：6666000103122222</font> |
| huifu_name | 商户名称 | String | 255 | N | <font color="green">示例值：汇付测试商户</font> |
| short_name | 商户简称 | String | 255 | N | <font color="green">示例值：汇付测试商户</font> |
| pay_type | 支付方式 | String | 16 | N | g01-开户费，g02-全域资金管理，g03-余额支付，g04-银行大额支付，g05-分账，g06-钱包，g07-灵工支付，01-刷卡，02-银联二维码，03-银联统一支付，04-微信，05-支付宝，06-数字货币，07-网银，08-快捷，10-代扣，11-手机wap支付，25-抖音支付，13-其他，settle-结算，SURROGATE-代发，ENCHASHMENT-取现，Fq-分期；<font color="green">示例值：g01</font> |
| totla_amt | 总分润金额 | String | 14 | Y | 当日每笔交易的总分润金额汇总；单位元，保留2位小数；<font color="green">示例值：10.00</font> |
| payable_total_amt | 应发总分润金额 | String | 14 | Y | 当日每笔交易的应发总分润金额汇总；单位元，保留2位小数；<font color="green">示例值：10.00</font> |
| profit_open_flag | 日结分润开启状态 | String | 16 | Y | Y：开启，N：关闭；<font color="green">示例值：N</font> |
| agent_id | 一级代理商号 | String | 32 | Y | <font color="green">示例值：6666000103122233</font> |
| agent_name | 一级代理商名称 | String | 255 | Y | <font color="green">示例值：汇付测试代理商</font> |
| profit_amt | 参与分润的交易金额 | String | 14 | Y | 单位元，保留2位小数；<font color="green">示例值：10.00</font> |
| profit_count | 参与分润的交易笔数 | String | 14 | Y | <font color="green">示例值：10</font> |
| profit_ref_amt | 参与分润的退款交易金额 | String | 14 | Y | 单位元，保留2位小数；<font color="green">示例值：10.00</font> |
| profit_ref_count | 参与分润的退款交易笔数 | String | 14 | Y | <font color="green">示例值：10</font> |
| un_profit_amt | 不参与分润的交易金额 | String | 14 | Y | 单位元，保留2位小数；<font color="green">示例值：10.00</font> |
| un_profit_count | 不参与分润的交易笔数 | String | 14 | Y | <font color="green">示例值：10</font> |
| un_profit_ref_amt | 不参与分润的退款交易金额 | String | 14 | Y | 单位元，保留2位小数；<font color="green">示例值：10.00</font> |
| un_profit_ref_count | 不参与分润的退款交易笔数 | String | 14 | Y | <font color="green">示例值：10</font> |
| download_url | 分润明细下载地址 | String | 512 | N | 分润明细下载地址，文件为zip格式，解压后包含多个csv文件；<font color="red">下载链接一周内有效；</font><font color="green">示例值：https://jarvisfile-test.oss-cn-shanghai.aliyuncs.com/app-cc014b04-ef0d-4a57-85c6-8e85b4681eaf/saturnfile/2a9bf114865d4bcf8a26096f015c2360/6666000104558835_HUIFENQI_%E5%8F%96%E7%8E%B0_20250427.zip</font><br><font color="red">“分润明细下载地址”将在2025年12月31日关闭，在此期间如需下载明细，可前往“按渠道商查询分润汇总”接口下载明细，后续将新增“分润明细”接口用于查询/下载明细。</font> |
<!-- extend:end -->


##### 返回示例

###### 成功示例
```json
{
  "resp_code": "00000000",
  "resp_desc": "成功",
  "total_count": "10",
  "profit_month_list": [
    {
      "profit_month": "202501",
      "upper_huifu_id": "6666000123123123",
      "upper_huifu_name": "汇付测试服务商",
      "huifu_id": "6666000123123123",
      "huifu_name": "汇付测试商户",
      "short_name": "汇付测试商户",
      "pay_type": "ut E",
      "totla_amt": "100",
      "payable_total_amt": "10",
      "agent_id": "6666000103122222",
      "agent_name": "汇付测试服务商",
      "profit_amt": "10",
      "profit_count": "10",
      "profit_ref_amt": "10",
      "profit_ref_count": "10",
      "un_profit_amt": "10",
      "un_profit_count": "10",
      "un_profit_ref_amt": "10",
      "un_profit_ref_count": "10",
      "download_url": "deserunt fugiat proident nisi esse"
    },
    {
      "profit_month": "202501",
      "upper_huifu_id": "6666000123123123",
      "upper_huifu_name": "汇付测试服务商",
      "huifu_id": "6666000123123123",
      "huifu_name": "汇付测试商户",
      "short_name": "汇付测试商户",
      "pay_type": "quis des",
      "totla_amt": "100",
      "payable_total_amt": "10",
      "agent_id": "6666000103122222",
      "agent_name": "汇付测试服务商",
      "profit_amt": "10",
      "profit_count": "10",
      "profit_ref_amt": "10",
      "profit_ref_count": "10",
      "un_profit_amt": "10",
      "un_profit_count": "10",
      "un_profit_ref_amt": "10",
      "un_profit_ref_count": "10",
      "download_url": "est aute ullamco quis"
    },
    {
      "profit_month": "202501",
      "upper_huifu_id": "6666000123123123",
      "upper_huifu_name": "汇付测试服务商",
      "huifu_id": "6666000123123123",
      "huifu_name": "汇付测试商户",
      "short_name": "汇付测试商户",
      "pay_type": "commodo ut min",
      "totla_amt": "100",
      "payable_total_amt": "10",
      "agent_id": "6666000103122222",
      "agent_name": "汇付测试服务商",
      "profit_amt": "10",
      "profit_count": "10",
      "profit_ref_amt": "10",
      "profit_ref_count": "10",
      "un_profit_amt": "10",
      "un_profit_count": "10",
      "un_profit_ref_amt": "10",
      "un_profit_ref_count": "10",
      "download_url": "sit esse adipisicing"
    },
    {
      "profit_month": "202501",
      "upper_huifu_id": "6666000123123123",
      "upper_huifu_name": "汇付测试服务商",
      "huifu_id": "6666000123123123",
      "huifu_name": "汇付测试商户",
      "short_name": "汇付测试商户",
      "pay_type": "par",
      "totla_amt": "100",
      "payable_total_amt": "10",
      "agent_id": "6666000103122222",
      "agent_name": "汇付测试服务商",
      "profit_amt": "10",
      "profit_count": "10",
      "profit_ref_amt": "10",
      "profit_ref_count": "10",
      "un_profit_amt": "10",
      "un_profit_count": "10",
      "un_profit_ref_amt": "10",
      "un_profit_ref_count": "10",
      "download_url": "id consectetur Lorem cupidatat"
    }
  ],
  "profit_date_list": [
    {
      "profit_date": "20250101",
      "upper_huifu_id": "6666000103122211",
      "upper_huifu_name": "汇付测试服务商",
      "huifu_id": "6666000123123123",
      "huifu_name": "汇付测试商户",
      "short_name": "汇付测试商户",
      "pay_type": "exercitation ",
      "totla_amt": "10",
      "payable_total_amt": "10",
      "profit_open_flag": "Y",
      "agent_id": "6666000103122222",
      "agent_name": "汇付测试服务商",
      "profit_amt": "10",
      "profit_count": "10",
      "profit_ref_amt": "10",
      "profit_ref_count": "10",
      "un_profit_amt": "10",
      "un_profit_count": "10",
      "un_profit_ref_amt": "10",
      "un_profit_ref_count": "10",
      "download_url": "10"
    },
    {
      "profit_date": "20250101",
      "upper_huifu_id": "6666000103122211",
      "upper_huifu_name": "汇付测试服务商",
      "huifu_id": "6666000123123123",
      "huifu_name": "汇付测试商户",
      "short_name": "汇付测试商户",
      "pay_type": "cupida",
      "totla_amt": "10",
      "payable_total_amt": "10",
      "profit_open_flag": "Y",
      "agent_id": "6666000103122222",
      "agent_name": "汇付测试服务商",
      "profit_amt": "10",
      "profit_count": "10",
      "profit_ref_amt": "10",
      "profit_ref_count": "10",
      "un_profit_amt": "10",
      "un_profit_count": "10",
      "un_profit_ref_amt": "10",
      "un_profit_ref_count": "10",
      "download_url": "10"
    },
    {
      "profit_date": "20250101",
      "upper_huifu_id": "6666000103122211",
      "upper_huifu_name": "汇付测试服务商",
      "huifu_id": "6666000123123123",
      "huifu_name": "汇付测试商户",
      "short_name": "汇付测试商户",
      "pay_type": "voluptate mol",
      "totla_amt": "10",
      "payable_total_amt": "10",
      "profit_open_flag": "Y",
      "agent_id": "6666000103122222",
      "agent_name": "汇付测试服务商",
      "profit_amt": "10",
      "profit_count": "10",
      "profit_ref_amt": "10",
      "profit_ref_count": "10",
      "un_profit_amt": "10",
      "un_profit_count": "10",
      "un_profit_ref_amt": "10",
      "un_profit_ref_count": "10",
      "download_url": "10"
    },
    {
      "profit_date": "20250101",
      "upper_huifu_id": "6666000103122211",
      "upper_huifu_name": "汇付测试服务商",
      "huifu_id": "6666000123123123",
      "huifu_name": "汇付测试商户",
      "short_name": "汇付测试商户",
      "pay_type": "dolor adipi",
      "totla_amt": "10",
      "payable_total_amt": "10",
      "profit_open_flag": "Y",
      "agent_id": "6666000103122222",
      "agent_name": "汇付测试服务商",
      "profit_amt": "10",
      "profit_count": "10",
      "profit_ref_amt": "10",
      "profit_ref_count": "10",
      "un_profit_amt": "10",
      "un_profit_count": "10",
      "un_profit_ref_amt": "10",
      "un_profit_ref_count": "10",
      "download_url": "10"
    },
    {
      "profit_date": "20250101",
      "upper_huifu_id": "6666000103122211",
      "upper_huifu_name": "汇付测试服务商",
      "huifu_id": "6666000123123123",
      "huifu_name": "汇付测试商户",
      "short_name": "汇付测试商户",
      "pay_type": "et deserunt",
      "totla_amt": "10",
      "payable_total_amt": "10",
      "profit_open_flag": "Y",
      "agent_id": "6666000103122222",
      "agent_name": "汇付测试服务商",
      "profit_amt": "10",
      "profit_count": "10",
      "profit_ref_amt": "10",
      "profit_ref_count": "10",
      "un_profit_amt": "10",
      "un_profit_count": "10",
      "un_profit_ref_amt": "10",
      "un_profit_ref_count": "10",
      "download_url": "10"
    }
  ]
}

```
