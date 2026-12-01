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
## 电子回单查询

<span class="request-method post-method">POST</span>https://api.huifu.com/v2/trade/payment/getelectronicreceipt

*最近更新时间：2026.11.19*
### 应用场景
客户在交易完成后可以获得该笔交易的电子回单，用作凭证提供给自己的用户。可以通过接口和控台获得该笔交易的电子回单。

**适用对象**    
需要通过接口方式获取电子回单的渠道商、SAAS服务商。

**适用场景**   
![](https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/opps/imgs/dianzihuidan/%E7%94%B5%E5%AD%90%E5%9B%9E%E5%8D%95-%E6%A1%88%E4%BE%8B1.png)   
以上场景可以支持两种类型的电子回单：
- 支持向电商平台提供一张电子回单，展示100元订单金额及交易手续费；
- 支持为两个分账接收方分别生成电子回单，分别是90元与10元，不显示交易手续费；

如有更多场景可以咨询支持人员。

### 接口说明
* 支持格式：JSON
* 加签验签说明：请参考[接入指引-开发指南](https://paas.huifu.com/docs/start/#/api_v2jqyq)

### **公共参数**

* 公共请求参数

| 参数       | 中文名   | 定义   | 长度 | 必填 | 说明                                                         |
| :--------- | :------- | :----- | :------- | :--- | :------------------- |
| sys_id     | 系统号   | String | 32       | Y    | 渠道商/商户的huifu_id <br />（1）当主体为渠道商时，此字段填写渠道商huifu_id； <br/>（2）当主体为直连商户时，此字段填写商户huifu_id；<br/><font color="green">示例值：6666000123120000</font> |
| product_id | 产品号   | String | 32       | Y    | 汇付分配的产品号，<font color="green">示例值：MCS</font>       |
| sign       | 加签结果 | String | 512      | Y    | [接口加签验签说明](https://paas.huifu.com/docs/start/#/api_v2jqyq) |
| data       | 数据     | Json   |          | Y    | 业务请求参数，具体值参考API文档                              |

* 公共返回参数

| 参数 | 中文名     | 定义   | 长度 | 必填 | 说明                                                         |
| :--- | :--------- | :----- | :------- | :--- | :-------------------------------------- |
| sign | 签名       | String | 512      | Y    | [接口加签验签说明](https://paas.huifu.com/docs/start/#/api_v2jqyq) |
| data | 响应内容体 | Json   |          | N    | 业务返回参数                                                 |

### **请求参数**

**data**

| 参数                     | 中文名                 | <div style="width: 40pt">定义</div>     | <div style="width: 25pt">长度</div> | 必填 | 说明                                                         |
| :----------------------- | :--------------------- | :----- | :--- | :------- | :---------- |
| huifu_id | 商户号 | String | 32 | Y | <font color="green">示例值：6666000123123123</font> |
| template_type | 模板类型 | String | 1 | N | 1:[订单模板](#订单模板)（默认），2:[金额模板](#金额模板)，3：[收费模板](#收费模板)；4:[退款](#退款回单模板)；<font color="green">示例值：1</font> |
| show_feemat | 是否展示手续费 | String | 1 | C | 0:不展示手续费，1:展示手续费；<font color="green">示例值：0</font><br/>模板类型1或2时必填； |
| org_hf_seq_id | 交易返回的全局流水号 | String | 128 | C | 1、交易类返回的全局流水号。org_hf_seq_id与（org_req_seq_id、org_req_date、pay_type） 不能同时为空；<br/>2、结算（SETTLE）返回的结算流水编号<br/>3、灵工支付返回的电子回单流水号</br><font color="green">示例值：003500TOP2B211021163242P447ac132fd200000</font> |
| org_req_date | 原交易请求日期 | String | 8 | C | 格式:yyyyMMdd；<font color="green">示例值：20221022</font> |
| org_req_seq_id | 原交易请求流水号 | String | 128 | C | org_hf_seq_id与（org_req_seq_id、org_req_date、pay_type） 不能同时为空；<font color="green">示例值：2022012614120615001</font> |
| pay_type | 支付类型 | String | 16 | C | BALANCE_PAY：余额支付，<br/>CASHOUT：取现，<br/>QUICK_PAY：快捷支付，<br/>ONLINE_PAY：网银，<br/>SURROGATE：代发<br/>WITHHOLD_PAY：代扣<br/>WAP_PAY：手机WAP<br/>PAY_CONFIRM：交易确认<br/>TRANSFER_ACCT：大额转账(指[银行大额转账](https://paas.huifu.com/open/doc/api/#/dejy/api_dejy_yhdezz)交易)<br/>T_MICROPAY: 微信反扫<br/>A_MICROPAY: 支付宝反扫<br/>T_JSAPI: 微信公众号支付<br/>T_MINIAPP: 微信小程序支付<br/>T_APP：微信APP支付<br/>A_JSAPI: 支付宝JS支付<br/>A_NATIVE: 支付宝正扫支付<br/>T_H5：微信直连H5支付<br/>SETTLE：结算<br/>JDBT：京东白条<br/>100：刷卡<br/>Y_APP：抖音APP支付<br/>Y_H5：抖音H5支付<br/>Y_JSAPI：抖音JS支付<br/>Y_MINIAPP：抖音小程序支付<br/><font color="green">示例值：ONLINE_PAY</font><br/>注意：支付类型有值，原交易请求流水号不为空必填； <br/>选择交易确认类型时：请传入交易确认的请求流水号或全局流水号。<br/>模板类型为3、4时，忽略支付类型取值； |
| is_div | 是否分账 | String | 1 | N | 1:[分账模式电子回单](#有分账的模板)，0:非分账模式电子回单；<font color="green">示例值：1</font> <br/>注意：模板类型为“金额模板”才可以使用分账<br/>模板类型为3、4时，忽略是否分账取值； |
| payer_name | 电子回单名称显示 | String | 1 | N | A：商户名称<br/>B：机构名称,仅针对支付类型为结算、取现、代发时生效，不填时，电子回单付款方显示商户名称 |


#### 请求示例

```json
{
    "sys_id": "6666000123123123",
    "product_id": "TOP",
    "data": {
        "huifu_id": "6666000108840000",
        "show_feemat": "1",
        "org_hf_seq_id": "",
        "org_req_date": "20220629",
        "org_req_seq_id": "63124245672165376",
        "pay_type": "ONLINE_PAY"
    },
    "sign": "VvcUT0WQLfkYsg0dns2qRExUrAqTUDjYh/wOnhzHClkGgeQbhAR0e6rA02VSiC6Jrd5khQKHwUz0ksF+X0x+MGmWlwCcXyZ9FXRWEh4dRgEH9qA2wMvrLjNHhoDpUNpn18vsdQCMIw7yFs/1Z/eejZBOUSnhzCA0SqI97Gekq3yl3sriSr9eeSChFqPnFlqNKOol+dfPy8V3X3BrzKbYcSIvmJgn1fQlDrwFivf2/fW2XoHA5O6YQcOymfRtG8wIdt/tSBNrlbIkI92kTu8p8TXkvZGUh796zOtJO900DsQAcVc0xcjNiFTX8jPDP61SsUJQ3xNbSwFd6dgIAHnlGA=="
}
```
### 返回参数


#### 同步返回参数

**data**

| 参数                     | 中文名                 | <div style="width: 40pt">定义</div>     | <div style="width: 25pt">长度</div> | 必填 | 说明                                                         |
| :----------------------- | :--------------------- | :----- | :--- | :------- | :---------- |
| resp_code | 业务响应码 | String | 8 | Y | <font color="green">示例值：00000000</font> |
| resp_desc | 业务响应信息 | String | 256 | Y | <font color="green">示例值：成功</font> |
| download_url | 电子回单下载地址 | String | 256 | Y | 当为分账模式时返回的为压缩包下载链接，其他模式均为pdf文件下载链接。<br/>分账模式的电子回单下载链接有效期为3天，建议下载保存。其它电子回单下载链接永久有效。<br/><font color="green">示例值：https://ecms.cloudpnr.com/api/downloadEreceipt?ereceiptId=WUVH5wf93n&digest=793481A3F2A99675634FCEEB36585BA</font> |
| viewpdf_url | 电子回单查看地址 | String | 256 | Y | <font color="green">示例值：https://textapi.fadada.com/api2/viewContract.action?app_id=000510&v=2.0&timestamp=20220710100100&contract_id=202207100402469564&msg_digest=MjlFNzlENjVCRUUyMTI2MDI0MTRCMzE4MzVBMjlBQjQ0REQjk2Qw==</font> |


##### 返回示例

###### 成功示例
```json
{
    "data": {
        "resp_code": "00000000",
        "resp_desc": "查询成功",
        "download_url": "https://ecms.cloudpnr.com/api/downloadEreceipt?ereceiptId=WUVH5wf93n&digest=793481A3F2A99675634FCEEB36585BA",
        "viewpdf_url": "https://textapi.fadada.com/api2/viewContract.action?app_id=000510&v=2.0&timestamp=20220710100100&contract_id=202207100402469564&msg_digest=MjlFNzlENjVCRUUyMTI2M0MTRCMzE4MzVBMjlBQjc0Q0REQjk2Qw=="
    },
    "sign": "QtA73RJt9+GGinsB/xS3QkKSTyIHvbERvl3OuTL9/ese2lxKaiWFQEkuHHh4NIRsf+fhwNsaPzN1lM/gv8ZHW6YXHL6Invy3QiE+2NsB5NMm7STicN5GxuzGQTYp8Cf6pJmiMPs36LXOxgfp9QIJmRDSOtv0haWkBoW6yLMOTj8="
}
```


#### 电子回单模板样式

### 电子回单模板样式
#### 订单模板
订单模板的“金额展示字段”展示为订单金额，不扣除手续费，示例如下。  
![](https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/opps/imgs/dianzihuidan/%E7%94%B5%E5%AD%90%E5%9B%9E%E5%8D%95-%E8%AE%A2%E5%8D%95%E6%A8%A1%E6%9D%BF.png)  
#### 金额模板
金额模板的“金额展示字段”展示为实际入账金额，已扣除手续费，示例如下。  
![](https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/opps/imgs/dianzihuidan/%E7%94%B5%E5%AD%90%E5%9B%9E%E5%8D%95-%E9%87%91%E9%A2%9D%E6%A8%A1%E6%9D%BF.png)  
#### 有分账的模板
**分账：** 调用方传入主交易流水号，将按每个分账接收方分别生成一张展示对应实际接收方入账金额的电子回单（只生成已经交易确认完成的交易），生成压缩包供调用方下载。   
注：此时展示手续费为分账手续费而非主交易手续费。其中一方收到电子回单图例如下。     
![](https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/opps/imgs/dianzihuidan/%E7%94%B5%E5%AD%90%E5%9B%9E%E5%8D%95-%E5%88%86%E8%B4%A6%E6%A8%A1%E6%9D%BF.png)

**不分账：** 调用方传入主交易流水号，将生成出款方到延迟户，展示金额为主交易金额的一张单子回单。  
注：此时展示手续费为分主交易手续费。
#### 收费模板
汇付收取支付手续费的电子回单，示例如下：  
![](https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/opps/imgs/dianzihuidan/%E7%94%B5%E5%AD%90%E5%9B%9E%E5%8D%95-%E4%BA%A4%E6%98%93%E6%89%8B%E7%BB%AD%E8%B4%B9.png)

#### 退款回单模板
![](https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/opps/imgs/dianzihuidan/%E9%80%80%E6%AC%BE%E7%94%B5%E5%AD%90%E5%9B%9E%E5%8D%95.png)

#### 结算回单模板
![](https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/opps/imgs/dianzihuidan/%E7%94%B5%E5%AD%90%E5%9B%9E%E5%8D%95-%E7%BB%93%E7%AE%97%E6%A8%A1%E6%9D%BF.png)

#### 取现回单模板
![](https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/opps/imgs/dianzihuidan/%E7%94%B5%E5%AD%90%E5%9B%9E%E5%8D%95-%E5%8F%96%E7%8E%B0%E6%A8%A1%E6%9D%BF.png)

##### 中信银行取现回单
中信E管家模式下取现回单为中信银行提供；   
![中信E管家-取现回单.png](https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/opps/imgs/dianzihuidan/%E4%B8%AD%E4%BF%A1E%E7%AE%A1%E5%AE%B6-%E5%8F%96%E7%8E%B0%E5%9B%9E%E5%8D%95.png)

