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
## 微信用户标识查询接口

<span class="request-method post-method">POST</span>https://api.huifu.com/v2/trade/wxusermark/query

*最近更新时间：2025.03.10*
### 应用场景
支持商户在用户支付前获取到用户的微信openid，可用于关联商户系统会员信息，展开基于商户自身业务的会员营销活动。

**适用对象**   
开通微信支付权限的商户。

### 接口说明
* 支持格式：JSON
* 加签验签说明：请参考[接入指引-开发指南](https://paas.huifu.com/open/doc/guide/#/api_v2jqyq)

### 公共参数

* 公共请求参数

| 参数       | 中文名   | 定义   | 长度 | 必填 | 说明                                                         |
| :--------- | :------- | :----- | :------- | :--- | :------------------- |
| sys_id     | 系统号   | String | 32       | Y    | 渠道商/商户的huifu_id <br />（1）当主体为渠道商时，此字段填写渠道商huifu_id； <br/>（2）当主体为直连商户时，此字段填写商户huifu_id；<br/><font color="green">示例值：6666000108854952</font> |
| product_id | 产品号   | String | 32       | Y    | 汇付分配的产品号，<font color="green">示例值：YYZY</font>       |
| sign       | 加签结果 | String | 512      | Y    | [接口加签验签说明](https://paas.huifu.com/open/doc/guide/#/api_v2jqyq) |
| data       | 数据     | Json   |          | Y    | 业务请求参数，具体值参考API文档     

### **请求参数**

**data**

| 参数                     | 中文名                 | <div style="width: 40pt">定义</div>     | <div style="width: 25pt">长度</div> | 必填 | 说明                                                         |
| :----------------------- | :--------------------- | :----- | :--- | :------- | :---------- |
| huifu_id | 商户号 | String | 32 | Y | <font color="green">示例值：6666000108854952</font> |
| req_date | 请求日期 | String | 8 | Y | 日期格式：yyyyMMdd；<font color="green">示例值：20221123</font> |
| req_seq_id | 请求流水号 | String | 128 | Y | <font color="green">示例值：rQ2021121311175651</font> |
| sub_appid | 子商户公众账号ID | String | 32 | N | 微信分配的子商户公众账号id，微信js/小程序支付必传。<br/>如需在支付完成后获取sub_openid则此参数必传。<br/><font color="green">示例值：oQOa46X2FxRqEy6F4YmwIRCrA7Mk</font> |
| channel_no | 渠道号 | String | 32 | N | 如果交易走自有渠道请联系运维人员获取；<font color="green">示例值:10000001</font> |
| pay_scene | 场景类型 | String | 2 | N | 01:标准线上场景<br />02:标准线下场景<br />06:行业活动费率<br/><font color="green">示例值:01</font> |
| auth_code | 支付授权码 | String | 128 | Y | 微信支付授权码指扫码设备读出的条形码或者二维码信息；<font color="green">示例值：130636925881320560</font> |


#### 请求示例

```json
{
    "sys_id": "6666000108854952",
    "product_id": "MYPAY",
    "data": {
        "req_seq_id": "99999517993416798",
        "req_date": "20220511",
        "huifu_id": "6666000003100616",
        "auth_code": "130636925881320560",
        "channel_no": "",
        "pay_scene": "",
        "sub_appid": "oQOa46X2FxRqEy6F4YmwIRCrA7Mk"
    },
    "sign": "fKoQ1Tn5rU947pU3xXHGLb6PIAySp0isKqKzuGTFy3mv6gU4AOcM433kCUlncIiRoe3X2h66mTBJB99y0OGFd7Luc1agPA1JziR4SYMKy7lgqXH2GQgB6EbMkWRrGGaMu+Dh3Sm56cQkT8n7mP2KlYNk8uTHCLE3I2b092cxaWMRW6VOXAlXzuLcY/1rEtyNxS907D/1Pl/gReQN/OdC9aZp679+CPkhcLKXkE5i6xjjs6h1O2mM035CFFrC/7ufFlYuzNI5Wp4gWMPRaLFcGUHt3W1iuqLfezx0zDvtjPflqpYH0cZE8bmpCKsUjGX6haQm+B4UnaBekq2h9fNjcQ=="
}
```
### 返回参数


#### 同步返回参数

* 公共返回参数

| 参数 | 中文名     | 定义   | 长度 | 必填 | 说明                                                         |
| :--- | :--------- | :----- | :------- | :--- | :------------- |
| sign | 签名       | String | 512      | Y    | [接口加签验签说明](https://paas.huifu.com/open/doc/guide/#/api_v2jqyq) |
| data | 响应内容体 | Json   |          | N    | 业务返回参数 

| 参数                     | 中文名                 | <div style="width: 40pt">定义</div>     | <div style="width: 25pt">长度</div> | 必填 | 说明                                                         |
| :----------------------- | :--------------------- | :----- | :--- | :------- | :---------- |
| resp_code | 业务响应码 | String | 8 | Y | [见下方业务返回码](#业务返回码) |
| resp_desc | 业务响应信息 | String | 256 | Y | [见下方业务返回码](#业务返回码) |
| <span class="extend 0c58a0e1_40d4_48c4_98ac_466c570c6c0e">wx_usermark_response</span> | 微信用户标识 | String |  | N | json格式 |

<!-- extend:start -->
<!-- div:extend-table 0c58a0e1_40d4_48c4_98ac_466c570c6c0e-table -->
| 参数                 | 中文名        | 定义     | 长度 | 必填 | 说明                                                                                               |
| :---------------- | :------------------- | :----- | :--- | :------- | :----------------------------------------------------------- |
| trans_stat | 交易状态 | String | 2 | Y | S:成功 F:失败；<font color="green">示例值：S</font> |
| huifu_id | 商户号 | String | 32 | Y | <font color="green">示例值：6666000108854952</font> |
| product_id | 产品号 | String | 32 | Y | <font color="green">示例值：YYZY</font> |
| req_date | 请求日期 | String | 8 | Y | 日期格式：yyyyMMdd； <font color="green">示例值：20220922</font> |
| req_seq_id | 请求流水号 | String | 128 | Y | <font color="green">示例值：rQ2021121311175651</font> |
| bank_code | 银行返回码 | String | 64 | N | <font color="green">示例值：SUCCESS</font> |
| bank_message | 银行返回描述 | String | 200 | N | <font color="green">示例值：SUCCESS</font> |
| open_id | 用户标识 | String | 128 | N | 微信用户标识，用户在商户appid下的唯一标识；<br/><font color="green">示例值：o8jhot0DpTGyDkeOL3KXbKQnw4Mw</font> |
| sub_open_id | 用户子标识 | String | 128 | N | 微信用户标识，用户在子商户appid下的唯一标识；<br/> <font color="green">示例值：oQOa46X2FxRqEy6F4YmwIRCrA7Mk</font> |
<!-- extend:end -->


##### 返回示例

###### 成功示例
```json
{
    "data": {
        "resp_code": "00000000",
        "resp_desc": "查询成功",
        "wx_usermark_response": "{\"bank_code\":\"SUCCESS\",\"bank_message\":\"SUCCESS\",\"huifu_id\":\"6666000003100616\",\"open_id\":\"o8jhot0DpTGyDkeOL3KXbKQnw4Mw\",\"product_id\":\"MYPAY\",\"req_date\":\"20220511\",\"req_seq_id\":\"99999517993416798\",\"sub_open_id\":\"oQOa46X2FxRqEy6F4YmwIRCrA7Mk\",\"trans_stat\":\"S\"}"
    }
}
```


#### 业务返回码

### 业务返回码

| 返回码   | 返回描述                                                     |
| :------- | :----------------------------------------------------------- |
| 10000000 | 请求内容体不能为空                                           |
| 10000000 | %s不能为空（%s代指报错参数名）                               |
| 10000000 | %s长度固定%d位（%s代指报错参数名、%d代指字段长度）           |
| 10000000 | %s最大长度为%d位（%s代指报错参数名、%d代指字段长度）         |
| 10000000 | %s的传入枚举[%s]不存在（%s代指报错参数名）                   |
| 10000000 | %s不符合%s格式（%s代指报错参数名）                           |
| 22000000 | 产品号不存在                                                 |
| 22000000 | 产品状态异常                                                 |
| 22000005 | 商户支付宝/微信入驻信息配置有误  |
| 23000001 | 交易不存在                                                   |
| 90000000 | 查询失败  |
| 98888888 | 系统错误                                                     |
<!--开发说无关所以隐藏
| 21000000 | 原机构请求流水号、交易返回的全局流水号、用户账单上的商户订单号、用户账单上的交易订单号、外部订单号、终端订单号不能同时为空 |
-->

